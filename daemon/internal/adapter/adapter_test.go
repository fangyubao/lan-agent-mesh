package adapter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
)

func TestMappedHTTP(t *testing.T) {
	input := "line\n\" $task_id 世界"
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Prompt string
			ID     string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Prompt != input || req.ID != "job" {
			t.Error("mapping changed input")
		}
		w.Write([]byte(`{"items":[{"text":"answer"}]}`))
	}))
	defer h.Close()
	spec := Spec{ID: "test", Name: "test", Capabilities: []string{"chat"}, Endpoint: h.URL, RequestBody: map[string]any{"prompt": "$input", "id": "$task_id"}, ResultPath: "items.0.text"}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	out, err := spec.Run(context.Background(), store.Task{ID: "job", Input: input})
	if err != nil || out != "answer" {
		t.Fatal(out, err)
	}
	spec.ResultPath = "items.1.text"
	if _, err = spec.Run(context.Background(), store.Task{ID: "job", Input: input}); err == nil {
		t.Fatal("bad result_path accepted")
	}
}
