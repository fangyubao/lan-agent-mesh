package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
)

type startThreadRequest struct {
	ProjectID    string                    `json:"project_id,omitempty"`
	OwnerAgentID string                    `json:"owner_agent_id"`
	Goal         string                    `json:"goal"`
	Summary      string                    `json:"summary,omitempty"`
	Participants []model.ThreadParticipant `json:"participants,omitempty"`
}

type threadMessageRequest struct {
	MessageID   string `json:"message_id,omitempty"`
	FromAgentID string `json:"from_agent_id"`
	Kind        string `json:"kind,omitempty"`
	Body        string `json:"body"`
}

type threadAckRequest struct {
	AgentID  string `json:"agent_id"`
	Sequence int64  `json:"sequence"`
}

type threadControlRequest struct {
	AgentID string `json:"agent_id"`
	Action  string `json:"action"`
	Body    string `json:"body,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type threadInviteRequest struct {
	OwnerAgentID string                  `json:"owner_agent_id"`
	Participant  model.ThreadParticipant `json:"participant"`
	HistoryMode  string                  `json:"history_mode,omitempty"` // summary (when a summary exists) or full
	Summary      string                  `json:"summary,omitempty"`
}

func (s *Server) canonicalThreadForAgent(r *http.Request, localThread model.ConversationThread, localAgentID string) (model.ConversationThread, error) {
	if !localThread.RemoteReplica || localThread.OwnerNodeID == s.cfg.NodeID {
		return localThread, nil
	}
	peer, ok := s.peer(localThread.OwnerNodeID)
	if !ok {
		return model.ConversationThread{}, fmt.Errorf("thread owner node %q is not a paired peer", localThread.OwnerNodeID)
	}
	path := "/v1/peer/threads/" + url.PathEscape(localThread.ID) + "?agent_id=" + url.QueryEscape(localAgentID)
	resp, err := s.peerRequest(r, peer, http.MethodGet, path, nil)
	if err != nil {
		return model.ConversationThread{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return model.ConversationThread{}, fmt.Errorf("owner returned %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var payload struct {
		Thread model.ConversationThread `json:"thread"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return model.ConversationThread{}, err
	}
	if payload.Thread.ID != localThread.ID || payload.Thread.OwnerNodeID != localThread.OwnerNodeID {
		return model.ConversationThread{}, errors.New("canonical thread identity mismatch")
	}
	return payload.Thread, nil
}

func (s *Server) handleThreadStart(w http.ResponseWriter, r *http.Request) {
	var req startThreadRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req.OwnerAgentID = strings.TrimSpace(req.OwnerAgentID)
	req.Goal = strings.TrimSpace(req.Goal)
	if req.OwnerAgentID == "" || req.Goal == "" {
		writeError(w, http.StatusBadRequest, "invalid_thread", "owner_agent_id and goal are required")
		return
	}
	if len(req.Goal) > 8192 || len(req.Summary) > 16384 {
		writeError(w, http.StatusBadRequest, "thread_too_large", "goal must be <= 8 KiB and summary <= 16 KiB")
		return
	}
	participants := make([]model.ThreadParticipant, 0, len(req.Participants)+1)
	seen := map[string]bool{}
	addParticipant := func(p model.ThreadParticipant) error {
		p.NodeID = strings.TrimSpace(p.NodeID)
		p.AgentID = strings.TrimSpace(p.AgentID)
		if p.NodeID == "" {
			p.NodeID = s.cfg.NodeID
		}
		if p.AgentID == "" {
			return errors.New("participant agent_id is required")
		}
		key := p.NodeID + "\x00" + p.AgentID
		if seen[key] {
			return nil
		}
		if p.NodeID != s.cfg.NodeID {
			if _, ok := s.peer(p.NodeID); !ok {
				return fmt.Errorf("participant node %q is not a paired peer", p.NodeID)
			}
		}
		seen[key] = true
		participants = append(participants, p)
		return nil
	}
	if err := addParticipant(model.ThreadParticipant{NodeID: s.cfg.NodeID, AgentID: req.OwnerAgentID, Role: "owner"}); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_participant", err.Error())
		return
	}
	for _, p := range req.Participants {
		if err := addParticipant(p); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_participant", err.Error())
			return
		}
	}
	id, err := newID()
	if err != nil {
		writeError(w, 500, "id_error", err.Error())
		return
	}
	t := model.ConversationThread{
		ID: id, ProjectID: req.ProjectID, Goal: req.Goal, Summary: req.Summary,
		OwnerNodeID: s.cfg.NodeID, OwnerAgentID: req.OwnerAgentID,
		Participants: participants, Status: "active", CreatedAt: now(), UpdatedAt: now(),
	}
	if err := s.store.CreateThread(t); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	goalID, err := newID()
	if err != nil {
		writeError(w, 500, "id_error", err.Error())
		return
	}
	_, t, err = s.store.AppendThreadMessage(model.ThreadMessage{ID: goalID, ThreadID: id, FromNodeID: s.cfg.NodeID, FromAgentID: req.OwnerAgentID, Kind: "goal", Body: req.Goal, CreatedAt: now()})
	if err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	failures := s.notifyThreadReplicas(r, t)
	writeJSON(w, http.StatusCreated, map[string]any{"thread": t, "invite_failures": failures})
}

