package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
)

func TestAckOnlyFetchedPageAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	thread := model.ConversationThread{ID: "task", OwnerNodeID: "a", Participants: []model.ThreadParticipant{{NodeID: "b", AgentID: "reader"}}}
	if err := s.CreateThread(thread); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"m1", "m2"} {
		if _, _, err := s.AppendThreadMessage(model.ThreadMessage{ThreadID: "task", ID: id, FromNodeID: "a", FromAgentID: "writer"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AckThread("task", "reader", "b", 1); err == nil {
		t.Fatal("ack before delivery")
	}
	_, msgs, seq, err := s.ThreadNext("task", "reader", "b", 1)
	if err != nil || len(msgs) != 1 || seq != 1 {
		t.Fatalf("page one: %v, %v", msgs, err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.AckThread("task", "reader", "b", 2); err == nil {
		t.Fatal("undelivered message acknowledged")
	}
	for range 2 {
		if err := s.AckThread("task", "reader", "b", 1); err != nil {
			t.Fatal(err)
		}
	}
	_, msgs, seq, err = s.ThreadNext("task", "reader", "b", 1)
	if err != nil || len(msgs) != 1 || seq != 2 || msgs[0].ID != "m2" {
		t.Fatalf("page two: %v, %v", msgs, err)
	}
}

func TestReplicaOrderingAndPresence(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	latest := model.ConversationThread{ID: "task", OwnerNodeID: "a", Status: "resolved", LastSequence: 2, UpdatedAt: time.Now()}
	if err := s.UpsertThreadReplica(latest); err != nil {
		t.Fatal(err)
	}
	stale := latest
	stale.Status = "active"
	stale.UpdatedAt = latest.UpdatedAt.Add(-time.Minute)
	if err := s.UpsertThreadReplica(stale); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetThread(latest.ID); got.Status != "resolved" {
		t.Fatal("stale replica replaced terminal state")
	}
	stale.OwnerNodeID = "other"
	if err := s.UpsertThreadReplica(stale); err == nil {
		t.Fatal("owner changed")
	}
	if err := s.UpsertAgent(model.Agent{ID: "away", Online: true, LastSeen: time.Now().Add(-3 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if s.Agents()[0].Online {
		t.Fatal("expired heartbeat still online")
	}
}
