package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
)

func TestPersistentMultiAgentConversationLoopAcrossNodes(t *testing.T) {
	root := t.TempDir()
	secretAB := "ab0123456789abcdef0123456789abcdef"
	secretAC := "ac0123456789abcdef0123456789abcdef"
	cfgA := &config.Config{NodeID: "node-a", NodeName: "A", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-a-0123456789", StateDir: filepath.Join(root, "state-a"), AllowInsecurePeerHTTP: true, Peers: []config.Peer{{NodeID: "node-b", Name: "B", Token: secretAB}, {NodeID: "node-c", Name: "C", Token: secretAC}}}
	cfgB := &config.Config{NodeID: "node-b", NodeName: "B", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-b-0123456789", StateDir: filepath.Join(root, "state-b"), AllowInsecurePeerHTTP: true, Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: secretAB}}}
	cfgC := &config.Config{NodeID: "node-c", NodeName: "C", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-c-0123456789", StateDir: filepath.Join(root, "state-c"), AllowInsecurePeerHTTP: true, Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: secretAC}}}

	svcA, err := New(cfgA)
	if err != nil {
		t.Fatal(err)
	}
	defer svcA.store.Close()
	svcB, err := New(cfgB)
	if err != nil {
		t.Fatal(err)
	}
	defer svcB.store.Close()
	svcC, err := New(cfgC)
	if err != nil {
		t.Fatal(err)
	}
	defer svcC.store.Close()
	httpA := httptest.NewServer(svcA.Handler())
	defer httpA.Close()
	httpB := httptest.NewServer(svcB.Handler())
	defer httpB.Close()
	httpC := httptest.NewServer(svcC.Handler())
	defer httpC.Close()
	cfgA.Peers[0].BaseURL, cfgA.Peers[1].BaseURL = httpB.URL, httpC.URL
	cfgB.Peers[0].BaseURL = httpA.URL
	cfgC.Peers[0].BaseURL = httpA.URL

	start := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/start", cfgA.LocalAPIToken, map[string]any{
		"project_id": "project-1", "owner_agent_id": "agent-a", "goal": "Clarify the backend authentication refresh design",
		"summary":      "Discuss refresh token behavior; request evidence for edge cases.",
		"participants": []map[string]any{{"node_id": "node-b", "agent_id": "agent-b", "runtime": "codex", "role": "backend"}},
	})
	var started struct {
		Thread struct {
			ID           string `json:"id"`
			Status       string `json:"status"`
			LastSequence int64  `json:"last_sequence"`
		} `json:"thread"`
		InviteFailures map[string]string `json:"invite_failures"`
	}
	decodeResponse(t, start, &started)
	threadID := started.Thread.ID
	if threadID == "" || started.Thread.Status != "active" || started.Thread.LastSequence != 1 {
		t.Fatalf("unexpected thread start: %#v", started)
	}
	if len(started.InviteFailures) != 0 {
		t.Fatalf("thread invite failed: %#v", started.InviteFailures)
	}

	// B receives the goal from A via its local daemon's remote-thread proxy.
	bNext := doJSON(t, http.MethodGet, httpB.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-b&wait_ms=100", cfgB.LocalAPIToken, nil)
	var bPayload struct {
		Messages []struct {
			Body     string `json:"body"`
			Sequence int64  `json:"sequence"`
		} `json:"messages"`
		NextSequence int64 `json:"next_sequence"`
	}
	decodeResponse(t, bNext, &bPayload)
	if len(bPayload.Messages) != 1 || bPayload.Messages[0].Body != "Clarify the backend authentication refresh design" {
		t.Fatalf("B did not receive goal: %#v", bPayload)
	}
	ackB := doJSON(t, http.MethodPost, httpB.URL+"/v1/threads/"+threadID+"/ack", cfgB.LocalAPIToken, map[string]any{"agent_id": "agent-b", "sequence": bPayload.NextSequence})
	ackB.Body.Close()

	// B answers. The reply is stored by A, not copied into the model context by the daemon.
	bReply := doJSON(t, http.MethodPost, httpB.URL+"/v1/threads/"+threadID+"/messages", cfgB.LocalAPIToken, map[string]any{"from_agent_id": "agent-b", "body": "Access tokens last 15 minutes; refresh tokens last 7 days."})
	var bReplyPayload map[string]any
	decodeResponse(t, bReply, &bReplyPayload)

	// A sees B's reply, then asks a follow-up in the same persistent thread.
	aNext := doJSON(t, http.MethodGet, httpA.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-a", cfgA.LocalAPIToken, nil)
	var aPayload struct {
		Messages []struct {
			Body     string `json:"body"`
			Sequence int64  `json:"sequence"`
		} `json:"messages"`
		NextSequence int64 `json:"next_sequence"`
	}
	decodeResponse(t, aNext, &aPayload)
	if len(aPayload.Messages) != 1 || aPayload.Messages[0].Body != "Access tokens last 15 minutes; refresh tokens last 7 days." {
		t.Fatalf("A did not receive B's reply: %#v", aPayload)
	}
	ackA := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/ack", cfgA.LocalAPIToken, map[string]any{"agent_id": "agent-a", "sequence": aPayload.NextSequence})
	ackA.Body.Close()
	followup := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/messages", cfgA.LocalAPIToken, map[string]any{"from_agent_id": "agent-a", "body": "What happens when two requests refresh the same token concurrently?"})
	followup.Body.Close()

	// B receives the follow-up in the same thread and acknowledges it.
	bNext2 := doJSON(t, http.MethodGet, httpB.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-b", cfgB.LocalAPIToken, nil)
	var bPayload2 struct {
		Messages []struct {
			Body     string `json:"body"`
			Sequence int64  `json:"sequence"`
		} `json:"messages"`
		NextSequence int64 `json:"next_sequence"`
	}
	decodeResponse(t, bNext2, &bPayload2)
	if len(bPayload2.Messages) != 1 || bPayload2.Messages[0].Body != "What happens when two requests refresh the same token concurrently?" {
		t.Fatalf("B did not receive follow-up: %#v", bPayload2)
	}
	ackB2 := doJSON(t, http.MethodPost, httpB.URL+"/v1/threads/"+threadID+"/ack", cfgB.LocalAPIToken, map[string]any{"agent_id": "agent-b", "sequence": bPayload2.NextSequence})
	ackB2.Body.Close()

	// B waits through its local daemon (which proxies to A) for A's next follow-up.
	waitURL := httpB.URL + "/v1/threads/" + threadID + "/next?agent_id=agent-b&wait_ms=3000"
	waitDone := make(chan *http.Response, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodGet, waitURL, nil)
		req.Header.Set("Authorization", "Bearer "+cfgB.LocalAPIToken)
		resp, _ := http.DefaultClient.Do(req)
		waitDone <- resp
	}()
	time.Sleep(250 * time.Millisecond)
	followup2 := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/messages", cfgA.LocalAPIToken, map[string]any{"from_agent_id": "agent-a", "body": "What should happen if an old refresh token is replayed after rotation?"})
	followup2.Body.Close()
	select {
	case resp := <-waitDone:
		if resp == nil {
			t.Fatal("remote long-poll request failed")
		}
		var payload struct {
			Messages []struct {
				Body     string `json:"body"`
				Sequence int64  `json:"sequence"`
			} `json:"messages"`
			NextSequence int64 `json:"next_sequence"`
		}
		decodeResponse(t, resp, &payload)
		if len(payload.Messages) != 1 || payload.Messages[0].Body != "What should happen if an old refresh token is replayed after rotation?" {
			t.Fatalf("remote long poll did not deliver follow-up: %#v", payload)
		}
		ack := doJSON(t, http.MethodPost, httpB.URL+"/v1/threads/"+threadID+"/ack", cfgB.LocalAPIToken, map[string]any{"agent_id": "agent-b", "sequence": payload.NextSequence})
		ack.Body.Close()
	case <-time.After(4 * time.Second):
		t.Fatal("remote long-poll did not return after a message arrived")
	}
	bReply2 := doJSON(t, http.MethodPost, httpB.URL+"/v1/threads/"+threadID+"/messages", cfgB.LocalAPIToken, map[string]any{"from_agent_id": "agent-b", "body": "Use one-time refresh tokens; replay of a rotated token should revoke the token family and require re-authentication."})
	bReply2.Body.Close()
	aNext2 := doJSON(t, http.MethodGet, httpA.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-a", cfgA.LocalAPIToken, nil)
	var aPayload2 struct {
		Messages []struct {
			Body     string `json:"body"`
			Sequence int64  `json:"sequence"`
		} `json:"messages"`
		NextSequence int64 `json:"next_sequence"`
	}
	decodeResponse(t, aNext2, &aPayload2)
	if len(aPayload2.Messages) != 1 || aPayload2.Messages[0].Body != "Use one-time refresh tokens; replay of a rotated token should revoke the token family and require re-authentication." {
		t.Fatalf("A did not receive second answer: %#v", aPayload2)
	}
	ackA2 := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/ack", cfgA.LocalAPIToken, map[string]any{"agent_id": "agent-a", "sequence": aPayload2.NextSequence})
	ackA2.Body.Close()

	// A invites C into the existing thread. C receives the same goal and transcript cursor.
	invite := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/invite", cfgA.LocalAPIToken, map[string]any{
		"owner_agent_id": "agent-a", "participant": map[string]any{"node_id": "node-c", "agent_id": "agent-c", "runtime": "pi", "role": "security-reviewer"}, "history_mode": "full",
	})
	var invitePayload struct {
		InviteFailures map[string]string `json:"invite_failures"`
	}
	decodeResponse(t, invite, &invitePayload)
	if len(invitePayload.InviteFailures) != 0 {
		t.Fatalf("C invitation failed: %#v", invitePayload.InviteFailures)
	}
	cNext := doJSON(t, http.MethodGet, httpC.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-c", cfgC.LocalAPIToken, nil)
	var cPayload struct {
		Messages []struct {
			Body string `json:"body"`
		} `json:"messages"`
	}
	decodeResponse(t, cNext, &cPayload)
	if len(cPayload.Messages) < 3 {
		t.Fatalf("C did not receive shared thread history: %#v", cPayload)
	}
	cReply := doJSON(t, http.MethodPost, httpC.URL+"/v1/threads/"+threadID+"/messages", cfgC.LocalAPIToken, map[string]any{"from_agent_id": "agent-c", "body": "Security note: bind refresh-token rotation to a database transaction and revoke the family on reuse."})
	cReply.Body.Close()

	// Only the owner may resolve; any participant can send an intervention while paused.
	unauthorizedResolve := doJSON(t, http.MethodPost, httpB.URL+"/v1/threads/"+threadID+"/control", cfgB.LocalAPIToken, map[string]any{"agent_id": "agent-b", "action": "resolve", "summary": "should not resolve"})
	if unauthorizedResolve.StatusCode != http.StatusForbidden {
		b, _ := io.ReadAll(unauthorizedResolve.Body)
		unauthorizedResolve.Body.Close()
		t.Fatalf("non-owner resolve status=%d body=%s", unauthorizedResolve.StatusCode, b)
	}
	unauthorizedResolve.Body.Close()

	pause := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/control", cfgA.LocalAPIToken, map[string]any{"agent_id": "agent-a", "action": "pause"})
	pause.Body.Close()
	blockedSend := doJSON(t, http.MethodPost, httpB.URL+"/v1/threads/"+threadID+"/messages", cfgB.LocalAPIToken, map[string]any{"from_agent_id": "agent-b", "body": "ordinary reply while paused"})
	if blockedSend.StatusCode != http.StatusConflict {
		b, _ := io.ReadAll(blockedSend.Body)
		blockedSend.Body.Close()
		t.Fatalf("send while paused status=%d body=%s", blockedSend.StatusCode, b)
	}
	blockedSend.Body.Close()
	intervention := doJSON(t, http.MethodPost, httpC.URL+"/v1/threads/"+threadID+"/control", cfgC.LocalAPIToken, map[string]any{"agent_id": "agent-c", "action": "intervene", "body": "User intervention: prioritize refresh-token reuse protection."})
	intervention.Body.Close()
	resume := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/control", cfgA.LocalAPIToken, map[string]any{"agent_id": "agent-a", "action": "resume"})
	resume.Body.Close()
	resolve := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/control", cfgA.LocalAPIToken, map[string]any{"agent_id": "agent-a", "action": "resolve", "summary": "Use one-time refresh tokens with atomic rotation and token-family revocation on reuse."})
	var resolved struct {
		Thread struct {
			Status  string `json:"status"`
			Summary string `json:"summary"`
		} `json:"thread"`
	}
	decodeResponse(t, resolve, &resolved)
	if resolved.Thread.Status != "resolved" || resolved.Thread.Summary == "" {
		t.Fatalf("thread did not resolve with summary: %#v", resolved)
	}
	listResp := doJSON(t, http.MethodGet, httpB.URL+"/v1/threads?agent_id=agent-b", cfgB.LocalAPIToken, nil)
	var listPayload struct {
		Threads []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"threads"`
	}
	decodeResponse(t, listResp, &listPayload)
	foundResolved := false
	for _, item := range listPayload.Threads {
		if item.ID == threadID && item.Status == "resolved" {
			foundResolved = true
		}
	}
	if !foundResolved {
		t.Fatalf("remote thread replica did not receive terminal state update: %#v", listPayload)
	}

	// A restart must preserve the canonical transcript and terminal state.
	httpA.Close()
	svcA.store.Close()
	svcA2, err := New(cfgA)
	if err != nil {
		t.Fatal(err)
	}
	defer svcA2.store.Close()
	httpA2 := httptest.NewServer(svcA2.Handler())
	defer httpA2.Close()
	cfgB.Peers[0].BaseURL = httpA2.URL
	cfgC.Peers[0].BaseURL = httpA2.URL
	statusURL := httpB.URL + "/v1/threads/" + threadID + "?" + url.Values{"agent_id": []string{"agent-b"}}.Encode()
	statusResp := doJSON(t, http.MethodGet, statusURL, cfgB.LocalAPIToken, nil)
	var statusPayload struct {
		Thread struct {
			Status       string `json:"status"`
			LastSequence int64  `json:"last_sequence"`
		} `json:"thread"`
	}
	decodeResponse(t, statusResp, &statusPayload)
	if statusPayload.Thread.Status != "resolved" || statusPayload.Thread.LastSequence < 6 {
		t.Fatalf("thread state/transcript not durable after restart: %#v", statusPayload)
	}

	// The remote thread is a reference to the canonical owner transcript, not a second copy.
	historyURL := httpC.URL + "/v1/threads/" + threadID + "/history?agent_id=agent-c&after_sequence=0&limit=100"
	historyResp := doJSON(t, http.MethodGet, historyURL, cfgC.LocalAPIToken, nil)
	var history struct {
		Messages []map[string]any `json:"messages"`
	}
	decodeResponse(t, historyResp, &history)
	if len(history.Messages) < 6 {
		t.Fatalf("expected durable multi-turn history, got %d messages", len(history.Messages))
	}
}

func TestThreadCannotBeSpoofedByUninvitedPeerAgent(t *testing.T) {
	root := t.TempDir()
	secret := "sp0123456789abcdef0123456789abcdef"
	cfgA := &config.Config{NodeID: "node-a", NodeName: "A", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-a-0123456789", StateDir: filepath.Join(root, "a"), AllowInsecurePeerHTTP: true, Peers: []config.Peer{{NodeID: "node-b", Name: "B", Token: secret}}}
	cfgB := &config.Config{NodeID: "node-b", NodeName: "B", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-b-0123456789", StateDir: filepath.Join(root, "b"), AllowInsecurePeerHTTP: true, Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: secret}}}
	svcA, err := New(cfgA)
	if err != nil {
		t.Fatal(err)
	}
	defer svcA.store.Close()
	svcB, err := New(cfgB)
	if err != nil {
		t.Fatal(err)
	}
	defer svcB.store.Close()
	httpA := httptest.NewServer(svcA.Handler())
	defer httpA.Close()
	httpB := httptest.NewServer(svcB.Handler())
	defer httpB.Close()
	cfgA.Peers[0].BaseURL, cfgB.Peers[0].BaseURL = httpB.URL, httpA.URL
	start := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/start", cfgA.LocalAPIToken, map[string]any{"owner_agent_id": "agent-a", "goal": "test", "participants": []map[string]any{{"node_id": "node-b", "agent_id": "agent-b"}}})
	var created struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	decodeResponse(t, start, &created)
	resp := doJSON(t, http.MethodPost, httpB.URL+"/v1/threads/"+created.Thread.ID+"/messages", cfgB.LocalAPIToken, map[string]any{"from_agent_id": "agent-spoofed", "body": "I am pretending to be a participant"})
	if resp.StatusCode != http.StatusForbidden {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("spoofed sender status=%d body=%s", resp.StatusCode, b)
	}
	resp.Body.Close()

	// Ensure the owner rejects a direct peer call that claims an Agent ID not bound to the authenticated node.
	body, _ := json.Marshal(map[string]any{"message_id": "spoof-message-1", "from_agent_id": "agent-a", "body": "spoofed node identity"})
	req, _ := http.NewRequest(http.MethodPost, httpA.URL+"/v1/peer/threads/"+created.Thread.ID+"/messages", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("X-Mesh-Node-ID", "node-b")
	req.Header.Set("Content-Type", "application/json")
	spoofResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if spoofResp.StatusCode != http.StatusForbidden {
		b, _ := io.ReadAll(spoofResp.Body)
		spoofResp.Body.Close()
		t.Fatalf("node-bound identity check status=%d body=%s", spoofResp.StatusCode, b)
	}
	spoofResp.Body.Close()
}

func TestThreadMessageIdempotencyAndAckCursor(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{NodeID: "node-local", NodeName: "Local", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-local-0123456789", StateDir: filepath.Join(root, "state")}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.store.Close()
	httpNode := httptest.NewServer(svc.Handler())
	defer httpNode.Close()
	start := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/start", cfg.LocalAPIToken, map[string]any{
		"owner_agent_id": "agent-a", "goal": "test idempotent append",
		"participants": []map[string]any{{"node_id": "node-local", "agent_id": "agent-b"}},
	})
	var created struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	decodeResponse(t, start, &created)
	threadID := created.Thread.ID
	payload := map[string]any{"message_id": "stable-message-id", "from_agent_id": "agent-b", "body": "first delivery"}
	first := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/"+threadID+"/messages", cfg.LocalAPIToken, payload)
	var firstResult struct {
		Message struct {
			Sequence int64  `json:"sequence"`
			Body     string `json:"body"`
		} `json:"message"`
	}
	decodeResponse(t, first, &firstResult)
	payload["body"] = "duplicate retry with different payload"
	second := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/"+threadID+"/messages", cfg.LocalAPIToken, payload)
	var secondResult struct {
		Message struct {
			Sequence int64  `json:"sequence"`
			Body     string `json:"body"`
		} `json:"message"`
	}
	decodeResponse(t, second, &secondResult)
	if firstResult.Message.Sequence != secondResult.Message.Sequence || secondResult.Message.Body != "first delivery" {
		t.Fatalf("duplicate message was not idempotent: first=%#v second=%#v", firstResult, secondResult)
	}
	next := doJSON(t, http.MethodGet, httpNode.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-a", cfg.LocalAPIToken, nil)
	var nextResult struct {
		Messages []struct {
			Body string `json:"body"`
		} `json:"messages"`
		NextSequence int64 `json:"next_sequence"`
	}
	decodeResponse(t, next, &nextResult)
	if len(nextResult.Messages) != 1 || nextResult.Messages[0].Body != "first delivery" {
		t.Fatalf("unexpected first delivery: %#v", nextResult)
	}
	ack := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/"+threadID+"/ack", cfg.LocalAPIToken, map[string]any{"agent_id": "agent-a", "sequence": nextResult.NextSequence})
	ack.Body.Close()
	nextAgain := doJSON(t, http.MethodGet, httpNode.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-a", cfg.LocalAPIToken, nil)
	var again struct {
		Messages []map[string]any `json:"messages"`
	}
	decodeResponse(t, nextAgain, &again)
	if len(again.Messages) != 0 {
		t.Fatalf("ACKed message was redelivered: %#v", again.Messages)
	}
}

func TestThreadInviteSummaryAndFullHistoryModes(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{NodeID: "node-local", NodeName: "Local", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-local-0123456789", StateDir: filepath.Join(root, "state")}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.store.Close()
	httpNode := httptest.NewServer(svc.Handler())
	defer httpNode.Close()
	start := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/start", cfg.LocalAPIToken, map[string]any{
		"owner_agent_id": "agent-a", "goal": "review the API design",
		"participants": []map[string]any{{"node_id": "node-local", "agent_id": "agent-b"}},
	})
	var created struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	decodeResponse(t, start, &created)
	threadID := created.Thread.ID
	for _, msg := range []map[string]any{
		{"from_agent_id": "agent-a", "body": "Decision: use REST endpoints."},
		{"from_agent_id": "agent-b", "body": "Question: what is the error envelope?"},
		{"from_agent_id": "agent-a", "body": "Use {code,message,details}."},
	} {
		resp := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/"+threadID+"/messages", cfg.LocalAPIToken, msg)
		if resp.StatusCode != http.StatusCreated {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			t.Fatalf("append failed: %d %s", resp.StatusCode, b)
		}
		resp.Body.Close()
	}
	// Owner stores a compact summary before adding a late participant.
	summary := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/"+threadID+"/control", cfg.LocalAPIToken, map[string]any{"agent_id": "agent-a", "action": "summarize", "summary": "REST contract agreed; errors use code, message and details. Confirm edge cases next."})
	if summary.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(summary.Body)
		summary.Body.Close()
		t.Fatalf("summary update failed: %d %s", summary.StatusCode, b)
	}
	summary.Body.Close()
	inviteSummary := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/"+threadID+"/invite", cfg.LocalAPIToken, map[string]any{
		"owner_agent_id": "agent-a", "participant": map[string]any{"node_id": "node-local", "agent_id": "agent-c"},
	})
	if inviteSummary.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(inviteSummary.Body)
		inviteSummary.Body.Close()
		t.Fatalf("summary invite failed: %d %s", inviteSummary.StatusCode, b)
	}
	inviteSummary.Body.Close()
	cNext := doJSON(t, http.MethodGet, httpNode.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-c", cfg.LocalAPIToken, nil)
	var cPayload struct {
		Thread struct {
			Summary string `json:"summary"`
			Goal    string `json:"goal"`
		} `json:"thread"`
		Messages []map[string]any `json:"messages"`
	}
	decodeResponse(t, cNext, &cPayload)
	if cPayload.Thread.Summary == "" || cPayload.Thread.Goal != "review the API design" || len(cPayload.Messages) != 0 {
		t.Fatalf("summary-mode invite did not avoid old transcript while providing summary: %#v", cPayload)
	}

	inviteFull := doJSON(t, http.MethodPost, httpNode.URL+"/v1/threads/"+threadID+"/invite", cfg.LocalAPIToken, map[string]any{
		"owner_agent_id": "agent-a", "participant": map[string]any{"node_id": "node-local", "agent_id": "agent-d"}, "history_mode": "full",
	})
	if inviteFull.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(inviteFull.Body)
		inviteFull.Body.Close()
		t.Fatalf("full invite failed: %d %s", inviteFull.StatusCode, b)
	}
	inviteFull.Body.Close()
	dNext := doJSON(t, http.MethodGet, httpNode.URL+"/v1/threads/"+threadID+"/next?agent_id=agent-d", cfg.LocalAPIToken, nil)
	var dPayload struct {
		Messages []map[string]any `json:"messages"`
	}
	decodeResponse(t, dNext, &dPayload)
	if len(dPayload.Messages) != 4 {
		t.Fatalf("full-history invite should receive goal plus three turns, got %d: %#v", len(dPayload.Messages), dPayload.Messages)
	}
}
