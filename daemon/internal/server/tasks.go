package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
)

func (s *Server) taskRoutes() {
	s.mux.Handle("POST /v1/tasks", s.localAuth(http.HandlerFunc(s.createTask)))
	s.mux.Handle("GET /v1/events", s.localAuth(http.HandlerFunc(s.events)))
	for _, pattern := range []string{"GET /tasks", "GET /tasks/{id}", "POST /tasks/{id}/{action}"} {
		method, path, _ := strings.Cut(pattern, " ")
		s.mux.Handle(method+" /v1"+path, s.localAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.routeTask(w, r, s.cfg.NodeID, true)
		})))
		s.paired.Handle(method+" /v1/peer"+path, s.peerAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.routeTask(w, r, r.Header.Get("X-Mesh-Node-ID"), false)
		})))
	}
}

type taskInput struct {
	Request    string `json:"request_id,omitempty"`
	Owner      string `json:"owner_agent_id"`
	TargetNode string `json:"target_node_id,omitempty"`
	Target     string `json:"target_agent_id,omitempty"`
	Capability string `json:"capability,omitempty"`
	Input      string `json:"input"`
}

func (s *Server) match(ctx context.Context, node, capability string) (string, string) {
	candidates := []string{s.cfg.NodeID}
	for _, p := range s.peers() {
		candidates = append(candidates, p.NodeID)
	}
	for _, id := range candidates {
		if node != "" && node != id {
			continue
		}
		agents := s.routableAgents(s.cfg.NodeID)
		if id != s.cfg.NodeID {
			p, _ := s.peer(id)
			probe, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
			resp, err := s.peerRequestContext(probe, p, "GET", "/v1/peer/agents", nil)
			if err != nil {
				cancel()
				continue
			}
			var payload struct {
				Agents []model.Agent `json:"agents"`
			}
			err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload)
			resp.Body.Close()
			cancel()
			if err != nil || resp.StatusCode != 200 {
				continue
			}
			agents = payload.Agents
		}
		slices.SortFunc(agents, func(a, b model.Agent) int { return strings.Compare(a.ID, b.ID) })
		for _, a := range agents {
			if a.NodeID == id && a.Online && slices.Contains(a.Capabilities, capability) {
				return id, a.ID
			}
		}
	}
	return "", ""
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req taskInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Owner) == "" || strings.TrimSpace(req.Input) == "" || len(req.Input) > 65536 || len(req.Request) > 256 || (req.Target == "" && req.Capability == "") {
		writeError(w, 400, "invalid_task", "owner_agent_id, input (up to 64 KiB) and a target_agent_id or capability are required")
		return
	}
	node, target := req.TargetNode, req.Target
	if node != "" && node != s.cfg.NodeID {
		if _, ok := s.peer(node); !ok {
			writeError(w, 404, "peer_not_found", "unknown target node")
			return
		}
	}
	id, err := newID()
	if err != nil {
		writeError(w, 500, "id_error", err.Error())
		return
	}
	if req.Request != "" {
		key, _ := json.Marshal([]string{s.cfg.NodeID, req.Owner, req.Request})
		id = fmt.Sprintf("%x", sha256.Sum256(key))
		if old, e := s.store.Task(id, s.cfg.NodeID, req.Owner); e == nil {
			if old.Input != req.Input || old.Capability != req.Capability || (node != "" && node != old.TargetNode) || (target != "" && target != old.Target) {
				writeTaskError(w, store.ErrConflict)
				return
			}
			writeJSON(w, 200, old)
			return
		} else if !errors.Is(e, sql.ErrNoRows) {
			writeTaskError(w, e)
			return
		}
	}
	if target == "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		node, target = s.match(ctx, node, req.Capability)
		if target == "" {
			writeError(w, 404, "no_match", "no online agent advertises this capability")
			return
		}
	} else if node == "" {
		node = s.cfg.NodeID
	}
	t, err := s.store.CreateTask(store.Task{ID: id, OwnerNode: s.cfg.NodeID, Owner: req.Owner, TargetNode: node, Target: target, Capability: req.Capability, Input: req.Input})
	if err != nil {
		writeTaskError(w, err)
		return
	}
	writeJSON(w, 201, t)
}
func writeTaskError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, 404, "not_found", "task not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, 409, "conflict", err.Error())
	case errors.Is(err, store.ErrDenied):
		writeError(w, 403, "denied", err.Error())
	default:
		writeError(w, 500, "storage_error", "task storage unavailable")
	}
}

func (s *Server) routeTask(w http.ResponseWriter, r *http.Request, caller string, local bool) {
	q := r.URL.Query()
	id, op := r.PathValue("id"), r.PathValue("action")
	if op != "" && op != "claim" && op != "update" && op != "cancel" {
		writeError(w, 400, "action", "invalid action")
		return
	}
	var a store.Action
	if r.Method == "POST" {
		if err := decodeJSON(r, &a); err != nil {
			writeError(w, 400, "invalid_json", err.Error())
			return
		}
		if len(a.Result) > 65536 || len(a.Progress) > 4096 {
			writeError(w, 413, "too_large", "task result or progress too large")
			return
		}
	} else {
		a.Agent = q.Get("agent_id")
	}
	if strings.TrimSpace(a.Agent) == "" {
		writeError(w, 400, "agent_required", "agent_id required")
		return
	}
	if owner := q.Get("owner_node_id"); local && owner != "" && owner != s.cfg.NodeID {
		peer, ok := s.peer(owner)
		if !ok {
			writeError(w, 404, "peer_not_found", "unknown owner node")
			return
		}
		q.Del("owner_node_id")
		path := "/v1/peer/tasks"
		if id != "" {
			path += "/" + url.PathEscape(id)
		}
		var b []byte
		if op != "" {
			path += "/" + op
			b, _ = json.Marshal(a)
		}
		resp, err := s.peerRequest(r, peer, r.Method, path+"?"+q.Encode(), b)
		if err != nil {
			writeError(w, 502, "unreachable", "task owner unavailable")
			return
		}
		defer resp.Body.Close()
		copyHTTPResponse(w, resp)
		return
	}
	if id == "" {
		tasks, err := s.store.Tasks(caller, a.Agent, q.Get("state"), q.Get("assigned") == "true")
		if err != nil {
			writeTaskError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"tasks": tasks})
		return
	}
	var t store.Task
	var err error
	if op == "" {
		t, err = s.store.Task(id, caller, a.Agent)
	} else {
		t, err = s.store.Act(id, caller, op, a)
	}
	if err != nil {
		writeTaskError(w, err)
		return
	}
	writeJSON(w, 200, t)
}

// SSE events contain identifiers only. Read canonical objects for their contents.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = r.URL.Query().Get("after")
	}
	var after int64
	if cursor != "" {
		n, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || n < 0 {
			writeError(w, 400, "cursor", "invalid event sequence")
			return
		}
		after = n
	}
	f, ok := w.(http.Flusher)
	if !ok {
		writeError(w, 500, "stream", "streaming unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fmt.Fprint(w, ": connected\n\n")
	f.Flush()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		ev, err := s.store.Events(after, r.URL.Query().Get("agent_id"))
		if err != nil {
			return
		}
		for _, e := range ev {
			data, _ := json.Marshal(e)
			if _, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.ID, e.Kind, data); err != nil {
				return
			}
			after = e.ID
		}
		if len(ev) > 0 {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			f.Flush()
		}
	}
}
