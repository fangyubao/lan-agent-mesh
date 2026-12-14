package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/browser"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
)

func files(args []string) error {
	c, err := client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
	defer cancel()
	if len(args) == 2 && args[1] == "threads" {
		data, e := c.Request(ctx, "GET", "/v1/threads", nil)
		if e == nil {
			fmt.Print(string(data))
		}
		return e
	}
	if len(args) != 1 {
		return errors.New("files (JSON on stdin) | files threads")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 65537))
	if err != nil || len(data) > 65536 {
		return errors.New("invalid files request")
	}
	var q struct {
		Op     string `json:"op"`
		Peer   string `json:"peer_id"`
		Agent  string `json:"agent_id"`
		Thread string `json:"thread_id"`
		Root   string `json:"root"`
		ID     string `json:"id"`
	}
	if err = json.Unmarshal(data, &q); err != nil {
		return err
	}
	if q.Op == "add" || q.Op == "remove" {
		var cfg config.Config
		path := defaultConfigPath()
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if e = json.Unmarshal(b, &cfg); e != nil {
			return e
		}
		if !filepath.IsAbs(cfg.StateDir) {
			return errors.New("file sharing requires absolute state_dir")
		}
		if q.Op == "remove" {
			if e = browser.Remove(cfg.StateDir, q.ID); e != nil {
				return e
			}
			fmt.Println("{}")
			return nil
		}
		// Validate the audience against the live node without transmitting the selected path.
		req, _ := json.Marshal(map[string]string{"op": "check", "node_id": cfg.NodeID, "agent_id": q.Agent, "thread_id": q.Thread, "peer_id": q.Peer})
		if _, e = c.Request(ctx, "POST", "/v1/browser", req); e != nil {
			return e
		}
		id, e := browser.Add(cfg.StateDir, path, browser.Grant{Node: cfg.NodeID, Peer: q.Peer, Agent: q.Agent, Thread: q.Thread, Root: q.Root})
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"id": id})
	}
	out, err := c.Request(ctx, "POST", "/v1/browser", data)
	if err == nil {
		fmt.Print(string(out))
	}
	return err
}
