package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/gateway"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/transfer"
)

type heartbeatRequest struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	ProjectID    string   `json:"project_id,omitempty"`
	Runtime      string   `json:"runtime,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

type sendMessageRequest struct {
	PeerID      string `json:"peer_id"`
	FromAgentID string `json:"from_agent_id"`
	ToAgentID   string `json:"to_agent_id,omitempty"`
	ProjectID   string `json:"project_id,omitempty"`
	Type        string `json:"type"`
	Body        string `json:"body"`
}

type publishContextRequest struct {
	PeerIDs   []string `json:"peer_ids,omitempty"`
	ProjectID string   `json:"project_id"`
	AgentID   string   `json:"agent_id"`
	Kind      string   `json:"kind"`
	Title     string   `json:"title,omitempty"`
	Content   string   `json:"content"`
	Tags      []string `json:"tags,omitempty"`
}

type broadcastMessageRequest struct {
	PeerIDs     []string `json:"peer_ids"`
	FromAgentID string   `json:"from_agent_id"`
	ToAgentID   string   `json:"to_agent_id,omitempty"`
	ProjectID   string   `json:"project_id,omitempty"`
	Type        string   `json:"type"`
	Body        string   `json:"body"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "lan-agent-mesh", "version": gateway.Version})
}

func (s *Server) handleNode(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.nodeInfo())
}

func (s *Server) handlePeers(w http.ResponseWriter, r *http.Request) {
	out := make([]map[string]string, 0, len(s.peers()))
	for _, p := range s.peers() {
		entry := map[string]string{"node_id": p.NodeID, "name": p.Name, "base_url": p.BaseURL, "request_route": "direct"}
		if poll := s.pollFor(p.NodeID); poll != nil && poll.active() {
			entry["request_route"] = "peer_poll"
		}
		out = append(out, entry)
	}
	writeJSON(w, http.StatusOK, map[string]any{"peers": out})
}

func (s *Server) handleAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	var req heartbeatRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "invalid_agent", "agent id and name are required")
		return
	}
	a := model.Agent{ID: req.ID, Name: req.Name, NodeID: s.cfg.NodeID, ProjectID: req.ProjectID, Runtime: req.Runtime, Capabilities: req.Capabilities, LastSeen: now(), Online: true}
	if err := s.store.UpsertAgent(a); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"agents": s.store.Agents()})
}

// A configured worker only accepts work from its local allow-list.
func (s *Server) routableAgents(owner string) []model.Agent {
	agents := s.store.Agents()
	return slices.DeleteFunc(agents, func(agent model.Agent) bool {
		if agent.Runtime != "mesh-adapter" {
			return false
		}
		for _, a := range s.cfg.Adapters {
			if a.ID == agent.ID {
				return !(slices.Contains(a.Owners, owner) || (len(a.Owners) == 0 && owner == s.cfg.NodeID))
			}
		}
		return true
	})
}
func (s *Server) handlePeerAgents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"node": s.nodeInfo(), "agents": s.routableAgents(r.Header.Get("X-Mesh-Node-ID"))})
}

func (s *Server) handleAgentDiscover(w http.ResponseWriter, r *http.Request) {
	peerID := r.URL.Query().Get("peer_id")
	peers := s.peers()
	if peerID != "" {
		peer, ok := s.peer(peerID)
		if !ok {
			writeError(w, http.StatusNotFound, "peer_not_found", "peer is not configured")
			return
		}
		peers = []config.Peer{peer}
	}
	type peerResult struct {
		Node   map[string]any `json:"node,omitempty"`
		Agents []model.Agent  `json:"agents,omitempty"`
		Error  string         `json:"error,omitempty"`
	}
	results := make([]peerResult, 0, len(peers))
	for _, peer := range peers {
		resp, err := s.peerRequest(r, peer, http.MethodGet, "/v1/peer/agents", nil)
		if err != nil {
			results = append(results, peerResult{Error: peer.NodeID + ": " + err.Error()})
			continue
		}
		var payload struct {
			Node   map[string]any `json:"node"`
			Agents []model.Agent  `json:"agents"`
		}
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			results = append(results, peerResult{Error: peer.NodeID + ": " + strings.TrimSpace(string(b))})
			continue
		}
		err = json.NewDecoder(resp.Body).Decode(&payload)
		_ = resp.Body.Close()
		if err != nil {
			results = append(results, peerResult{Error: peer.NodeID + ": " + err.Error()})
			continue
		}
		results = append(results, peerResult{Node: payload.Node, Agents: payload.Agents})
	}
	writeJSON(w, http.StatusOK, map[string]any{"local_node": s.nodeInfo(), "local_agents": s.store.Agents(), "peers": results})
}

