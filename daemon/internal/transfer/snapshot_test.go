package transfer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirectorySnapshotRoundTrip(t *testing.T) {
	source := t.TempDir()
	if err := os.MkdirAll(filepath.Join(source, "src", "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "README.md"), []byte("hello mesh"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "src", "nested", "data.txt"), []byte("payload"), 0644); err != nil {
		t.Fatal(err)
	}

	snapshotPath := filepath.Join(t.TempDir(), "directory.snapshot")
	snap, err := CreateSnapshot(source, snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Kind != "directory" {
		t.Fatalf("kind=%q, want directory", snap.Kind)
	}

	destination := filepath.Join(t.TempDir(), "restored")
	if err := ExtractDirectorySnapshot(snapshotPath, destination); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(destination, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello mesh" {
		t.Fatalf("unexpected README content %q", string(got))
	}
	got, err = os.ReadFile(filepath.Join(destination, "src", "nested", "data.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "payload" {
		t.Fatalf("unexpected nested content %q", string(got))
	}
}