// The canonical thread is already committed. Give every distinct peer a
// concurrent chance to receive it. Missed updates are recovered by refreshPeer.
func (s *Server) notifyThreadReplicas(r *http.Request, t model.ConversationThread) map[string]string {
	ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
	defer cancel()
	pending := map[string]bool{}
	for _, p := range t.Participants {
		if p.NodeID != s.cfg.NodeID {
			pending[p.NodeID] = true
		}
	}
	failures := map[string]string{}
	type result struct {
		id  string
		err error
	}
	done := make(chan result, len(pending))
	body, _ := json.Marshal(map[string]any{"thread": t})
	for id := range pending {
		go func() {
			err := s.sendInvitation(ctx, id, body)
			done <- result{id, err}
		}()
	}
	for len(pending) > 0 {
		select {
		case res := <-done:
			delete(pending, res.id)
			if res.err != nil {
				failures[res.id] = res.err.Error()
			}
		case <-ctx.Done():
			for id := range pending {
				failures[id] = ctx.Err().Error()
			}
			return failures
		}
	}
	return failures
}

func (s *Server) sendInvitation(ctx context.Context, id string, body []byte) error {
	peer, ok := s.peer(id)
	if !ok {
		return errors.New("peer is not configured")
	}
	resp, err := s.peerRequestContext(ctx, peer, http.MethodPost, "/v1/peer/threads/invite", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("invite: %s %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

func (s *Server) handlePeerThreadInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Thread model.ConversationThread `json:"thread"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	peerID := r.Header.Get("X-Mesh-Node-ID")
	if req.Thread.ID == "" || req.Thread.OwnerNodeID != peerID || req.Thread.OwnerAgentID == "" {
		writeError(w, 400, "invalid_thread_invite", "thread owner must match authenticated peer")
		return
	}
	member := false
	for _, p := range req.Thread.Participants {
		if p.NodeID == s.cfg.NodeID {
			member = true
			break
		}
	}
	if !member {
		writeError(w, 403, "not_invited", "this node is not a participant in the thread")
		return
	}
	if err := s.store.UpsertThreadReplica(req.Thread); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"state": "invited", "thread_id": req.Thread.ID})
}

func (s *Server) handleThreadList(w http.ResponseWriter, r *http.Request) {
	failures := s.refreshThreads(r.Context())
	writeJSON(w, 200, map[string]any{"threads": s.store.ListThreads(r.URL.Query().Get("agent_id"), s.cfg.NodeID), "sync_failures": failures})
}

func (s *Server) handleThreadStatus(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok {
		writeError(w, 404, "thread_not_found", "thread not found")
		return
	}
	if r.URL.Query().Get("agent_id") == "" {
		writeError(w, 400, "missing_agent", "agent_id is required")
		return
	}
	if t.RemoteReplica {
		resp, err := s.proxyThreadRequest(r, t, http.MethodGet, "/v1/peer/threads/"+url.PathEscape(t.ID)+"?"+r.URL.RawQuery, nil)
		if err != nil {
			writeError(w, 502, "peer_unreachable", err.Error())
			return
		}
		defer resp.Body.Close()
		copyHTTPResponse(w, resp)
		return
	}
	if _, ok := store.ThreadParticipantFor(t, r.URL.Query().Get("agent_id"), s.cfg.NodeID); !ok {
		writeError(w, 403, "not_participant", "agent is not a participant on this node")
		return
	}
	writeJSON(w, 200, map[string]any{"thread": t})
}

func (s *Server) handleThreadNext(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok {
		writeError(w, 404, "thread_not_found", "thread not found")
		return
	}
	if t.RemoteReplica {
		path := "/v1/peer/threads/" + url.PathEscape(t.ID) + "/next?" + r.URL.RawQuery
		resp, err := s.proxyThreadRequest(r, t, http.MethodGet, path, nil)
		if err != nil {
			writeError(w, 502, "peer_unreachable", err.Error())
			return
		}
		defer resp.Body.Close()
		copyHTTPResponse(w, resp)
		return
	}
	s.serveThreadNext(w, r, t, s.cfg.NodeID)
}

func (s *Server) serveThreadNext(w http.ResponseWriter, r *http.Request, t model.ConversationThread, callerNodeID string) {
	agentID := r.URL.Query().Get("agent_id")
	if _, ok := store.ThreadParticipantFor(t, agentID, callerNodeID); !ok {
		writeError(w, 403, "not_participant", "agent is not a participant on this node")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	waitMS, _ := strconv.Atoi(r.URL.Query().Get("wait_ms"))
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS > 25000 {
		waitMS = 25000
	}
	deadline := time.Now().Add(time.Duration(waitMS) * time.Millisecond)
	for {
		thread, messages, next, err := s.store.ThreadNext(t.ID, agentID, callerNodeID, limit)
		if err != nil {
			writeThreadStoreError(w, err)
			return
		}
		if len(messages) > 0 || waitMS == 0 || thread.Status != "active" || time.Now().After(deadline) {
			writeJSON(w, 200, map[string]any{"thread": thread, "messages": messages, "next_sequence": next, "has_messages": len(messages) > 0})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (s *Server) handlePeerThreadNext(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok || t.RemoteReplica {
		writeError(w, 404, "thread_not_found", "canonical thread not found")
		return
	}
	s.serveThreadNext(w, r, t, r.Header.Get("X-Mesh-Node-ID"))
}

func (s *Server) handleThreadHistory(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok {
		writeError(w, 404, "thread_not_found", "thread not found")
		return
	}
	if t.RemoteReplica {
		path := "/v1/peer/threads/" + url.PathEscape(t.ID) + "/history?" + r.URL.RawQuery
		resp, err := s.proxyThreadRequest(r, t, http.MethodGet, path, nil)
		if err != nil {
			writeError(w, 502, "peer_unreachable", err.Error())
			return
		}
		defer resp.Body.Close()
		copyHTTPResponse(w, resp)
		return
	}
	s.serveThreadHistory(w, r, t, s.cfg.NodeID)
}

func (s *Server) serveThreadHistory(w http.ResponseWriter, r *http.Request, t model.ConversationThread, callerNodeID string) {
	agentID := r.URL.Query().Get("agent_id")
	if _, ok := store.ThreadParticipantFor(t, agentID, callerNodeID); !ok {
		writeError(w, 403, "not_participant", "agent is not a participant on this node")
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after_sequence"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if _, ok := store.ThreadParticipantFor(t, agentID, callerNodeID); !ok {
		writeError(w, 403, "not_participant", "agent is not a participant on this node")
		return
	}
	messages, err := s.store.ThreadHistory(t.ID, after, limit)
	if err != nil {
		writeThreadStoreError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"thread": t, "messages": messages})
}

func (s *Server) handlePeerThreadHistory(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok || t.RemoteReplica {
		writeError(w, 404, "thread_not_found", "canonical thread not found")
		return
	}
	s.serveThreadHistory(w, r, t, r.Header.Get("X-Mesh-Node-ID"))
}

func (s *Server) handleThreadSend(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok {
		writeError(w, 404, "thread_not_found", "thread not found")
		return
	}
	var req threadMessageRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if req.FromAgentID == "" || strings.TrimSpace(req.Body) == "" || len(req.Body) > 65536 {
		writeError(w, 400, "invalid_message", "from_agent_id and body (<=64 KiB) are required")
		return
	}
	if req.Kind == "" {
		req.Kind = "message"
	}
	if req.Kind != "message" && req.Kind != "user_intervention" && req.Kind != "summary" {
		writeError(w, 400, "invalid_kind", "kind must be message, user_intervention or summary")
		return
	}
	if req.MessageID == "" {
		id, err := newID()
		if err != nil {
			writeError(w, 500, "id_error", err.Error())
			return
		}
		req.MessageID = id
	}
	body, _ := json.Marshal(req)
	if t.RemoteReplica {
		resp, err := s.proxyThreadRequest(r, t, http.MethodPost, "/v1/peer/threads/"+url.PathEscape(t.ID)+"/messages", body)
		if err != nil {
			writeError(w, 502, "peer_unreachable", err.Error())
			return
		}
		defer resp.Body.Close()
		copyHTTPResponse(w, resp)
		return
	}
	s.appendThreadMessage(w, t, req, s.cfg.NodeID)
}

func (s *Server) handlePeerThreadMessage(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok || t.RemoteReplica {
		writeError(w, 404, "thread_not_found", "canonical thread not found")
		return
	}
	var req threadMessageRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if req.FromAgentID == "" || strings.TrimSpace(req.Body) == "" || len(req.Body) > 65536 {
		writeError(w, 400, "invalid_message", "from_agent_id and body (<=64 KiB) are required")
		return
	}
	if req.Kind == "" {
		req.Kind = "message"
	}
	if req.Kind != "message" && req.Kind != "user_intervention" && req.Kind != "summary" {
		writeError(w, 400, "invalid_kind", "invalid message kind")
		return
	}
	if req.MessageID == "" {
		id, err := newID()
		if err != nil {
			writeError(w, 500, "id_error", err.Error())
			return
		}
		req.MessageID = id
	}
	s.appendThreadMessage(w, t, req, r.Header.Get("X-Mesh-Node-ID"))
}

func (s *Server) appendThreadMessage(w http.ResponseWriter, t model.ConversationThread, req threadMessageRequest, callerNodeID string) {
	if _, ok := store.ThreadParticipantFor(t, req.FromAgentID, callerNodeID); !ok {
		writeError(w, 403, "not_participant", "sender is not registered as a participant on this node")
		return
	}
	msgID := req.MessageID
	if msgID == "" {
		var err error
		msgID, err = newID()
		if err != nil {
			writeError(w, 500, "id_error", err.Error())
			return
		}
	}
	msg, updated, err := s.store.AppendThreadMessage(model.ThreadMessage{ID: msgID, ThreadID: t.ID, FromNodeID: callerNodeID, FromAgentID: req.FromAgentID, Kind: req.Kind, Body: req.Body, CreatedAt: now()})
	if err != nil {
		writeThreadStoreError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"message": msg, "thread_status": updated.Status})
}

func (s *Server) handleThreadAck(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok {
		writeError(w, 404, "thread_not_found", "thread not found")
		return
	}
	var req threadAckRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	body, _ := json.Marshal(req)
	if t.RemoteReplica {
		resp, err := s.proxyThreadRequest(r, t, http.MethodPost, "/v1/peer/threads/"+url.PathEscape(t.ID)+"/ack", body)
		if err != nil {
			writeError(w, 502, "peer_unreachable", err.Error())
			return
		}
		defer resp.Body.Close()
		copyHTTPResponse(w, resp)
		return
	}
	s.ackThread(w, t, req, s.cfg.NodeID)
}

func (s *Server) handlePeerThreadAck(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok || t.RemoteReplica {
		writeError(w, 404, "thread_not_found", "canonical thread not found")
		return
	}
	var req threadAckRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	s.ackThread(w, t, req, r.Header.Get("X-Mesh-Node-ID"))
}

func (s *Server) ackThread(w http.ResponseWriter, t model.ConversationThread, req threadAckRequest, callerNodeID string) {
	if req.AgentID == "" {
		writeError(w, 400, "missing_agent", "agent_id is required")
		return
	}
	if _, ok := store.ThreadParticipantFor(t, req.AgentID, callerNodeID); !ok {
		writeError(w, 403, "not_participant", "agent is not a participant on this node")
		return
	}
	if err := s.store.AckThread(t.ID, req.AgentID, callerNodeID, req.Sequence); err != nil {
		writeThreadStoreError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"acknowledged": true, "sequence": req.Sequence})
}

func (s *Server) handleThreadControl(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok {
		writeError(w, 404, "thread_not_found", "thread not found")
		return
	}
	var req threadControlRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	body, _ := json.Marshal(req)
	if t.RemoteReplica {
		resp, err := s.proxyThreadRequest(r, t, http.MethodPost, "/v1/peer/threads/"+url.PathEscape(t.ID)+"/control", body)
		if err != nil {
			writeError(w, 502, "peer_unreachable", err.Error())
			return
		}
		defer resp.Body.Close()
		copyHTTPResponse(w, resp)
		return
	}
	s.applyThreadControl(w, r, t, req, s.cfg.NodeID)
}

func (s *Server) handlePeerThreadControl(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok || t.RemoteReplica {
		writeError(w, 404, "thread_not_found", "canonical thread not found")
		return
	}
	var req threadControlRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	s.applyThreadControl(w, r, t, req, r.Header.Get("X-Mesh-Node-ID"))
}

func (s *Server) applyThreadControl(w http.ResponseWriter, r *http.Request, t model.ConversationThread, req threadControlRequest, callerNodeID string) {
	p, ok := store.ThreadParticipantFor(t, req.AgentID, callerNodeID)
	if !ok {
		writeError(w, 403, "not_participant", "agent is not a participant on this node")
		return
	}
	if req.Action == "resolve" || req.Action == "cancel" || req.Action == "pause" || req.Action == "resume" || req.Action == "summarize" {
		if p.AgentID != t.OwnerAgentID || p.NodeID != t.OwnerNodeID {
			writeError(w, 403, "owner_required", "only the thread owner Agent can control or summarize this thread")
			return
		}
	}
	if req.Action == "intervene" {
		if strings.TrimSpace(req.Body) == "" || len(req.Body) > 65536 {
			writeError(w, 400, "invalid_intervention", "body is required and must be <=64 KiB")
			return
		}
		id, err := newID()
		if err != nil {
			writeError(w, 500, "id_error", err.Error())
			return
		}
		msg, updated, err := s.store.AppendThreadMessage(model.ThreadMessage{ID: id, ThreadID: t.ID, FromNodeID: callerNodeID, FromAgentID: req.AgentID, Kind: "user_intervention", Body: req.Body, CreatedAt: now()})
		if err != nil {
			writeThreadStoreError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"thread": updated, "message": msg})
		return
	}
	status := ""
	switch req.Action {
	case "pause":
		status = "paused"
	case "resume":
		status = "active"
	case "resolve":
		status = "resolved"
	case "cancel":
		status = "cancelled"
	case "summarize":
		if strings.TrimSpace(req.Summary) == "" {
			writeError(w, 400, "missing_summary", "summary is required")
			return
		}
		status = t.Status
	default:
		writeError(w, 400, "invalid_action", "action must be pause, resume, resolve, cancel, intervene or summarize")
		return
	}
	if req.Action == "resolve" && strings.TrimSpace(req.Summary) != "" {
		id, err := newID()
		if err != nil {
			writeError(w, 500, "id_error", err.Error())
			return
		}
		_, _, err = s.store.AppendThreadMessage(model.ThreadMessage{ID: id, ThreadID: t.ID, FromNodeID: callerNodeID, FromAgentID: req.AgentID, Kind: "summary", Body: req.Summary, CreatedAt: now()})
		if err != nil {
			writeThreadStoreError(w, err)
			return
		}
	}
	updated, err := s.store.SetThreadState(t.ID, status, req.Summary)
	if err != nil {
		writeThreadStoreError(w, err)
		return
	}
	replicaFailures := s.notifyThreadReplicas(r, updated)
	writeJSON(w, 200, map[string]any{"thread": updated, "replica_update_failures": replicaFailures})
}

func (s *Server) handleThreadInvite(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok {
		writeError(w, 404, "thread_not_found", "thread not found")
		return
	}
	if t.RemoteReplica {
		writeError(w, 409, "not_thread_owner", "invite must be submitted to the thread owner node")
		return
	}
	var req threadInviteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if req.OwnerAgentID != t.OwnerAgentID {
		writeError(w, 403, "owner_required", "only the thread owner Agent can invite participants")
		return
	}
	if t.Status != "active" {
		writeError(w, 409, "thread_not_active", "participants can only be invited to an active thread")
		return
	}
	if req.HistoryMode == "" {
		if req.Summary != "" || t.Summary != "" {
			req.HistoryMode = "summary"
		} else {
			req.HistoryMode = "full"
		}
	}
	if req.HistoryMode != "summary" && req.HistoryMode != "full" {
		writeError(w, 400, "invalid_history_mode", "history_mode must be summary or full")
		return
	}
	if len(req.Summary) > 16384 {
		writeError(w, 400, "summary_too_large", "summary must be <=16 KiB")
		return
	}
	if req.Summary != "" {
		var summaryErr error
		t, summaryErr = s.store.SetThreadState(t.ID, t.Status, req.Summary)
		if summaryErr != nil {
			writeThreadStoreError(w, summaryErr)
			return
		}
	}
	if req.HistoryMode == "summary" && t.Summary == "" {
		writeError(w, 400, "missing_summary", "summary history mode requires a current or supplied thread summary")
		return
	}
	p := req.Participant
	if p.NodeID == "" || p.AgentID == "" {
		writeError(w, 400, "invalid_participant", "node_id and agent_id are required")
		return
	}
	if p.NodeID != s.cfg.NodeID {
		if _, ok := s.peer(p.NodeID); !ok {
			writeError(w, 404, "peer_not_found", "participant node is not paired")
			return
		}
	}
	updated, err := s.store.AddThreadParticipant(t.ID, p, req.HistoryMode == "summary")
	if err != nil {
		writeThreadStoreError(w, err)
		return
	}
	failures := s.notifyThreadReplicas(r, updated)
	writeJSON(w, 200, map[string]any{"thread": updated, "invite_failures": failures})
}

func (s *Server) proxyThreadRequest(r *http.Request, t model.ConversationThread, method, path string, body []byte) (*http.Response, error) {
	peer, ok := s.peer(t.OwnerNodeID)
	if !ok {
		return nil, fmt.Errorf("thread owner node %q is not a paired peer", t.OwnerNodeID)
	}
	return s.peerRequest(r, peer, method, path, body)
}

func (s *Server) handlePeerThreadStatus(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetThread(r.PathValue("id"))
	if !ok || t.RemoteReplica {
		writeError(w, 404, "thread_not_found", "canonical thread not found")
		return
	}
	agentID := r.URL.Query().Get("agent_id")
	if _, ok := store.ThreadParticipantFor(t, agentID, r.Header.Get("X-Mesh-Node-ID")); !ok {
		writeError(w, 403, "not_participant", "agent is not a participant on this node")
		return
	}
	writeJSON(w, 200, map[string]any{"thread": t})
}

func writeThreadStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrThreadNotFound):
		writeError(w, 404, "thread_not_found", err.Error())
	case errors.Is(err, store.ErrNotParticipant):
		writeError(w, 403, "not_participant", err.Error())
	case errors.Is(err, store.ErrThreadClosed):
		writeError(w, 409, "thread_not_active", err.Error())
	default:
		writeError(w, 409, "thread_error", err.Error())
	}
}

func copyHTTPResponse(w http.ResponseWriter, resp *http.Response) {
	for key, values := range resp.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
