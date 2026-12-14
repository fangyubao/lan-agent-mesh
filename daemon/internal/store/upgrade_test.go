package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLegacyJSONIsOnlyImportedOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	data := []byte(`{"agents":{"writer":{"id":"writer"}},"messages":[{"id":"hello","body":"old"}],"threads":{"task":{"id":"task","status":"active","last_sequence":1,"participants":[{"node_id":"b","agent_id":"reader"}]}},"thread_messages":{"task":[{"id":"m","thread_id":"task","sequence":1,"body":"from beta"}]},"thread_cursors":{"task\u0000b\u0000reader":{"agent_id":"reader","sequence":1}}}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Agents()) != 1 || len(s.Inbox("reader", 10)) != 1 {
		t.Fatal("missing legacy records")
	}
	_, msgs, seq, err := s.ThreadNext("task", "reader", "b", 10)
	if err != nil || len(msgs) != 0 || seq != 1 {
		t.Fatalf("lost cursor %d %v %v", seq, msgs, err)
	}
	if _, err = s.AckMessage("hello", "reader"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != string(data) {
		t.Fatal("legacy file changed")
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if len(s.Inbox("reader", 10)) != 0 {
		t.Fatal("old JSON imported again")
	}
	history, err := s.ThreadHistory("task", 0, 10)
	if err != nil || len(history) != 1 || history[0].Body != "from beta" {
		t.Fatal("missing history")
	}
}

func TestLeaseRecovery(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	job, err := s.CreateTask(Task{ID: "job", OwnerNode: "a", Owner: "sender", TargetNode: "b", Target: "worker", Input: "item"})
	if err != nil {
		t.Fatal(err)
	}
	claim := Action{Agent: "worker"}
	first, err := s.Act(job.ID, "b", "claim", claim)
	if err != nil {
		t.Fatal(err)
	}
	first.LeaseUntil = time.Now().Unix() - 1
	body, _ := json.Marshal(first)
	if _, err := s.db.Exec("UPDATE tasks SET body=? WHERE id=?", body, job.ID); err != nil {
		t.Fatal(err)
	}
	next, err := s.Act(job.ID, "b", "claim", claim)
	if err != nil || next.Attempt != 2 {
		t.Fatal("lease was not reclaimed", err)
	}
	if _, err = s.Act(job.ID, "b", "update", Action{Agent: "worker", Attempt: 1, State: "completed"}); !errors.Is(err, ErrConflict) {
		t.Fatal("expired attempt accepted")
	}
	if _, err = s.Act(job.ID, "a", "cancel", Action{Agent: "sender"}); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(1, "sender")
	if err != nil || len(events) != 3 || events[2].Kind != "task.cancelled" {
		t.Fatal("event replay", events, err)
	}
}
