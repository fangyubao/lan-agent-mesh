package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
)

func TestSnapshotMaintenance(t *testing.T) {
	s, err := New(&config.Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.store.Close()
	for _, id := range []string{"expired", "active"} {
		path := filepath.Join(s.snapshotDir, id+".snapshot")
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
		expiry := now().Add(time.Minute)
		if id == "expired" {
			expiry = now().Add(-time.Minute)
		}
		if err := s.store.PutTransfer(model.Transfer{ID: id, Direction: "inbound", State: "approved", TransferToken: "test", SnapshotPath: path, ExpiresAt: expiry}); err != nil {
			t.Fatal(err)
		}
	}
	s.cleanupExpiredSnapshots()
	expired, _ := s.store.GetTransfer("expired")
	if expired.State != "expired" || expired.TransferToken != "" || expired.SnapshotPath != "" {
		t.Fatal("expired snapshot still active")
	}
	if _, err := os.Stat(filepath.Join(s.snapshotDir, "expired.snapshot")); !os.IsNotExist(err) {
		t.Fatal("expired file still exists")
	}
	active, _ := s.store.GetTransfer("active")
	if active.State != "approved" || active.TransferToken == "" {
		t.Fatal("early expiration")
	}
	if _, err := os.Stat(active.SnapshotPath); err != nil {
		t.Fatal(err)
	}
}
