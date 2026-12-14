package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/adapter"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/gateway"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
)

// RunAdapters only starts workers explicitly configured on this node.
// They use the same authenticated task API as an external worker.
func (s *Server) RunAdapters(ctx context.Context) {
	c := gateway.Client{Base: "http://localhost", Token: s.cfg.LocalAPIToken, Local: s.Handler()}
	for _, spec := range s.cfg.Adapters {
		go s.presence(ctx, spec)
		go s.work(ctx, spec, c)
	}
}
func (s *Server) presence(ctx context.Context, a adapter.Spec) {
	tick := time.NewTicker(40 * time.Second)
	defer tick.Stop()
	for {
		err := s.store.UpsertAgent(model.Agent{ID: a.ID, Name: a.Name, Runtime: "mesh-adapter", NodeID: s.cfg.NodeID, LastSeen: now(), Online: true, Capabilities: a.Capabilities})
		if err != nil {
			log.Printf("heartbeat %q: %v", a.ID, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func invoke(ctx context.Context, c gateway.Client, tool string, args map[string]any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := json.Marshal(args)
	if err != nil {
		return err
	}
	data, err := c.Call(ctx, "mesh.task."+tool, b)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func (s *Server) work(ctx context.Context, a adapter.Spec, c gateway.Client) {
	owners := a.Owners
	if len(owners) == 0 {
		owners = []string{s.cfg.NodeID}
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		for _, owner := range owners {
			var list struct {
				Tasks []store.Task `json:"tasks"`
			}
			err := invoke(ctx, c, "list", map[string]any{"owner_node_id": owner, "agent_id": a.ID, "assigned": true, "state": "queued"}, &list)
			if err != nil {
				continue
			}
			for _, item := range list.Tasks {
				if item.OwnerNode != owner || item.Target != a.ID || item.TargetNode != s.cfg.NodeID {
					continue
				}
				if item.Capability != "" && !slices.Contains(a.Capabilities, item.Capability) {
					continue
				}
				var t store.Task
				err := invoke(ctx, c, "claim", map[string]any{"agent_id": a.ID, "owner_node_id": owner, "task_id": item.ID}, &t)
				if err != nil || t.State != "running" || t.ID != item.ID || t.OwnerNode != owner || t.Target != a.ID || t.TargetNode != s.cfg.NodeID || t.Capability != item.Capability {
					continue
				}
				s.execute(ctx, a, c, t)
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (s *Server) execute(ctx context.Context, a adapter.Spec, c gateway.Client, t store.Task) {
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	type outcome struct {
		value string
		err   error
	}
	done := make(chan outcome, 1)
	go func() { value, err := a.Run(run, t); done <- outcome{value, err} }()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	args := map[string]any{"agent_id": a.ID, "owner_node_id": t.OwnerNode, "task_id": t.ID}
	update := func(state, result string) error {
		data := map[string]any{"agent_id": a.ID, "owner_node_id": t.OwnerNode, "task_id": t.ID, "attempt": t.Attempt, "state": state}
		if result != "" {
			data["result"] = result
		}
		var updated store.Task
		if err := invoke(ctx, c, "update", data, &updated); err != nil {
			return err
		}
		if updated.State != state || updated.Attempt != t.Attempt {
			return errors.New("attempt lost")
		}
		return nil
	}
	// Use elapsed local time rather than the wall clock of the remote owner.
	renewed := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			var current store.Task
			if err := invoke(ctx, c, "status", args, &current); err == nil {
				if current.State != "running" || current.Attempt != t.Attempt {
					return
				}
			}
			if time.Since(renewed) > 35*time.Second {
				if err := update("running", ""); err == nil {
					renewed = time.Now()
				}
			}
			if time.Since(renewed) > 100*time.Second {
				return
			}
		case result := <-done:
			state := "completed"
			if result.err != nil {
				state = "failed"
				result.value = result.err.Error()
				if len(result.value) > 65536 {
					result.value = "adapter failed"
				}
			}
			for i := 0; i < 4; i++ {
				if err := update(state, result.value); err == nil {
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
			log.Printf("adapter %q could not confirm result for task %q", a.ID, t.ID)
			return
		}
	}
}
