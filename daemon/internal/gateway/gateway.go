// Package gateway shares the same tool catalog across MCP, CLI and REST.
package gateway

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const Version = "0.4.0-preview.1"

//go:embed tools.json
var Catalog []byte

type Tool struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Schema      json.RawMessage   `json:"inputSchema"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Query       []string          `json:"query"`
	Fixed       map[string]string `json:"fixed"`
	schema      *jsonschema.Resolved
}

var tools []Tool

func init() {
	if err := json.Unmarshal(Catalog, &tools); err != nil {
		panic(err)
	}
	for i := range tools {
		var schema jsonschema.Schema
		if err := json.Unmarshal(tools[i].Schema, &schema); err != nil {
			panic(err)
		}
		rs, err := schema.Resolve(nil)
		if err != nil {
			panic(err)
		}
		tools[i].schema = rs
	}
}

type Client struct {
	Base, Token string
	HTTP        *http.Client
	Local       http.Handler
}

func (c Client) Request(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	var resp *http.Response
	if c.Local != nil {
		w := httptest.NewRecorder()
		c.Local.ServeHTTP(w, req)
		resp = w.Result()
	} else {
		resp, err = c.HTTP.Do(req)
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("mesh %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

func (c Client) Call(ctx context.Context, name string, raw []byte) ([]byte, error) {
	for _, t := range tools {
		if t.Name != name && strings.ReplaceAll(t.Name, ".", "_") != name {
			continue
		}
		var args map[string]any
		if len(raw) == 0 {
			raw = []byte("{}")
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
		if err := t.schema.Validate(args); err != nil {
			return nil, err
		}
		path := "/v1/" + t.Path
		q := url.Values{}
		for k, v := range args {
			placeholder := "{" + k + "}"
			if strings.Contains(path, placeholder) {
				id := fmt.Sprint(v)
				if id == "." || id == ".." || strings.ContainsAny(id, "/\\{}") {
					return nil, errors.New("invalid path parameter")
				}
				path = strings.ReplaceAll(path, placeholder, url.PathEscape(id))
				delete(args, k)
			} else if t.Method == "GET" || slices.Contains(t.Query, k) {
				key := k
				if k == "query" {
					key = "q"
				}
				if items, ok := v.([]any); ok {
					var ids []string
					for _, x := range items {
						ids = append(ids, fmt.Sprint(x))
					}
					q.Set(key, strings.Join(ids, ","))
				} else {
					q.Set(key, fmt.Sprint(v))
				}
				delete(args, k)
			}
		}
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		var body []byte
		if t.Method == "POST" {
			for k, v := range t.Fixed {
				args[k] = v
			}
			body, _ = json.Marshal(args)
		}
		return c.Request(ctx, t.Method, path, body)
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

func (c Client) MCP(flat bool) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "lan-agent-mesh", Version: Version}, nil)
	for _, t := range tools {
		name := t.Name
		if flat {
			name = strings.ReplaceAll(name, ".", "_")
		}
		srv.AddTool(&mcp.Tool{Name: name, Description: t.Description, InputSchema: t.Schema}, func(ctx context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			b, err := c.Call(ctx, t.Name, r.Params.Arguments)
			if err != nil {
				b = []byte(err.Error())
			}
			return &mcp.CallToolResult{IsError: err != nil, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
		})
	}
	return srv
}

func (c Client) Stdio(ctx context.Context, flat bool) error {
	return c.MCP(flat).Run(ctx, &mcp.StdioTransport{})
}
func (c Client) Streamable(flat bool) http.Handler {
	srv := c.MCP(flat)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			if origin != scheme+"://"+r.Host {
				http.Error(w, "origin rejected", 403)
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		h.ServeHTTP(w, r)
	})
}

func Remote(base, token string, transport http.RoundTripper) Client {
	return Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Transport: transport, Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