func (s *Server) handleContextPublish(w http.ResponseWriter, r *http.Request) {
	var req publishContextRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if req.ProjectID == "" || req.AgentID == "" || req.Kind == "" || req.Content == "" {
		writeError(w, 400, "invalid_context", "project_id, agent_id, kind and content are required")
		return
	}
	if len(req.Content) > 1<<20 {
		writeError(w, 413, "context_too_large", "context content exceeds 1 MiB")
		return
	}
	id, err := newID()
	if err != nil {
		writeError(w, 500, "id_error", err.Error())
		return
	}
	record := model.ContextRecord{ID: id, ProjectID: req.ProjectID, SourceNodeID: s.cfg.NodeID, AgentID: req.AgentID, Kind: req.Kind, Title: req.Title, Content: req.Content, Tags: req.Tags, Version: 1, CreatedAt: now(), UpdatedAt: now()}
	if err := s.store.PutContext(record); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	delivered := make([]string, 0, len(req.PeerIDs))
	failed := make(map[string]string)
	for _, peerID := range req.PeerIDs {
		peer, ok := s.peer(peerID)
		if !ok {
			failed[peerID] = "peer is not configured"
			continue
		}
		body, _ := json.Marshal(record)
		resp, sendErr := s.peerRequest(r, peer, http.MethodPost, "/v1/peer/context/publish", body)
		if sendErr != nil {
			failed[peerID] = sendErr.Error()
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			failed[peerID] = strings.TrimSpace(string(b))
			continue
		}
		_ = resp.Body.Close()
		delivered = append(delivered, peerID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"context_id": id, "stored_local": true, "delivered_to": delivered, "failed_peers": failed})
}

func (s *Server) handlePeerContextPublish(w http.ResponseWriter, r *http.Request) {
	var record model.ContextRecord
	if err := decodeJSON(r, &record); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if record.ID == "" || record.ProjectID == "" || record.AgentID == "" || record.Kind == "" || record.Content == "" {
		writeError(w, 400, "invalid_context", "context id, project, agent, kind and content are required")
		return
	}
	if len(record.Content) > 1<<20 {
		writeError(w, 413, "context_too_large", "context content exceeds 1 MiB")
		return
	}
	record.SourceNodeID = r.Header.Get("X-Mesh-Node-ID")
	if record.Version <= 0 {
		record.Version = 1
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now()
	}
	record.UpdatedAt = now()
	if err := s.store.PutContext(record); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"state": "stored", "context_id": record.ID})
}

