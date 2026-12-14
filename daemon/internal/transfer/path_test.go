package transfer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeJoinRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	for _, candidate := range []string{"../outside", "../../etc/passwd", filepath.Join("..", "outside"), "/etc/passwd"} {
		if _, err := SafeJoin(root, candidate); err == nil {
			t.Fatalf("expected %q to be rejected", candidate)
		}
	}
}

func TestSafeJoinRejectsSymlinkParentEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlink unavailable on this platform: %v", err)
	}
	if _, err := SafeJoin(root, "escape/new-file.txt"); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
}

func TestSafeJoinAllowsNestedPath(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	got, err := SafeJoin(root, "sub/file.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "sub", "file.txt")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
