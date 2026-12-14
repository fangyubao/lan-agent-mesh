package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/browser"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/store"
)

type browseQuery struct {
	Op     string `json:"op"`
	Node   string `json:"node_id,omitempty"`
	Peer   string `json:"peer_id,omitempty"`
	Thread string `json:"thread_id,omitempty"`
	Agent  string `json:"agent_id,omitempty"`
	ID     string `json:"id,omitempty"`
	Path   string `json:"path,omitempty"`
	Offset int    `json:"offset,omitempty"`
}
type browseItem struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Dir      bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	Modified string `json:"modified,omitempty"`
	Peer     string `json:"peer_id,omitempty"`
	Editable bool   `json:"editable,omitempty"`
}
type browsePage struct {
	Items   []browseItem `json:"items"`
	More    bool         `json:"more,omitempty"`
	Content string       `json:"content,omitempty"`
}

func (s *Server) browserMember(r *http.Request, id, localAgent, peer, remoteAgent string) bool {
	if id == "" {
		return localAgent == "" && remoteAgent == ""
	}
	t, ok := s.store.GetThread(id)
	if !ok || localAgent == "" {
		return false
	}
	if _, ok = store.ThreadParticipantFor(t, localAgent, s.cfg.NodeID); !ok {
		return false
	}
	canonical, err := s.canonicalThreadForAgent(r, t, localAgent)
	if err != nil || canonical.Status != "active" {
		return false
	}
	if _, ok = store.ThreadParticipantFor(canonical, localAgent, s.cfg.NodeID); !ok {
		return false
	}
	if peer == "" {
		return true
	}
	for _, p := range canonical.Participants {
		if p.NodeID == peer && (remoteAgent == "" || p.AgentID == remoteAgent) {
			return true
		}
	}
	return false
}

func (s *Server) localBrowser(w http.ResponseWriter, r *http.Request) {
	var q browseQuery
	if decodeJSON(r, &q) != nil {
		writeError(w, 400, "invalid_query", "invalid browser request")
		return
	}
	if q.Op == "check" {
		_, paired := s.peer(q.Peer)
		if q.Node != s.cfg.NodeID || (q.Peer != "" && !paired) || !s.browserMember(r, q.Thread, q.Agent, q.Peer, "") {
			writeError(w, 403, "invalid_audience", "select a paired device and an active conversation participant")
			return
		}
		writeJSON(w, 200, struct{}{})
		return
	}
	if q.Node == "" || q.Node == s.cfg.NodeID {
		s.serveBrowser(w, r, q, "")
		return
	}
	peer, ok := s.peer(q.Node)
	if !ok || !s.browserMember(r, q.Thread, q.Agent, q.Node, "") {
		writeError(w, 403, "no_access", "pair directly and select an active shared conversation")
		return
	}
	q.Node = ""
	q.Peer = ""
	data, _ := json.Marshal(q)
	resp, err := s.peerRequest(r, peer, "POST", "/v1/peer/browser", data)
	if err != nil {
		writeError(w, 502, "offline", "peer unavailable")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		writeError(w, 502, "unavailable", "peer cannot show this folder or file")
		return
	}
	var page browsePage
	if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&page) != nil || len(page.Items) > 250 || len(page.Content) > 256<<10 {
		writeError(w, 502, "invalid_page", "invalid reply")
		return
	}
	for i := range page.Items {
		page.Items[i].Editable = false
		page.Items[i].Peer = ""
	}
	writeJSON(w, 200, page)
}

func (s *Server) peerBrowser(w http.ResponseWriter, r *http.Request) {
	var q browseQuery
	if decodeJSON(r, &q) != nil || q.Node != "" || q.Peer != "" {
		writeError(w, 400, "invalid_query", "invalid request")
		return
	}
	s.serveBrowser(w, r, q, r.Header.Get("X-Mesh-Node-ID"))
}

