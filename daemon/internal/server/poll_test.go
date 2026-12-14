package server

import (
	"context"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestInvitationDeadlineAndFanout(t *testing.T) {
	var hits atomic.Int32
	online := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(202)
	}))
	defer online.Close()
	var stalls atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		stalls.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(4 * time.Second):
		}
	}))
	defer slow.Close()
	s := &Server{cfg: &config.Config{NodeID: "owner", Peers: []config.Peer{
		{NodeID: "a", BaseURL: slow.URL}, {NodeID: "b", BaseURL: slow.URL}, {NodeID: "z", BaseURL: online.URL},
	}}, client: online.Client()}
	participants := []model.ThreadParticipant{{NodeID: "a"}, {NodeID: "b"}, {NodeID: "z", AgentID: "x"}, {NodeID: "z", AgentID: "y"}, {NodeID: "owner"}}
	start := time.Now()
	failed := s.notifyThreadReplicas(httptest.NewRequest("POST", "/", nil), model.ConversationThread{Participants: participants})
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond || hits.Load() != 1 || stalls.Load() != 2 || len(failed) != 2 || failed["a"] == "" || failed["b"] == "" {
		t.Fatalf("took %v: slow=%d healthy=%d failures=%v", elapsed, stalls.Load(), hits.Load(), failed)
	}
}

func TestOneWayPeerPolling(t *testing.T) {
	const key = "only-these-two-nodes-are-paired"
	node := func(id, other, base string) *Server {
		s, err := New(&config.Config{NodeID: id, LocalAPIToken: "local-" + id, StateDir: t.TempDir(), Peers: []config.Peer{{NodeID: other, BaseURL: base, Token: key}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.store.Close() })
		return s
	}
	worker := node("worker", "owner", "https://127.0.0.1:1")
	ts := httptest.NewTLSServer(worker.Handler())
	defer ts.Close()
	owner := node("owner", "worker", ts.URL)
	owner.client = ts.Client()
	peer := owner.cfg.Peers[0]
	for _, path := range []string{"/v1/node", "/v1/peer/poll", "/v1/peer/transfers/id", "/v1/peer/../node", "https://invalid/v1/peer/agents", "/mcp", "/v1/peer/tasks?agent_id=unknown"} {
		reply := owner.dispatchPeer(context.Background(), peer, peerCall{Method: "GET", Path: path})
		if path == "/v1/peer/tasks?agent_id=unknown" {
			if reply.Status != 200 {
				t.Fatal("valid peer list failed")
			}
		} else if reply.Status < 400 {
			t.Fatalf("unexpectedly accessible %s", path)
		}
	}
	res, err := ts.Client().Get(ts.URL + "/v1/peer/poll")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatal("unauthorized poll accepted")
	}
	_, err = owner.store.CreateTask(store.Task{ID: "one", Owner: "planner", OwnerNode: "owner", TargetNode: "worker", Target: "echo", Input: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	stopped := make(chan struct{})
	go func() { defer close(stopped); owner.pullPeer(ctx, peer) }()
	defer func() { cancel(); <-stopped }()
	for !worker.polls["owner"].active() {
		if ctx.Err() != nil {
			t.Fatal("poll never reached worker")
		}
		time.Sleep(5 * time.Millisecond)
	}
	call := func(method, path, body string, want int) {
		var data []byte
		if body != "" {
			data = []byte(body)
		}
		resp, err := worker.peerRequestContext(ctx, worker.cfg.Peers[0], method, "/v1/peer/tasks/one"+path, data)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d, expected %d", method, path, resp.StatusCode, want)
		}
	}
	call("GET", "?agent_id=planner", "", 403)
	call("POST", "/claim", `{"agent_id":"echo"}`, 200)
	call("POST", "/claim", `{"agent_id":"echo"}`, 409)
	call("POST", "/update", `{"agent_id":"echo","state":"completed","attempt":1,"result":"done"}`, 200)
	task, err := owner.store.Task("one", "owner", "planner")
	if err != nil || task.Result != "done" || task.Attempt != 1 {
		t.Fatalf("owner did not receive result: %#v %v", task, err)
	}
}

func TestPollCancellationDoesNotReplay(t *testing.T) {
	poll := &peerPoll{requests: make(chan peerCall)}
	poll.waiting.Add(1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-poll.requests:
			cancel()
		case <-ctx.Done():
		}
	}()
	if _, err, sent := poll.call(ctx, "POST", "/v1/peer/messages", nil); !sent || err == nil {
		t.Fatal("lost reply must not cause a second delivery")
	}
	poll.pending.Range(func(_, _ any) bool { t.Fatal("leaked pending request"); return false })
}
