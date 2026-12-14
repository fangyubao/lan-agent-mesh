// Package browser records explicit read-only grants independently of legacy MCP shares.
// Only the local CLI writes grants. The daemon never accepts a host path from the network.
package browser

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Grant struct {
	ID     string `json:"id"`
	Root   string `json:"root"`
	Node   string `json:"node_id"`
	Peer   string `json:"peer_id"`
	Thread string `json:"thread_id"`
	Agent  string `json:"agent_id"`
}

var validID = regexp.MustCompile("^[0-9a-f]{32}$")

func dir(state string) string { return filepath.Join(state, "browser-shares") }

func contains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && filepath.IsLocal(rel)
}

func Add(state, profile string, g Grant) (string, error) {
	if !filepath.IsAbs(g.Root) || g.Node == "" {
		return "", errors.New("choose an absolute folder path and a local node")
	}
	root, err := filepath.EvalSymlinks(filepath.Clean(g.Root))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() || filepath.Dir(root) == root {
		return "", errors.New("choose a subdirectory, not a volume root")
	}
	for _, s := range []string{state, profile} {
		abs, e := filepath.Abs(s)
		if e != nil {
			return "", e
		}
		real, e := filepath.EvalSymlinks(abs)
		if e != nil {
			return "", e
		}
		if contains(root, real) || contains(real, root) {
			return "", errors.New("choose a folder separate from the node configuration and state")
		}
	}
	g.Root = root
	g.ID = ""
	data, _ := json.Marshal(g)
	hash := sha256.Sum256(data)
	g.ID = fmt.Sprintf("%x", hash[:16])
	if err = os.MkdirAll(dir(state), 0700); err != nil {
		return "", err
	}
	file := filepath.Join(dir(state), g.ID+".json")
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return g.ID, nil
	}
	if err != nil {
		return "", err
	}
	err = json.NewEncoder(f).Encode(g)
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		os.Remove(file)
		return "", err
	}
	return g.ID, nil
}

func Remove(state, id string) error {
	if !validID.MatchString(id) {
		return errors.New("invalid grant id")
	}
	return os.Remove(filepath.Join(dir(state), id+".json"))
}

func Grants(state, node string) ([]Grant, error) {
	entries, err := os.ReadDir(dir(state))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []Grant
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !validID.MatchString(id) || !entry.Type().IsRegular() {
			continue
		}
		data, e := os.ReadFile(filepath.Join(dir(state), entry.Name()))
		var g Grant
		if e == nil && json.Unmarshal(data, &g) == nil && g.ID == id && g.Node == node && filepath.IsAbs(g.Root) {
			result = append(result, g)
		}
	}
	return result, nil
}
