// mesh-connect installs a project-local MCP binding for a running MeshDesk node.
// It never reads or prints the daemon's local API token.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	binary      = "mesh-daemon-windows-amd64.exe"
	repo        = "fangyubao/lan-agent-mesh"
	release     = "v0.4.0-preview.1"
	archive     = "lan-agent-mesh-0.4.0-preview.1.zip"
	archiveHash = "1c15f5efb1a3a1cfe41f06934645f5a673eaed43f2a68747d91da9b80d42016e"
	binaryHash  = "c6b37d6bdced786d8882af8b073ec3ee3d66f49781ed9fdd6fa9f6497a3d6f4d"
)

type spec struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}
type result struct {
	Node    string          `json:"node_id"`
	Agent   string          `json:"agent_id"`
	Runtime string          `json:"runtime_source"`
	Binding string          `json:"binding"`
	File    string          `json:"project_file,omitempty"`
	Servers map[string]spec `json:"mcpServers"`
}

func main() {
	config := flag.String("config", "", "absolute path to the running node configuration")
	node := flag.String("node", "", "expected local node ID")
	client := flag.String("client", "", "codex, claude, cursor or another host's short name")
	project := flag.String("project", ".", "project root")
	flag.Parse()
	dir, err := os.Executable()
	if err == nil {
		var r result
		r, err = connect(filepath.Dir(dir), *config, *node, *client, *project)
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(r)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Mesh Connect:", err)
		os.Exit(1)
	}
}

func connect(dir, config, node, client, project string) (result, error) {
	var r result
	client = strings.ToLower(client)
	if !regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,39}$").MatchString(client) || node == "" || !filepath.IsAbs(config) {
		return r, errors.New("expected -client HOST -config ABSOLUTE_PATH -node ID")
	}
	if f, e := os.Stat(config); e != nil || !f.Mode().IsRegular() {
		return r, errors.New("local profile missing; open the intended node in MeshDesk on this computer")
	}
	project, err := filepath.Abs(project)
	if err != nil {
		return r, err
	}
	project, err = filepath.EvalSymlinks(project)
	if err != nil {
		return r, err
	}
	if f, e := os.Stat(project); e != nil || !f.IsDir() {
		return r, errors.New("project must be a directory")
	}
	exe, src, err := runtimePath(dir)
	if err != nil {
		return r, err
	}
	if err = verifyNode(exe, config, node); err != nil {
		return r, err
	}
	hash := sha256.Sum256([]byte(strings.ToLower(project) + "\x00" + node))
	id := fmt.Sprintf("%s-%x", client, hash[:6])
	name := client + " / " + filepath.Base(project)
	entry := spec{exe, []string{"mcp-flat"}, map[string]string{"MESH_CONFIG": config, "MESH_AGENT_ID": id, "MESH_AGENT_NAME": name}}
	r = result{Node: node, Agent: id, Runtime: src, Servers: map[string]spec{"lan_mesh": entry}}
	r.File, r.Binding, err = installBinding(project, client, r.Servers)
	return r, err
}

// Verify with the CLI before altering a project. Don't start a dummy MCP
// session with MESH_AGENT_ID: it would make an unconnected Agent look online.
func verifyNode(exe, config, node string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "call", "mesh.node.info")
	cmd.Dir = filepath.Dir(exe)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(v), "MESH_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "MESH_CONFIG="+config)
	b, err := cmd.Output()
	if err != nil {
		return errors.New("cannot reach local node; open this profile in MeshDesk and retry")
	}
	var n struct {
		ID string `json:"node_id"`
	}
	if json.Unmarshal(b, &n) != nil || n.ID != node {
		return errors.New("wrong node; no project configuration changed")
	}
	return nil
}

// Only create a missing file. For an existing configuration, leave merging
// to the host so TOML, JSONC, unrelated entries and user comments survive.
func installBinding(project, client string, servers map[string]spec) (string, string, error) {
	var rel string
	var data []byte
	switch client {
	case "codex":
		rel = filepath.Join(".codex", "config.toml")
		s := servers["lan_mesh"]
		quote := func(v string) string { b, _ := json.Marshal(v); return string(b) }
		data = []byte(fmt.Sprintf("[mcp_servers.lan_mesh]\ncommand = %s\nargs = [\"mcp-flat\"]\n\n[mcp_servers.lan_mesh.env]\nMESH_CONFIG = %s\nMESH_AGENT_ID = %s\nMESH_AGENT_NAME = %s\n", quote(s.Command), quote(s.Env["MESH_CONFIG"]), quote(s.Env["MESH_AGENT_ID"]), quote(s.Env["MESH_AGENT_NAME"])))
	case "cursor", "claude":
		rel = ".mcp.json"
		if client == "cursor" {
			rel = filepath.Join(".cursor", "mcp.json")
		}
		data, _ = json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
		data = append(data, '\n')
	default:
		return "", "host_setup_required", nil
	}
	path := filepath.Join(project, rel)
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return path, "", err
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || !strings.EqualFold(resolved, parent) {
		return path, "", errors.New("refusing redirected settings directory")
	}
	if info, e := os.Lstat(path); e == nil {
		if !info.Mode().IsRegular() {
			return path, "", errors.New("settings path is not a regular file")
		}
		existing, e := os.ReadFile(path)
		if e != nil {
			return path, "", e
		}
		if bytes.Equal(existing, data) {
			return path, "unchanged", nil
		}
		return path, "merge_required", nil
	} else if !os.IsNotExist(e) {
		return path, "", e
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return path, "", err
	}
	_, err = f.Write(data)
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		return path, "", err
	}
	return path, "created", nil
}

func checkHash(path, expected string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return errors.New("SHA-256 mismatch; installation stopped")
	}
	return nil
}

func runtimePath(dir string) (string, string, error) {
	// The executable shipped next to this helper is already the local installation.
	path := filepath.Join(dir, binary)
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
		return path, "local", nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", "", err
	}
	dst := filepath.Join(cache, "LANAgentMesh", "clients", release)
	path = filepath.Join(dst, binary)
	if _, err = os.Stat(path); err == nil {
		return path, "cached", checkHash(path, binaryHash)
	}
	if err = os.MkdirAll(dst, 0700); err != nil {
		return "", "", err
	}
	temp, err := os.MkdirTemp(dst, "fetch-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(temp)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "release", "download", release, "--repo", repo, "--pattern", archive, "--dir", temp)
	cmd.Dir = temp
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_HOST=github.com")
	if cmd.Run() != nil {
		return "", "", errors.New("download failed; check GitHub CLI access to the private repository or restore the local release")
	}
	if err = extract(filepath.Join(temp, archive), path); err != nil {
		return "", "", err
	}
	return path, "downloaded", nil
}

func extract(src, dst string) error {
	if err := checkHash(src, archiveHash); err != nil {
		return err
	}
	z, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, item := range z.File {
		if item.Name != "lan-agent-mesh/dist/"+binary {
			continue
		}
		in, err := item.Open()
		if err != nil {
			return err
		}
		defer in.Close()
		tmp := filepath.Join(filepath.Dir(src), binary)
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if err = checkHash(tmp, binaryHash); err != nil {
			return err
		}
		return os.Rename(tmp, dst)
	}
	return errors.New("client is missing from verified release")
}
