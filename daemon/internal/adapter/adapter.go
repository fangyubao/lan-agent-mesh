// Package adapter implements the public task.run contract. Configuration is
// local administrator input. Task text never selects a command or endpoint.
package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
)

type Spec struct {
	RequestBody  map[string]any `json:"request_body,omitempty"`
	ResultPath   string         `json:"result_path,omitempty"`
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Capabilities []string       `json:"capabilities"`
	Owners       []string       `json:"owner_nodes,omitempty"`
	Command      string         `json:"command,omitempty"`
	Args         []string       `json:"args,omitempty"`
	Endpoint     string         `json:"endpoint,omitempty"`
	TokenEnv     string         `json:"token_env,omitempty"`
	Timeout      int            `json:"timeout_seconds,omitempty"`
}

func (a Spec) Validate() error {
	if strings.TrimSpace(a.ID) == "" || a.Name == "" || len(a.Capabilities) == 0 || (a.Command == "") == (a.Endpoint == "") {
		return errors.New("id, name, capabilities and exactly one command or endpoint required")
	}
	if (a.RequestBody == nil) != (a.ResultPath == "") || (a.RequestBody != nil && a.Endpoint == "") {
		return errors.New("request_body and result_path must be paired on HTTP adapters")
	}
	if a.Timeout < 0 || a.Timeout > 86400 {
		return errors.New("invalid timeout_seconds")
	}
	if a.Command != "" {
		if !filepath.IsAbs(a.Command) {
			return errors.New("use an absolute executable path")
		}
		if _, err := exec.LookPath(a.Command); err != nil {
			return err
		}
	} else {
		u, err := url.Parse(a.Endpoint)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" || u.Hostname() == "localhost"))) {
			return errors.New("endpoint requires HTTPS or loopback HTTP")
		}
		if a.TokenEnv != "" && os.Getenv(a.TokenEnv) == "" {
			return errors.New("adapter token environment variable missing")
		}
	}
	return nil
}

type bounded struct{ buf bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 256<<10 {
		return 0, errors.New("oversized adapter output")
	}
	return b.buf.Write(p)
}

func (a Spec) Run(parent context.Context, t store.Task) (string, error) {
	seconds := a.Timeout
	if seconds == 0 {
		seconds = 300
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(seconds)*time.Second)
	defer cancel()
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "task.run", "id": t.ID, "params": t})
	if err != nil {
		return "", err
	}
	var body []byte
	if a.Command != "" {
		cmd := exec.CommandContext(ctx, a.Command, a.Args...)
		cmd.WaitDelay = 2 * time.Second
		cmd.Stdin = bytes.NewReader(append(b, '\n'))
		// Pass only environment needed to locate interpreters and system libraries.
		cmd.Env = []string{}
		for _, key := range []string{"SystemRoot", "WINDIR", "PATH", "HOME", "TEMP", "TMP", "LANG", "USERPROFILE", "PATHEXT"} {
			if v, ok := os.LookupEnv(key); ok {
				cmd.Env = append(cmd.Env, key+"="+v)
			}
		}
		cmd.Env = append(cmd.Env, "PYTHONIOENCODING=utf-8")
		var out bounded
		cmd.Stdout = &out
		if err = cmd.Run(); err != nil {
			return "", fmt.Errorf("adapter process: %w", err)
		}
		body = out.buf.Bytes()
	} else {
		if a.RequestBody != nil {
			b, err = json.Marshal(render(a.RequestBody, t.Input, t.ID))
			if err != nil {
				return "", err
			}
		}
		r, err := http.NewRequestWithContext(ctx, "POST", a.Endpoint, bytes.NewReader(b))
		if err != nil {
			return "", err
		}
		r.Header.Set("Content-Type", "application/json")
		if a.TokenEnv != "" {
			r.Header.Set("Authorization", "Bearer "+os.Getenv(a.TokenEnv))
		}
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(r)
		if err != nil {
			return "", errors.New("adapter HTTP request failed")
		}
		defer res.Body.Close()
		if res.StatusCode/100 != 2 {
			return "", fmt.Errorf("adapter HTTP %d", res.StatusCode)
		}
		body, err = io.ReadAll(io.LimitReader(res.Body, (256<<10)+1))
		if err != nil || len(body) > 256<<10 {
			return "", errors.New("invalid adapter response size")
		}
	}
	if a.ResultPath != "" {
		return extract(body, a.ResultPath)
	}
	var reply struct {
		Version string  `json:"jsonrpc"`
		ID      string  `json:"id"`
		Result  *string `json:"result"`
		Error   *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &reply) != nil || reply.ID != t.ID || reply.Version != "2.0" {
		return "", errors.New("invalid JSON-RPC response or mismatched id")
	}
	if reply.Error != nil {
		return "", errors.New(reply.Error.Message)
	}
	if reply.Result == nil || len(*reply.Result) > 65536 {
		return "", errors.New("expected a result string up to 64 KiB")
	}
	return *reply.Result, nil
}