func (s *Server) handleContextSearch(w http.ResponseWriter, r *http.Request) {
	projectID, query := r.URL.Query().Get("project_id"), r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	local := s.store.SearchContext(projectID, query, limit)
	peerIDs := strings.Split(r.URL.Query().Get("peer_ids"), ",")
	remote := make([]map[string]any, 0)
	seen := make(map[string]bool)
	for _, item := range local {
		seen[item.ID] = true
	}
	for _, rawID := range peerIDs {
		peerID := strings.TrimSpace(rawID)
		if peerID == "" {
			continue
		}
		peer, ok := s.peer(peerID)
		if !ok {
			remote = append(remote, map[string]any{"peer_id": peerID, "error": "peer is not configured"})
			continue
		}
		q := url.Values{}
		q.Set("project_id", projectID)
		q.Set("q", query)
		q.Set("limit", strconv.Itoa(limit))
		resp, err := s.peerRequest(r, peer, http.MethodGet, "/v1/peer/context/search?"+q.Encode(), nil)
		if err != nil {
			remote = append(remote, map[string]any{"peer_id": peerID, "error": err.Error()})
			continue
		}
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			remote = append(remote, map[string]any{"peer_id": peerID, "error": strings.TrimSpace(string(b))})
			continue
		}
		var payload struct {
			Records []model.ContextRecord `json:"records"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&payload)
		_ = resp.Body.Close()
		if decodeErr != nil {
			remote = append(remote, map[string]any{"peer_id": peerID, "error": decodeErr.Error()})
			continue
		}
		unique := make([]model.ContextRecord, 0, len(payload.Records))
		for _, item := range payload.Records {
			if !seen[item.ID] {
				seen[item.ID] = true
				unique = append(unique, item)
			}
		}
		remote = append(remote, map[string]any{"peer_id": peerID, "records": unique})
	}
	writeJSON(w, http.StatusOK, map[string]any{"local_records": local, "remote_results": remote})
}

func (s *Server) handlePeerContextSearch(w http.ResponseWriter, r *http.Request) {
	projectID, query := r.URL.Query().Get("project_id"), r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	writeJSON(w, http.StatusOK, map[string]any{"records": s.store.SearchContext(projectID, query, limit)})
}

func (s *Server) handleMessageSend(w http.ResponseWriter, r *http.Request) {
	var req sendMessageRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if req.PeerID == "" || req.FromAgentID == "" || req.Body == "" {
		writeError(w, http.StatusBadRequest, "invalid_message", "peer_id, from_agent_id and body are required")
		return
	}
	if req.Type == "" {
		req.Type = "chat"
	}
	id, err := newID()
	if err != nil {
		writeError(w, 500, "id_error", err.Error())
		return
	}
	msg := model.Message{ID: id, ProjectID: req.ProjectID, FromNodeID: s.cfg.NodeID, FromAgentID: req.FromAgentID, ToAgentID: req.ToAgentID, Type: req.Type, Body: req.Body, CreatedAt: now()}
	if req.PeerID == s.cfg.NodeID {
		if err := s.store.AddMessage(msg); err != nil {
			writeError(w, 500, "store_error", err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"message_id": id, "state": "queued_local"})
		return
	}
	peer, ok := s.peer(req.PeerID)
	if !ok {
		writeError(w, http.StatusNotFound, "peer_not_found", "peer is not configured")
		return
	}
	body, _ := json.Marshal(msg)
	resp, err := s.peerRequest(r, peer, http.MethodPost, "/v1/peer/messages", body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "peer_unreachable", err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		writeError(w, http.StatusBadGateway, "peer_rejected", strings.TrimSpace(string(b)))
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"message_id": id, "state": "queued_remote"})
}

func (s *Server) handleMessageBroadcast(w http.ResponseWriter, r *http.Request) {
	var req broadcastMessageRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if len(req.PeerIDs) == 0 || req.FromAgentID == "" || req.Body == "" {
		writeError(w, 400, "invalid_broadcast", "peer_ids, from_agent_id and body are required")
		return
	}
	if req.Type == "" {
		req.Type = "chat"
	}
	id, err := newID()
	if err != nil {
		writeError(w, 500, "id_error", err.Error())
		return
	}
	msg := model.Message{ID: id, ProjectID: req.ProjectID, FromNodeID: s.cfg.NodeID, FromAgentID: req.FromAgentID, ToAgentID: req.ToAgentID, Type: req.Type, Body: req.Body, CreatedAt: now()}
	delivered := make([]string, 0, len(req.PeerIDs))
	failed := make(map[string]string)
	body, _ := json.Marshal(msg)
	for _, peerID := range req.PeerIDs {
		peer, ok := s.peer(peerID)
		if !ok {
			failed[peerID] = "peer is not configured"
			continue
		}
		resp, sendErr := s.peerRequest(r, peer, http.MethodPost, "/v1/peer/messages", body)
		if sendErr != nil {
			failed[peerID] = sendErr.Error()
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			failed[peerID] = strings.TrimSpace(string(b))
			continue
		}
		_ = resp.Body.Close()
		delivered = append(delivered, peerID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"message_id": id, "delivered_to": delivered, "failed_peers": failed})
}

func (s *Server) handlePeerMessage(w http.ResponseWriter, r *http.Request) {
	var msg model.Message
	if err := decodeJSON(r, &msg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	peerID := r.Header.Get("X-Mesh-Node-ID")
	if msg.ID == "" || msg.Body == "" || msg.FromAgentID == "" {
		writeError(w, http.StatusBadRequest, "invalid_message", "message id, sender agent and body are required")
		return
	}
	msg.FromNodeID = peerID
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = now()
	}
	if err := s.store.AddMessage(msg); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"state": "queued"})
}

func (s *Server) handleMessageInbox(w http.ResponseWriter, r *http.Request) {
	agentID := r.URL.Query().Get("agent_id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	writeJSON(w, http.StatusOK, map[string]any{"messages": s.store.Inbox(agentID, limit)})
}

func (s *Server) handleMessageAck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AgentID string `json:"agent_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if req.AgentID == "" {
		writeError(w, 400, "missing_agent", "agent_id is required")
		return
	}
	ok, err := s.store.AckMessage(r.PathValue("id"), req.AgentID)
	if err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	if !ok {
		writeError(w, 404, "message_not_found", "message not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": "acknowledged"})
}

