package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserFolderBoundary(t *testing.T) {
	base := t.TempDir()
	sub := filepath.Join(base, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "ok"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside", "sub/../sub/ok", "sub//ok", "/sub/ok", "sub\\ok", "sub/ok:stream", "sub/ok\x00"} {
		if _, err := openBrowser(base, browseQuery{Op: "read", Path: path}); err == nil {
			t.Fatalf("unexpected read %q", path)
		}
	}
	if page, err := openBrowser(base, browseQuery{Op: "read", Path: "sub/ok"}); err != nil || page.Content != "hello" {
		t.Fatalf("unexpected preview %v, %v", page, err)
	}
	if err := os.Symlink(sub, filepath.Join(base, "alias")); err != nil {
		t.Logf("links unavailable: %v", err)
		return
	}
	if _, err := openBrowser(base, browseQuery{Op: "read", Path: "alias/ok"}); err == nil {
		t.Fatal("link should be excluded")
	}
	if page, err := openBrowser(base, browseQuery{Op: "list"}); err != nil || len(page.Items) != 1 || page.Items[0].Name != "sub" {
		t.Fatalf("unexpected listing %v, %v", page, err)
	}
}

func TestFolderPagination(t *testing.T) {
	items := make([]browseItem, 251)
	items[250] = browseItem{Dir: true, Name: "dir"}
	page := paginate(items, 0)
	if len(page.Items) != 250 || !page.More || !page.Items[0].Dir {
		t.Fatal("expected directories first and another page")
	}
	page = paginate(items, 250)
	if len(page.Items) != 1 || page.More {
		t.Fatal("unexpected last page")
	}
	if page = paginate(items, 500); len(page.Items) != 0 || page.More {
		t.Fatal("unexpected results past end")
	}
}