func (s *Server) serveBrowser(w http.ResponseWriter, r *http.Request, q browseQuery, caller string) {
	if (q.Op != "list" && q.Op != "read") || q.Offset < 0 || q.Offset > 1000000 || (q.Thread == "") != (q.Agent == "") {
		writeError(w, 400, "invalid_query", "invalid file selection")
		return
	}
	if q.Thread != "" && caller == "" {
		t, _ := s.store.GetThread(q.Thread)
		if _, ok := store.ThreadParticipantFor(t, q.Agent, s.cfg.NodeID); !ok {
			writeError(w, 403, "not_member", "not a local participant")
			return
		}
	}
	grants, err := browser.Grants(s.cfg.StateDir, s.cfg.NodeID)
	if err != nil {
		writeError(w, 500, "unavailable", "cannot load folders")
		return
	}
	var items []browseItem
	root := ""
	// Existing MCP shares remain local. They never grant peer browsing implicitly.
	if caller == "" && q.Thread == "" {
		for _, sh := range s.cfg.Shares {
			if !sh.Read {
				continue
			}
			id := "local:" + sh.Name
			if id == q.ID {
				root = sh.Path
			}
			items = append(items, browseItem{ID: id, Name: sh.Name, Dir: true})
		}
	}
	authorized := map[string]bool{}
	for _, g := range grants {
		if g.Thread != q.Thread || (q.ID != "" && g.ID != q.ID) {
			continue
		}
		if caller != "" {
			if g.Peer != caller {
				continue
			}
			if _, seen := authorized[g.Agent]; !seen {
				authorized[g.Agent] = s.browserMember(r, g.Thread, g.Agent, caller, q.Agent)
			}
			if !authorized[g.Agent] {
				continue
			}
		}
		if q.ID == g.ID {
			root = g.Root
		}
		item := browseItem{ID: g.ID, Name: filepath.Base(g.Root), Dir: true}
		if caller == "" {
			item.Peer = g.Peer
			item.Editable = true
		}
		items = append(items, item)
	}
	if q.ID == "" && q.Path == "" && q.Op == "list" {
		writeJSON(w, 200, paginate(items, q.Offset))
		return
	}
	if root == "" {
		writeError(w, 403, "no_access", "folder unavailable")
		return
	}
	page, err := openBrowser(root, q)
	if err != nil {
		writeError(w, 400, "unavailable", "folder unavailable or preview requires UTF-8 text up to 256 KiB")
		return
	}
	writeJSON(w, 200, page)
}

func paginate(items []browseItem, offset int) browsePage {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Dir != items[j].Dir {
			return items[i].Dir
		}
		return items[i].Name < items[j].Name
	})
	start := min(offset, len(items))
	end := min(start+250, len(items))
	return browsePage{Items: items[start:end], More: end < len(items)}
}

func openBrowser(base string, q browseQuery) (browsePage, error) {
	var empty browsePage
	deny := errors.New("invalid selection")
	if len(q.Path) > 4096 || q.Path != "" && (!fs.ValidPath(q.Path) || strings.ContainsAny(q.Path, "\\:\x00")) {
		return empty, deny
	}
	real, err := filepath.EvalSymlinks(base)
	if err != nil || real != filepath.Clean(base) {
		return empty, deny
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	path := "."
	if q.Path != "" {
		for _, name := range strings.Split(q.Path, "/") {
			path = filepath.Join(path, name)
			st, e := root.Lstat(path)
			if e != nil || st.Mode()&os.ModeSymlink != 0 {
				return empty, deny
			}
		}
	}
	st, err := root.Stat(path)
	if err != nil {
		return empty, err
	}
	const limit = 256 << 10
	if q.Op == "list" && !st.IsDir() || q.Op == "read" && (!st.Mode().IsRegular() || st.Size() > limit) {
		return empty, deny
	}
	f, err := root.Open(path)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	if q.Op == "read" {
		data, e := io.ReadAll(io.LimitReader(f, limit+1))
		if e != nil || len(data) > limit || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return empty, deny
		}
		return browsePage{Content: string(data)}, nil
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return empty, err
	}
	var items []browseItem
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || strings.ContainsAny(entry.Name(), "\\:") || !utf8.ValidString(entry.Name()) {
			continue
		}
		info, e := entry.Info()
		if e != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			continue
		}
		items = append(items, browseItem{Name: entry.Name(), Dir: info.IsDir(), Size: info.Size(), Modified: info.ModTime().UTC().Format(time.RFC3339)})
	}
	return paginate(items, q.Offset), nil
}