func (s *Server) validateTransferThread(r *http.Request, threadID, requesterAgentID, requesterNodeID, targetAgentID, targetNodeID string) error {
	if threadID == "" {
		if s.cfg.AllowLegacyTransfers {
			return nil
		}
		return errors.New("thread_id is required for transfers")
	}
	if targetAgentID == "" {
		return fmt.Errorf("target_agent_id is required for a thread-bound transfer")
	}
	thread, ok := s.store.GetThread(threadID)
	if !ok {
		return fmt.Errorf("associated conversation thread was not found")
	}
	localAgentID := requesterAgentID
	if requesterNodeID != s.cfg.NodeID {
		localAgentID = targetAgentID
	}
	canonical, err := s.canonicalThreadForAgent(r, thread, localAgentID)
	if err != nil {
		return fmt.Errorf("cannot verify canonical conversation state: %w", err)
	}
	if canonical.Status != "active" {
		return fmt.Errorf("associated conversation must be active before data transfer")
	}
	if _, ok := store.ThreadParticipantFor(canonical, requesterAgentID, requesterNodeID); !ok {
		return fmt.Errorf("requesting Agent is not a participant in the associated conversation on its claimed node")
	}
	if _, ok := store.ThreadParticipantFor(canonical, targetAgentID, targetNodeID); !ok {
		return fmt.Errorf("source Agent is not a participant in the associated conversation on the source node")
	}
	return nil
}

func (s *Server) handleTransferRequest(w http.ResponseWriter, r *http.Request) {
	var req model.TransferRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	peerID := r.URL.Query().Get("peer_id")
	if peerID == "" {
		writeError(w, 400, "missing_peer", "peer_id query parameter is required")
		return
	}
	if req.RequesterAgentID == "" || req.SourceShare == "" || req.DestinationShare == "" || req.DestinationPath == "" {
		writeError(w, 400, "invalid_transfer", "requester_agent_id, source_share, destination_share and destination_path are required")
		return
	}
	if err := s.validateTransferThread(r, req.ThreadID, req.RequesterAgentID, s.cfg.NodeID, req.TargetAgentID, peerID); err != nil {
		writeError(w, 403, "thread_authorization_failed", err.Error())
		return
	}
	peer, ok := s.peer(peerID)
	if !ok {
		writeError(w, 404, "peer_not_found", "peer is not configured")
		return
	}
	if _, err := s.sharePath(req.DestinationShare, req.DestinationPath, false, true, false); err != nil {
		writeError(w, 403, "destination_denied", err.Error())
		return
	}
	destShare, _ := s.share(req.DestinationShare)
	destPath, _ := transfer.SafeJoin(destShare.Path, req.DestinationPath)
	if _, err := os.Lstat(destPath); err == nil {
		writeError(w, 409, "destination_exists", "destination already exists; overwrite is not supported in this MVP")
		return
	} else if !os.IsNotExist(err) {
		writeError(w, 400, "invalid_destination", err.Error())
		return
	}
	id, err := newID()
	if err != nil {
		writeError(w, 500, "id_error", err.Error())
		return
	}
	req.ID = id
	outbound := model.Transfer{ID: id, Direction: "outbound", State: "pending", RequesterNodeID: s.cfg.NodeID, RequesterAgentID: req.RequesterAgentID, ThreadID: req.ThreadID, TargetAgentID: req.TargetAgentID, PeerNodeID: peerID, SourceShare: req.SourceShare, SourcePath: req.SourcePath, DestinationShare: req.DestinationShare, DestinationPath: req.DestinationPath, Purpose: req.Purpose, CreatedAt: now(), UpdatedAt: now()}
	if err := s.store.PutTransfer(outbound); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	body, _ := json.Marshal(req)
	resp, err := s.peerRequest(r, peer, http.MethodPost, "/v1/peer/transfers/requests", body)
	if err != nil {
		outbound.State = "failed"
		outbound.Error = err.Error()
		outbound.UpdatedAt = now()
		_ = s.store.PutTransfer(outbound)
		writeError(w, 502, "peer_unreachable", err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		outbound.State = "failed"
		outbound.Error = strings.TrimSpace(string(b))
		outbound.UpdatedAt = now()
		_ = s.store.PutTransfer(outbound)
		writeError(w, 502, "peer_rejected", outbound.Error)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"transfer_id": id, "thread_id": req.ThreadID, "state": "pending_source_approval"})
}

