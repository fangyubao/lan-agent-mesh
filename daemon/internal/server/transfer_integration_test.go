package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
)

func startTransferThread(t *testing.T, baseURL, token string) string {
	t.Helper()
	resp := doJSON(t, http.MethodPost, baseURL+"/v1/threads/start", token, map[string]any{
		"owner_agent_id": "agent-a", "goal": "transfer test",
		"participants": []map[string]string{{"node_id": "node-b", "agent_id": "agent-b"}},
	})
	var result struct{ Thread struct{ ID string } }
	decodeResponse(t, resp, &result)
	if result.Thread.ID == "" {
		t.Fatal("expected a thread")
	}
	return result.Thread.ID
}

func TestApprovedPeerTransferFile(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "node-a-share")
	destDir := filepath.Join(root, "node-b-share")
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "hello.txt"), []byte("approved snapshot payload"), 0644); err != nil {
		t.Fatal(err)
	}

	sharedSecret := "0123456789abcdef0123456789abcdef"
	cfgA := &config.Config{NodeID: "node-a", NodeName: "A", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-a-0123456789", StateDir: filepath.Join(root, "state-a"), Peers: []config.Peer{{NodeID: "node-b", Name: "B", Token: sharedSecret}}, Shares: []config.Share{{Name: "source", Path: sourceDir, Read: true, AllowSend: true}}}
	cfgB := &config.Config{NodeID: "node-b", NodeName: "B", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-b-0123456789", StateDir: filepath.Join(root, "state-b"), Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: sharedSecret}}, Shares: []config.Share{{Name: "dest", Path: destDir, Read: true, Write: true}}}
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
	cfgA.Peers[0].BaseURL = httpB.URL
	cfgB.Peers[0].BaseURL = httpA.URL

	requestBody := map[string]any{
		"requester_agent_id": "agent-b", "target_agent_id": "agent-a",
		"source_share": "source", "source_path": "hello.txt",
		"destination_share": "dest", "destination_path": "received/hello.txt",
		"purpose": "integration test",
	}
	missing := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/request?peer_id=node-a", cfgB.LocalAPIToken, requestBody)
	missing.Body.Close()
	if missing.StatusCode != http.StatusForbidden {
		t.Fatalf("unbound transfer returned %d", missing.StatusCode)
	}
	requestBody["thread_id"] = startTransferThread(t, httpA.URL, cfgA.LocalAPIToken)
	response := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/request?peer_id=node-a", cfgB.LocalAPIToken, requestBody)
	var created map[string]any
	decodeResponse(t, response, &created)
	transferID, _ := created["transfer_id"].(string)
	if transferID == "" {
		t.Fatal("missing transfer id")
	}

	// The source Agent must approve before the destination can download bytes.
	before := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/"+transferID+"/download", cfgB.LocalAPIToken, map[string]any{})
	if before.StatusCode != http.StatusConflict {
		b, _ := io.ReadAll(before.Body)
		before.Body.Close()
		t.Fatalf("download before approval status=%d body=%s", before.StatusCode, b)
	}
	before.Body.Close()

	inbox := doJSON(t, http.MethodGet, httpA.URL+"/v1/transfers/inbox?agent_id=agent-a", cfgA.LocalAPIToken, nil)
	var inboxPayload struct {
		Requests []map[string]any `json:"requests"`
	}
	decodeResponse(t, inbox, &inboxPayload)
	if len(inboxPayload.Requests) != 1 {
		t.Fatalf("expected one request, got %d", len(inboxPayload.Requests))
	}

	approved := doJSON(t, http.MethodPost, httpA.URL+"/v1/transfers/"+transferID+"/decision", cfgA.LocalAPIToken, map[string]any{"decision": "approve", "agent_id": "agent-a"})
	if approved.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(approved.Body)
		approved.Body.Close()
		t.Fatalf("approval status=%d body=%s", approved.StatusCode, b)
	}
	approved.Body.Close()

	download := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/"+transferID+"/download", cfgB.LocalAPIToken, map[string]any{})
	var downloaded map[string]any
	decodeResponse(t, download, &downloaded)
	if downloaded["state"] != "completed" {
		t.Fatalf("unexpected transfer state: %#v", downloaded)
	}
	got, err := os.ReadFile(filepath.Join(destDir, "received", "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "approved snapshot payload" {
		t.Fatalf("unexpected received file: %q", string(got))
	}
}

func doJSON(t *testing.T, method, url, token string, body any) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func decodeResponse(t *testing.T, resp *http.Response, target any) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("unexpected status %d: %s", resp.StatusCode, b)
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		t.Fatal(err)
	}
}

