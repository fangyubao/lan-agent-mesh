package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
)

// A paired HTTPS node can collect Mesh operations over an outbound long poll.
// The poll is a rendezvous, never a durable queue. Only the canonical owner
// writes task state. A dispatched operation must never be retried via direct HTTP.
type peerPoll struct {
	requests chan peerCall
	waiting  atomic.Int32
	lastPoll atomic.Int64
	pending  sync.Map // random call ID -> chan peerReply, scoped to one peer
}

type peerCall struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}
type peerReply struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

const maxReply = 32 << 20

func (p *peerPoll) active() bool {
	return p.waiting.Load() > 0 || time.Since(time.UnixMilli(p.lastPoll.Load())) < time.Second
}

func (p *peerPoll) call(parent context.Context, method, path string, body []byte) (*http.Response, error, bool) {
	if !p.active() {
		return nil, nil, false
	}
	id, err := newID()
	if err != nil {
		return nil, err, true
	}
	result := make(chan peerReply, 1)
	p.pending.Store(id, result)
	defer p.pending.Delete(id)
	// Briefly allow the next poll to arrive during a burst. Falling back
	// to a direct call is safe only before the unbuffered handoff.
	select {
	case p.requests <- peerCall{id, method, path, body}:
	case <-parent.Done():
		return nil, parent.Err(), true
	case <-time.After(400 * time.Millisecond):
		return nil, nil, false
	}
	select {
	case reply := <-result:
		return &http.Response{
			StatusCode: reply.Status, Status: fmt.Sprintf("%d %s", reply.Status, http.StatusText(reply.Status)),
			Header: http.Header{"Content-Type": {"application/json"}},
			Body:   io.NopCloser(bytes.NewReader(reply.Body)),
		}, nil, true
	case <-parent.Done():
		return nil, parent.Err(), true
	case <-time.After(35 * time.Second):
		return nil, errors.New("peer reply timed out"), true
	}
}

func (s *Server) handlePoll(w http.ResponseWriter, r *http.Request) {
	p := s.pollFor(r.Header.Get("X-Mesh-Node-ID"))
	if p == nil || r.TLS == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	p.waiting.Add(1)
	defer p.waiting.Add(-1)
	select {
	case <-r.Context().Done():
		return
	case <-time.After(20 * time.Second):
		p.lastPoll.Store(time.Now().UnixMilli())
		w.WriteHeader(http.StatusNoContent)
	case call := <-p.requests:
		p.lastPoll.Store(time.Now().UnixMilli())
		writeJSON(w, 200, call)
	}
}

func (s *Server) handleReply(w http.ResponseWriter, r *http.Request) {
	p := s.pollFor(r.Header.Get("X-Mesh-Node-ID"))
	if p == nil || r.TLS == nil {
		http.NotFound(w, r)
		return
	}
	id := r.PathValue("id")
	dest, ok := p.pending.Load(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var reply peerReply
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReply+1024)).Decode(&reply); err != nil || reply.Status < 200 || reply.Status > 599 || len(reply.Body) == 0 {
		writeError(w, 400, "invalid_reply", "invalid peer response")
		return
	}
	if !p.pending.CompareAndDelete(id, dest) {
		http.NotFound(w, r)
		return
	}
	dest.(chan peerReply) <- reply
	w.WriteHeader(http.StatusNoContent)
}

// Only dispatch to the peer JSON mux. Never use a URL from a poll for
// networking, expose local-only routes, or accept a caller-supplied identity.
func (s *Server) dispatchPeer(ctx context.Context, peer config.Peer, call peerCall) peerReply {
	u, err := url.ParseRequestURI(call.Path)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/v1/peer/") || (call.Method != "GET" && call.Method != "POST") || len(call.Body) > 2<<20 {
		return peerReply{400, json.RawMessage(`{"error":"invalid peer call"}`)}
	}
	r, err := http.NewRequestWithContext(ctx, call.Method, "https://localhost"+call.Path, bytes.NewReader(call.Body))
	if err != nil {
		return peerReply{400, json.RawMessage(`{"error":"invalid path"}`)}
	}
	r.Header.Set("X-Mesh-Node-ID", peer.NodeID)
	r.Header.Set("Authorization", "Bearer "+peer.Token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.recoverMiddleware(s.paired).ServeHTTP(w, r)
	if w.Body.Len() > maxReply {
		return peerReply{413, json.RawMessage(`{"error":"peer response too large"}`)}
	}
	if !json.Valid(w.Body.Bytes()) {
		return peerReply{404, json.RawMessage(`{"error":"unsupported peer operation"}`)}
	}
	return peerReply{w.Code, w.Body.Bytes()}
}

func (s *Server) nextPeerCall(parent context.Context, peer config.Peer) (peerCall, error) {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	resp, err := s.directRequest(ctx, peer, "GET", "/v1/peer/poll", nil)
	if err != nil {
		return peerCall{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return peerCall{}, nil
	}
	var call peerCall
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 3<<20)).Decode(&call) != nil || len(call.ID) != 36 || strings.ContainsAny(call.ID, "/\\?#%") {
		return peerCall{}, errors.New("peer polling unavailable")
	}
	return call, nil
}

func (s *Server) respondPeer(parent context.Context, peer config.Peer, call peerCall) {
	ctx, cancel := context.WithTimeout(parent, 32*time.Second)
	defer cancel()
	reply := s.dispatchPeer(ctx, peer, call)
	body, err := json.Marshal(reply)
	if err != nil {
		return
	}
	resp, err := s.directRequest(ctx, peer, "POST", "/v1/peer/replies/"+url.PathEscape(call.ID), body)
	if err == nil {
		resp.Body.Close()
	}
}

func (s *Server) pullPeer(ctx context.Context, peer config.Peer) {
	// Keep polling while a chat.next is waiting. Limit in-flight work per peer.
	slots := make(chan struct{}, 16)
	var wg sync.WaitGroup
	defer wg.Wait()
	delay := time.Second
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case slots <- struct{}{}:
		}
		call, err := s.nextPeerCall(ctx, peer)
		if err != nil || call.ID == "" {
			<-slots
			if err != nil {
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
				delay = min(delay*2, 15*time.Second)
			} else {
				delay = time.Second
			}
			continue
		}
		delay = time.Second
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			s.respondPeer(ctx, peer, call)
		}()
	}
}