func (s *Server) handlePeerTransferRequest(w http.ResponseWriter, r *http.Request) {
	var req model.TransferRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	peerID := r.Header.Get("X-Mesh-Node-ID")
	if req.ID == "" || req.RequesterAgentID == "" || req.SourceShare == "" || req.SourcePath == "" {
		writeError(w, 400, "invalid_transfer", "transfer id, requester agent, source share and source path are required")
		return
	}
	if err := s.validateTransferThread(r, req.ThreadID, req.RequesterAgentID, peerID, req.TargetAgentID, s.cfg.NodeID); err != nil {
		writeError(w, 403, "thread_authorization_failed", err.Error())
		return
	}
	if _, ok := s.share(req.SourceShare); !ok {
		writeError(w, 403, "unknown_share", "source share is not configured on this node")
		return
	}
	inbound := model.Transfer{ID: req.ID, Direction: "inbound", State: "pending", RequesterNodeID: peerID, RequesterAgentID: req.RequesterAgentID, ThreadID: req.ThreadID, TargetAgentID: req.TargetAgentID, PeerNodeID: peerID, SourceShare: req.SourceShare, SourcePath: req.SourcePath, DestinationShare: req.DestinationShare, DestinationPath: req.DestinationPath, Purpose: req.Purpose, CreatedAt: now(), UpdatedAt: now()}
	if existing, ok := s.store.GetTransfer(req.ID); ok && existing.Direction == "inbound" {
		writeJSON(w, http.StatusAccepted, map[string]string{"state": existing.State})
		return
	}
	if err := s.store.PutTransfer(inbound); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"state": "pending"})
}