func TestApprovedPeerTransferDirectory(t *testing.T) {
	root := t.TempDir()
	sourceRoot := filepath.Join(root, "source")
	destinationRoot := filepath.Join(root, "destination")
	if err := os.MkdirAll(filepath.Join(sourceRoot, "src", "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destinationRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("mesh directory snapshot"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, "src", "nested", "module.go"), []byte("package sample\n"), 0644); err != nil {
		t.Fatal(err)
	}

	secret := "abcdef0123456789abcdef0123456789"
	cfgA := &config.Config{NodeID: "node-a", NodeName: "A", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-a-0123456789", StateDir: filepath.Join(root, "state-a"), Peers: []config.Peer{{NodeID: "node-b", Name: "B", Token: secret}}, Shares: []config.Share{{Name: "source", Path: sourceRoot, Read: true, AllowSend: true}}}
	cfgB := &config.Config{NodeID: "node-b", NodeName: "B", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-b-0123456789", StateDir: filepath.Join(root, "state-b"), Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: secret}}, Shares: []config.Share{{Name: "dest", Path: destinationRoot, Write: true}}}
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
	cfgA.Peers[0].BaseURL = httpB.URL
	cfgB.Peers[0].BaseURL = httpA.URL

	request := map[string]any{"requester_agent_id": "agent-b", "target_agent_id": "agent-a", "source_share": "source", "source_path": ".", "destination_share": "dest", "destination_path": "project-copy", "purpose": "copy project directory"}
	request["thread_id"] = startTransferThread(t, httpA.URL, cfgA.LocalAPIToken)
	createdResp := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/request?peer_id=node-a", cfgB.LocalAPIToken, request)
	var created map[string]any
	decodeResponse(t, createdResp, &created)
	id, _ := created["transfer_id"].(string)
	if id == "" {
		t.Fatal("missing transfer id")
	}

	approveResp := doJSON(t, http.MethodPost, httpA.URL+"/v1/transfers/"+id+"/decision", cfgA.LocalAPIToken, map[string]any{"decision": "approve", "agent_id": "agent-a"})
	if approveResp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(approveResp.Body)
		approveResp.Body.Close()
		t.Fatalf("approval failed: %d %s", approveResp.StatusCode, b)
	}
	approveResp.Body.Close()

	downloadResp := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/"+id+"/download", cfgB.LocalAPIToken, map[string]any{})
	var downloaded map[string]any
	decodeResponse(t, downloadResp, &downloaded)
	got, err := os.ReadFile(filepath.Join(destinationRoot, "project-copy", "src", "nested", "module.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "package sample\n" {
		t.Fatalf("unexpected directory payload %q", string(got))
	}
}

func TestPeerMessageDelivery(t *testing.T) {
	root := t.TempDir()
	secret := "9876543210abcdef9876543210abcdef"
	cfgA := &config.Config{NodeID: "node-a", NodeName: "A", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-a-0123456789", StateDir: filepath.Join(root, "state-a"), Peers: []config.Peer{{NodeID: "node-b", Name: "B", Token: secret}}}
	cfgB := &config.Config{NodeID: "node-b", NodeName: "B", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-b-0123456789", StateDir: filepath.Join(root, "state-b"), Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: secret}}}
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
	cfgA.Peers[0].BaseURL = httpB.URL
	cfgB.Peers[0].BaseURL = httpA.URL

	messageResp := doJSON(t, http.MethodPost, httpB.URL+"/v1/messages/send", cfgB.LocalAPIToken, map[string]any{
		"peer_id": "node-a", "from_agent_id": "agent-b", "to_agent_id": "agent-a", "type": "chat", "body": "Please review the API contract.",
	})
	var ack map[string]any
	decodeResponse(t, messageResp, &ack)

	inboxResp := doJSON(t, http.MethodGet, httpA.URL+"/v1/messages/inbox?agent_id=agent-a", cfgA.LocalAPIToken, nil)
	var inbox struct {
		Messages []map[string]any `json:"messages"`
	}
	decodeResponse(t, inboxResp, &inbox)
	if len(inbox.Messages) != 1 {
		t.Fatalf("expected one message, got %d", len(inbox.Messages))
	}
	if inbox.Messages[0]["body"] != "Please review the API contract." {
		t.Fatalf("unexpected message: %#v", inbox.Messages[0])
	}
	messageID, _ := inbox.Messages[0]["id"].(string)
	ackResp := doJSON(t, http.MethodPost, httpA.URL+"/v1/messages/"+messageID+"/ack", cfgA.LocalAPIToken, map[string]any{"agent_id": "agent-a"})
	var ackResult map[string]any
	decodeResponse(t, ackResp, &ackResult)
	afterAck := doJSON(t, http.MethodGet, httpA.URL+"/v1/messages/inbox?agent_id=agent-a", cfgA.LocalAPIToken, nil)
	var emptyInbox struct {
		Messages []map[string]any `json:"messages"`
	}
	decodeResponse(t, afterAck, &emptyInbox)
	if len(emptyInbox.Messages) != 0 {
		t.Fatalf("expected inbox to be empty after ack, got %d", len(emptyInbox.Messages))
	}

	// Paired-node discovery returns Agents registered on the remote node.
	heartbeat := doJSON(t, http.MethodPost, httpA.URL+"/v1/agents/heartbeat", cfgA.LocalAPIToken, map[string]any{"id": "agent-a", "name": "Backend Agent", "runtime": "test"})
	var agent map[string]any
	decodeResponse(t, heartbeat, &agent)
	discovered := doJSON(t, http.MethodGet, httpB.URL+"/v1/agents/discover?peer_id=node-a", cfgB.LocalAPIToken, nil)
	var discovery struct {
		Peers []struct {
			Agents []map[string]any `json:"agents"`
		} `json:"peers"`
	}
	decodeResponse(t, discovered, &discovery)
	if len(discovery.Peers) != 1 || len(discovery.Peers[0].Agents) != 1 || discovery.Peers[0].Agents[0]["id"] != "agent-a" {
		t.Fatalf("remote Agent not discovered: %#v", discovery)
	}
}

func TestProjectContextPublishToPeer(t *testing.T) {
	root := t.TempDir()
	secret := "11223344556677889900aabbccddeeff"
	cfgA := &config.Config{NodeID: "node-a", NodeName: "A", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-a-0123456789", StateDir: filepath.Join(root, "state-a"), Peers: []config.Peer{{NodeID: "node-b", Name: "B", Token: secret}}}
	cfgB := &config.Config{NodeID: "node-b", NodeName: "B", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-b-0123456789", StateDir: filepath.Join(root, "state-b"), Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: secret}}}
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
	cfgA.Peers[0].BaseURL = httpB.URL
	cfgB.Peers[0].BaseURL = httpA.URL

	publish := doJSON(t, http.MethodPost, httpA.URL+"/v1/context/publish", cfgA.LocalAPIToken, map[string]any{
		"peer_ids": []string{"node-b"}, "project_id": "project-x", "agent_id": "agent-a",
		"kind": "decision", "title": "API contract", "content": "All API errors use {code, message}; timestamps are ISO-8601 UTC.", "tags": []string{"api", "contract"},
	})
	var published map[string]any
	decodeResponse(t, publish, &published)
	if published["stored_local"] != true {
		t.Fatalf("context not stored locally: %#v", published)
	}

	search := doJSON(t, http.MethodGet, httpB.URL+"/v1/context/search?project_id=project-x&q=ISO-8601", cfgB.LocalAPIToken, nil)
	var result struct {
		LocalRecords []map[string]any `json:"local_records"`
	}
	decodeResponse(t, search, &result)
	if len(result.LocalRecords) != 1 {
		t.Fatalf("expected one context record, got %d", len(result.LocalRecords))
	}
	if result.LocalRecords[0]["kind"] != "decision" {
		t.Fatalf("unexpected context record: %#v", result.LocalRecords[0])
	}
}

func TestThreadBoundTransferRequiresBothAgentsAndActiveThread(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "source")
	destDir := filepath.Join(root, "dest")
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "contract.json"), []byte(`{"ok":true}`), 0644); err != nil {
		t.Fatal(err)
	}
	secretAB := "thread-transfer-ab-0123456789abcdef0123456789"
	secretAC := "thread-transfer-ac-0123456789abcdef0123456789"
	secretBC := "thread-transfer-bc-0123456789abcdef0123456789"
	cfgA := &config.Config{NodeID: "node-a", NodeName: "A", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-a-0123456789", StateDir: filepath.Join(root, "state-a"), AllowInsecurePeerHTTP: true, Peers: []config.Peer{{NodeID: "node-b", Name: "B", Token: secretAB}, {NodeID: "node-c", Name: "C", Token: secretAC}}}
	cfgB := &config.Config{NodeID: "node-b", NodeName: "B", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-b-0123456789", StateDir: filepath.Join(root, "state-b"), AllowInsecurePeerHTTP: true, Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: secretAB}, {NodeID: "node-c", Name: "C", Token: secretBC}}, Shares: []config.Share{{Name: "dest", Path: destDir, Write: true}}}
	cfgC := &config.Config{NodeID: "node-c", NodeName: "C", ListenAddr: "127.0.0.1:0", LocalAPIToken: "local-token-node-c-0123456789", StateDir: filepath.Join(root, "state-c"), AllowInsecurePeerHTTP: true, Peers: []config.Peer{{NodeID: "node-a", Name: "A", Token: secretAC}, {NodeID: "node-b", Name: "B", Token: secretBC}}, Shares: []config.Share{{Name: "source", Path: sourceDir, Read: true, AllowSend: true}}}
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
	cfgB.Peers[0].BaseURL, cfgB.Peers[1].BaseURL = httpA.URL, httpC.URL
	cfgC.Peers[0].BaseURL, cfgC.Peers[1].BaseURL = httpA.URL, httpB.URL

	threadResp := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/start", cfgA.LocalAPIToken, map[string]any{
		"project_id": "transfer-project", "owner_agent_id": "agent-a", "goal": "Review and transfer the API contract",
		"participants": []map[string]any{{"node_id": "node-b", "agent_id": "agent-b", "role": "frontend"}, {"node_id": "node-c", "agent_id": "agent-c", "role": "backend"}},
	})
	var threadPayload struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	decodeResponse(t, threadResp, &threadPayload)
	threadID := threadPayload.Thread.ID

	baseRequest := map[string]any{"thread_id": threadID, "requester_agent_id": "agent-b", "target_agent_id": "agent-c", "source_share": "source", "source_path": "contract.json", "destination_share": "dest", "destination_path": "contract.json", "purpose": "Review the agreed API contract"}
	spoofed := map[string]any{}
	for k, v := range baseRequest {
		spoofed[k] = v
	}
	spoofed["requester_agent_id"] = "agent-evil"
	spoofResp := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/request?peer_id=node-c", cfgB.LocalAPIToken, spoofed)
	if spoofResp.StatusCode != http.StatusForbidden {
		b, _ := io.ReadAll(spoofResp.Body)
		spoofResp.Body.Close()
		t.Fatalf("uninvited requester status=%d body=%s", spoofResp.StatusCode, b)
	}
	spoofResp.Body.Close()

	wrongTarget := map[string]any{}
	for k, v := range baseRequest {
		wrongTarget[k] = v
	}
	wrongTarget["target_agent_id"] = "agent-not-in-thread"
	wrongTargetResp := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/request?peer_id=node-c", cfgB.LocalAPIToken, wrongTarget)
	if wrongTargetResp.StatusCode != http.StatusForbidden {
		b, _ := io.ReadAll(wrongTargetResp.Body)
		wrongTargetResp.Body.Close()
		t.Fatalf("uninvited source Agent status=%d body=%s", wrongTargetResp.StatusCode, b)
	}
	wrongTargetResp.Body.Close()

	createdResp := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/request?peer_id=node-c", cfgB.LocalAPIToken, baseRequest)
	var created struct {
		TransferID string `json:"transfer_id"`
		ThreadID   string `json:"thread_id"`
	}
	decodeResponse(t, createdResp, &created)
	if created.TransferID == "" || created.ThreadID != threadID {
		t.Fatalf("missing transfer/thread id: %#v", created)
	}

	inboxResp := doJSON(t, http.MethodGet, httpC.URL+"/v1/transfers/inbox?agent_id=agent-c", cfgC.LocalAPIToken, nil)
	var inbox struct {
		Requests []struct {
			ThreadID string `json:"thread_id"`
			ID       string `json:"id"`
		} `json:"requests"`
	}
	decodeResponse(t, inboxResp, &inbox)
	if len(inbox.Requests) != 1 || inbox.Requests[0].ThreadID != threadID || inbox.Requests[0].ID != created.TransferID {
		t.Fatalf("transfer inbox did not retain thread binding: %#v", inbox)
	}

	// C's local thread replica is not the authority: it must consult canonical owner A.
	pause := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/control", cfgA.LocalAPIToken, map[string]any{"agent_id": "agent-a", "action": "pause"})
	pause.Body.Close()
	pausedApproval := doJSON(t, http.MethodPost, httpC.URL+"/v1/transfers/"+created.TransferID+"/decision", cfgC.LocalAPIToken, map[string]any{"decision": "approve", "agent_id": "agent-c"})
	if pausedApproval.StatusCode != http.StatusConflict {
		b, _ := io.ReadAll(pausedApproval.Body)
		pausedApproval.Body.Close()
		t.Fatalf("approval while canonical thread paused status=%d body=%s", pausedApproval.StatusCode, b)
	}
	pausedApproval.Body.Close()
	resume := doJSON(t, http.MethodPost, httpA.URL+"/v1/threads/"+threadID+"/control", cfgA.LocalAPIToken, map[string]any{"agent_id": "agent-a", "action": "resume"})
	resume.Body.Close()

	wrongApproval := doJSON(t, http.MethodPost, httpC.URL+"/v1/transfers/"+created.TransferID+"/decision", cfgC.LocalAPIToken, map[string]any{"decision": "approve", "agent_id": "agent-evil"})
	if wrongApproval.StatusCode != http.StatusForbidden {
		b, _ := io.ReadAll(wrongApproval.Body)
		wrongApproval.Body.Close()
		t.Fatalf("wrong source approver status=%d body=%s", wrongApproval.StatusCode, b)
	}
	wrongApproval.Body.Close()
	approved := doJSON(t, http.MethodPost, httpC.URL+"/v1/transfers/"+created.TransferID+"/decision", cfgC.LocalAPIToken, map[string]any{"decision": "approve", "agent_id": "agent-c"})
	if approved.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(approved.Body)
		approved.Body.Close()
		t.Fatalf("valid approval failed: %d %s", approved.StatusCode, b)
	}
	approved.Body.Close()
	download := doJSON(t, http.MethodPost, httpB.URL+"/v1/transfers/"+created.TransferID+"/download", cfgB.LocalAPIToken, map[string]any{})
	var result map[string]any
	decodeResponse(t, download, &result)
	if result["state"] != "completed" || result["thread_id"] != threadID {
		t.Fatalf("download result lost thread association: %#v", result)
	}
	got, err := os.ReadFile(filepath.Join(destDir, "contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"ok":true}` {
		t.Fatalf("unexpected received data: %s", got)
	}
}
