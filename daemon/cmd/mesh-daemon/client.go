package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/adapter"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/gateway"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
)

func client() (gateway.Client, error) {
	var cfg config.Config
	token, base := os.Getenv("MESH_LOCAL_TOKEN"), os.Getenv("MESH_DAEMON_URL")
	if raw, err := os.ReadFile(defaultConfigPath()); err == nil {
		if err = json.Unmarshal(raw, &cfg); err != nil {
			return gateway.Client{}, err
		}
	}
	if token == "" {
		token = cfg.LocalAPIToken
	}
	if token == "" {
		return gateway.Client{}, errors.New("start the daemon first or set MESH_CONFIG or MESH_LOCAL_TOKEN")
	}
	if base == "" {
		addr := cfg.ListenAddr
		if addr == "" {
			addr = "127.0.0.1:47831"
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return gateway.Client{}, err
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		scheme := "http"
		if cfg.TLSCertFile != "" {
			scheme = "https"
		}
		base = scheme + "://" + net.JoinHostPort(host, port)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	ca := os.Getenv("MESH_CA_FILE")
	if ca == "" {
		ca = cfg.TLSCAFile
	}
	if ca == "" {
		ca = os.Getenv("NODE_EXTRA_CA_CERTS")
	}
	if ca != "" {
		b, err := os.ReadFile(ca)
		if err != nil {
			return gateway.Client{}, err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(b) {
			return gateway.Client{}, errors.New("invalid CA")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return gateway.Remote(base, token, transport), nil
}
func runClient(args []string) error {
	ctx := context.Background()
	switch args[0] {
	case "files":
		return files(args)
	case "setup", "topology", "device":
		return manage(args)
	case "adapter-test":
		if len(args) != 2 {
			return errors.New("usage: adapter-test FILE")
		}
		b, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		var a adapter.Spec
		if err = json.Unmarshal(b, &a); err != nil {
			return err
		}
		if err = a.Validate(); err != nil {
			return err
		}
		value, err := a.Run(ctx, store.Task{ID: "probe", OwnerNode: "local", Owner: "tester", Target: a.ID, Input: "mesh test", State: "running", Attempt: 1})
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"id": a.ID, "result": value})
	case "tools":
		_, err := os.Stdout.Write(gateway.Catalog)
		return err
	case "help", "--help", "-h":
		fmt.Println("setup -ip IP [-name NAME] [-port 47831] | device invite | device add | topology [-json] | files [threads]\nmesh-daemon [daemon] [-config FILE] | mcp | mcp-flat | tools | call NAME [JSON or - for stdin] | events | adapter-test FILE | -version\nClient settings: MESH_CONFIG, MESH_DAEMON_URL, MESH_LOCAL_TOKEN, MESH_CA_FILE")
		return nil
	}
	c, err := client()
	if err != nil {
		return err
	}
	switch args[0] {
	case "mcp", "mcp-flat":
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		if id := os.Getenv("MESH_AGENT_ID"); id != "" {
			go announce(ctx, c, id)
		}
		return c.Stdio(ctx, args[0] == "mcp-flat")
	case "call":
		if len(args) < 2 || len(args) > 3 {
			return errors.New("usage: call mesh.node.info [JSON or -]")
		}
		var b []byte
		if len(args) > 2 {
			if args[2] == "-" {
				b, err = io.ReadAll(io.LimitReader(os.Stdin, 2<<20))
				if err != nil {
					return err
				}
			} else {
				b = []byte(args[2])
			}
		}
		data, err := c.Call(ctx, args[1], b)
		if err != nil {
			return err
		}
		fmt.Println(strings.TrimSpace(string(data)))
		return nil
	case "events":
		c.HTTP.Timeout = 0
		r, err := http.NewRequest("GET", c.Base+"/v1/events", nil)
		if err != nil {
			return err
		}
		r.Header.Set("Authorization", "Bearer "+c.Token)
		resp, err := c.HTTP.Do(r)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("events: %s", resp.Status)
		}
		_, err = io.Copy(os.Stdout, resp.Body)
		return err
	}
	return errors.New("unknown command, use help")
}