func (s *Server) handleTransferInbox(w http.ResponseWriter, r *http.Request) {
	agentID := r.URL.Query().Get("agent_id")
	items := s.store.Transfers("inbound", "pending", 200)
	if agentID != "" {
		filtered := make([]model.Transfer, 0, len(items))
		for _, t := range items {
			if t.TargetAgentID == "" || t.TargetAgentID == agentID {
				filtered = append(filtered, t)
			}
		}
		items = filtered
	}
	publicItems := make([]map[string]any, 0, len(items))
	for _, t := range items {
		publicItems = append(publicItems, map[string]any{
			"id": t.ID, "thread_id": t.ThreadID, "state": t.State, "requester_node_id": t.RequesterNodeID,
			"requester_agent_id": t.RequesterAgentID, "target_agent_id": t.TargetAgentID,
			"source_share": t.SourceShare, "source_path": t.SourcePath,
			"destination_share": t.DestinationShare, "destination_path": t.DestinationPath,
			"purpose": t.Purpose, "created_at": t.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": publicItems})
}

func (s *Server) handleTransferDecision(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, ok := s.store.GetTransfer(id)
	if !ok || t.Direction != "inbound" {
		writeError(w, 404, "transfer_not_found", "inbound transfer request not found")
		return
	}
	if t.State != "pending" {
		writeError(w, 409, "transfer_not_pending", "transfer request has already been decided")
		return
	}
	var decision model.TransferDecision
	if err := decodeJSON(r, &decision); err != nil {
		writeError(w, 400, "invalid_json", err.Error())
		return
	}
	if decision.Decision != "approve" && decision.Decision != "deny" {
		writeError(w, 400, "invalid_decision", "decision must be approve or deny")
		return
	}
	if t.TargetAgentID != "" && decision.AgentID != t.TargetAgentID {
		writeError(w, 403, "wrong_agent", "only the designated target agent may approve this request")
		return
	}
	if t.ThreadID == "" && !s.cfg.AllowLegacyTransfers && decision.Decision == "approve" {
		writeError(w, 403, "thread_required", "request a new transfer in an active thread")
		return
	}
	if t.ThreadID != "" {
		if decision.AgentID == "" || decision.AgentID != t.TargetAgentID {
			writeError(w, 403, "wrong_agent", "thread-bound transfer requires approval from its designated source Agent")
			return
		}
		thread, ok := s.store.GetThread(t.ThreadID)
		if !ok {
			writeError(w, 409, "thread_not_active", "the associated conversation is unavailable")
			return
		}
		if _, ok := store.ThreadParticipantFor(thread, t.RequesterAgentID, t.RequesterNodeID); !ok {
			writeError(w, 403, "thread_authorization_failed", "requesting Agent is no longer a participant in the associated thread")
			return
		}
		if _, ok := store.ThreadParticipantFor(thread, decision.AgentID, s.cfg.NodeID); !ok {
			writeError(w, 403, "thread_authorization_failed", "approving Agent is not a participant in the associated thread")
			return
		}
		if decision.Decision == "approve" {
			canonical, err := s.canonicalThreadForAgent(r, thread, decision.AgentID)
			if err != nil || canonical.Status != "active" {
				writeError(w, 409, "thread_not_active", "the associated conversation must be reachable and active for source approval")
				return
			}
			if _, ok := store.ThreadParticipantFor(canonical, t.RequesterAgentID, t.RequesterNodeID); !ok {
				writeError(w, 403, "thread_authorization_failed", "requesting Agent is no longer a participant in the canonical thread")
				return
			}
			if _, ok := store.ThreadParticipantFor(canonical, decision.AgentID, s.cfg.NodeID); !ok {
				writeError(w, 403, "thread_authorization_failed", "approving Agent is not a participant in the canonical thread")
				return
			}
		}
	}
	if decision.Decision == "deny" {
		t.State = "denied"
		t.Error = decision.Reason
	} else if decision.Decision == "approve" {
		sourcePath, err := s.sharePath(t.SourceShare, t.SourcePath, true, false, true)
		if err != nil {
			writeError(w, 403, "source_denied", err.Error())
			return
		}
		snapshotPath := filepath.Join(s.snapshotDir, id+".snapshot")
		snap, err := transfer.CreateSnapshot(sourcePath, snapshotPath)
		if err != nil {
			writeError(w, 400, "snapshot_failed", err.Error())
			return
		}
		t.Kind, t.FileName, t.SHA256, t.Size, t.SnapshotPath = snap.Kind, snap.FileName, snap.SHA256, snap.Size, snap.Path
		t.TransferToken, err = randomToken(32)
		if err != nil {
			_ = os.Remove(snapshotPath)
			writeError(w, 500, "token_error", err.Error())
			return
		}
		t.State = "approved"
		t.ExpiresAt = now().Add(30 * time.Minute)
	} else {
		writeError(w, 400, "invalid_decision", "decision must be approve or deny")
		return
	}
	t.UpdatedAt = now()
	if err := s.store.PutTransfer(t); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, statusOf(t))
}

func (s *Server) handlePeerTransferStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, ok := s.store.GetTransfer(id)
	if !ok || t.Direction != "inbound" {
		writeError(w, 404, "transfer_not_found", "transfer not found")
		return
	}
	if t.RequesterNodeID != r.Header.Get("X-Mesh-Node-ID") {
		writeError(w, 403, "wrong_requester", "transfer belongs to another peer")
		return
	}
	if t.ThreadID == "" && !s.cfg.AllowLegacyTransfers {
		writeError(w, 403, "thread_required", "legacy transfers are disabled")
		return
	}
	if t.State == "approved" && !t.ExpiresAt.IsZero() && !now().Before(t.ExpiresAt) {
		t = s.expireSnapshot(t)
	}
	st := statusOf(t)
	if st.State == "approved" {
		st.Token = t.TransferToken
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePeerTransferContent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, ok := s.store.GetTransfer(id)
	if !ok || t.Direction != "inbound" {
		writeError(w, 404, "transfer_not_found", "transfer not found")
		return
	}
	if t.RequesterNodeID != r.Header.Get("X-Mesh-Node-ID") {
		writeError(w, 403, "wrong_requester", "transfer belongs to another peer")
		return
	}
	if t.ThreadID == "" && !s.cfg.AllowLegacyTransfers {
		writeError(w, 403, "thread_required", "legacy transfers are disabled")
		return
	}
	if t.State == "approved" && !t.ExpiresAt.IsZero() && !now().Before(t.ExpiresAt) {
		t = s.expireSnapshot(t)
	}
	provided := r.Header.Get("X-Transfer-Token")
	if t.State != "approved" || len(provided) != len(t.TransferToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(t.TransferToken)) != 1 {
		writeError(w, 403, "transfer_not_authorized", "transfer is not approved or token is invalid")
		return
	}
	f, err := os.Open(t.SnapshotPath)
	if err != nil {
		writeError(w, 410, "snapshot_missing", "approved snapshot is no longer available")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(t.Size, 10))
	w.Header().Set("X-Mesh-File-Kind", t.Kind)
	w.Header().Set("X-Mesh-File-Name", t.FileName)
	w.Header().Set("X-Mesh-SHA256", t.SHA256)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) fetchRemoteStatus(r *http.Request, t model.Transfer) (model.TransferStatus, error) {
	if t.ThreadID == "" && !s.cfg.AllowLegacyTransfers {
		return model.TransferStatus{}, errors.New("legacy transfers are disabled")
	}
	peer, ok := s.peer(t.PeerNodeID)
	if !ok {
		return model.TransferStatus{}, errors.New("peer is no longer configured")
	}
	resp, err := s.peerRequest(r, peer, http.MethodGet, "/v1/peer/transfers/"+t.ID, nil)
	if err != nil {
		return model.TransferStatus{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return model.TransferStatus{}, fmt.Errorf("peer status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var st model.TransferStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return st, err
	}
	if st.ID != t.ID || st.ThreadID != t.ThreadID {
		return st, errors.New("transfer identity mismatch")
	}
	return st, nil
}

func (s *Server) handleTransferStatus(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetTransfer(r.PathValue("id"))
	if !ok || t.Direction != "outbound" {
		writeError(w, 404, "transfer_not_found", "outbound transfer not found")
		return
	}
	// Completion belongs to the receiver. A remote approval cannot undo it,
	// even if a download finishes while this read is in flight.
	if t.State == "completed" {
		writeJSON(w, http.StatusOK, statusOf(t))
		return
	}
	st, err := s.fetchRemoteStatus(r, t)
	if current, ok := s.store.GetTransfer(t.ID); ok && current.State == "completed" {
		writeJSON(w, http.StatusOK, statusOf(current))
		return
	}
	if err != nil {
		writeError(w, 502, "status_unavailable", err.Error())
		return
	}
	st.Token = ""
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleTransferDownload(w http.ResponseWriter, r *http.Request) {
	t, ok := s.store.GetTransfer(r.PathValue("id"))
	if !ok || t.Direction != "outbound" {
		writeError(w, 404, "transfer_not_found", "outbound transfer not found")
		return
	}
	if t.State == "completed" {
		writeJSON(w, http.StatusOK, map[string]any{"transfer_id": t.ID, "thread_id": t.ThreadID, "state": "completed", "destination_share": t.DestinationShare, "destination_path": t.DestinationPath})
		return
	}
	st, err := s.fetchRemoteStatus(r, t)
	if err != nil {
		writeError(w, 502, "status_unavailable", err.Error())
		return
	}
	if st.State != "approved" {
		writeError(w, 409, "not_approved", "source agent has not approved this transfer")
		return
	}
	peer, _ := s.peer(t.PeerNodeID)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, strings.TrimRight(peer.BaseURL, "/")+"/v1/peer/transfers/"+t.ID+"/content", nil)
	if err != nil {
		writeError(w, 500, "request_error", err.Error())
		return
	}
	req.Header.Set("Authorization", "Bearer "+peer.Token)
	req.Header.Set("X-Mesh-Node-ID", s.cfg.NodeID)
	req.Header.Set("X-Transfer-Token", st.Token)
	resp, err := s.peerClient(peer).Do(req)
	if err != nil {
		writeError(w, 502, "download_failed", err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		writeError(w, 502, "download_rejected", strings.TrimSpace(string(b)))
		return
	}
	kind := resp.Header.Get("X-Mesh-File-Kind")
	if kind != st.Kind || (kind != "file" && kind != "directory") {
		writeError(w, 502, "invalid_transfer_metadata", "remote file metadata is invalid")
		return
	}
	share, ok := s.share(t.DestinationShare)
	if !ok || !share.Write {
		writeError(w, 403, "destination_denied", "destination share is not writable")
		return
	}
	dest, err := transfer.SafeJoin(share.Path, t.DestinationPath)
	if err != nil {
		writeError(w, 400, "invalid_destination", err.Error())
		return
	}
	if _, err := os.Lstat(dest); err == nil {
		writeError(w, 409, "destination_exists", "destination already exists; refusing to overwrite")
		return
	} else if !os.IsNotExist(err) {
		writeError(w, 400, "invalid_destination", err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		writeError(w, 500, "destination_error", err.Error())
		return
	}
	tmpFile := dest + ".mesh-partial-" + t.ID
	out, err := os.OpenFile(tmpFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		writeError(w, 500, "destination_error", err.Error())
		return
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), resp.Body)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpFile)
		if copyErr != nil {
			writeError(w, 502, "download_failed", copyErr.Error())
		} else {
			writeError(w, 500, "write_failed", closeErr.Error())
		}
		return
	}
	if hex.EncodeToString(h.Sum(nil)) != st.SHA256 || n != st.Size {
		_ = os.Remove(tmpFile)
		writeError(w, 502, "integrity_check_failed", "download size or SHA-256 does not match approved snapshot")
		return
	}
	if kind == "file" {
		if err := os.Rename(tmpFile, dest); err != nil {
			_ = os.Remove(tmpFile)
			writeError(w, 500, "commit_failed", err.Error())
			return
		}
	} else {
		tmpDir := dest + ".mesh-staging-" + t.ID
		_ = os.RemoveAll(tmpDir)
		if err := transfer.ExtractDirectorySnapshot(tmpFile, tmpDir); err != nil {
			_ = os.Remove(tmpFile)
			_ = os.RemoveAll(tmpDir)
			writeError(w, 502, "extract_failed", err.Error())
			return
		}
		_ = os.Remove(tmpFile)
		if err := os.Rename(tmpDir, dest); err != nil {
			_ = os.RemoveAll(tmpDir)
			writeError(w, 500, "commit_failed", err.Error())
			return
		}
	}
	t.State, t.Kind, t.FileName, t.SHA256, t.Size, t.UpdatedAt = "completed", st.Kind, st.FileName, st.SHA256, st.Size, now()
	if err := s.store.PutTransfer(t); err != nil {
		writeError(w, 500, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transfer_id": t.ID, "thread_id": t.ThreadID, "state": "completed", "destination": filepath.ToSlash(t.DestinationShare + "/" + t.DestinationPath), "sha256": st.SHA256, "size": st.Size})
}

func (s *Server) handleShares(w http.ResponseWriter, r *http.Request) {
	items := make([]map[string]any, 0, len(s.cfg.Shares))
	for _, sh := range s.cfg.Shares {
		items = append(items, map[string]any{"name": sh.Name, "read": sh.Read, "write": sh.Write, "allow_send": sh.AllowSend})
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": items})
}

func (s *Server) handleFSList(w http.ResponseWriter, r *http.Request) {
	shareName, rel := r.URL.Query().Get("share"), r.URL.Query().Get("path")
	full, err := s.sharePath(shareName, rel, true, false, false)
	if err != nil {
		writeError(w, 403, "read_denied", err.Error())
		return
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		writeError(w, 400, "list_failed", err.Error())
		return
	}
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		out = append(out, map[string]any{"name": entry.Name(), "is_dir": info.IsDir(), "size": info.Size(), "modified_at": info.ModTime().UTC()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"share": shareName, "path": filepath.ToSlash(rel), "entries": out})
}

func (s *Server) handleFSRead(w http.ResponseWriter, r *http.Request) {
	shareName, rel := r.URL.Query().Get("share"), r.URL.Query().Get("path")
	full, err := s.sharePath(shareName, rel, true, false, false)
	if err != nil {
		writeError(w, 403, "read_denied", err.Error())
		return
	}
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		writeError(w, 400, "read_not_supported", "file must be a regular file no larger than 1 MiB; use transfer requests for larger files")
		return
	}
	b, err := os.ReadFile(full)
	if err != nil {
		writeError(w, 400, "read_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"share": shareName, "path": filepath.ToSlash(rel), "encoding": "utf-8", "content": string(b), "size": len(b)})
}
