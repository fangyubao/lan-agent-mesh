package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/adapter"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type Peer struct {
	Certificate string `json:"certificate,omitempty"`
	DisablePull bool   `json:"disable_pull,omitempty"`
	NodeID      string `json:"node_id"`
	Name        string `json:"name"`
	BaseURL     string `json:"base_url"`
	Token       string `json:"token"` // Pairwise shared secret; configure the same value on both peers.
}

type Share struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Read      bool   `json:"read"`
	Write     bool   `json:"write"`
	AllowSend bool   `json:"allow_send"`
}

type Config struct {
	Path                  string         `json:"-"`
	ShareTopology         bool           `json:"share_topology,omitempty"`
	Adapters              []adapter.Spec `json:"adapters,omitempty"`
	NodeID                string         `json:"node_id"`
	NodeName              string         `json:"node_name"`
	ListenAddr            string         `json:"listen_addr"`
	AdvertiseURL          string         `json:"advertise_url"`
	TLSCertFile           string         `json:"tls_cert_file,omitempty"`
	TLSKeyFile            string         `json:"tls_key_file,omitempty"`
	TLSCAFile             string         `json:"tls_ca_file,omitempty"`
	AllowLegacyTransfers  bool           `json:"allow_legacy_transfers,omitempty"`
	AllowInsecurePeerHTTP bool           `json:"allow_insecure_peer_http,omitempty"`
	LocalAPIToken         string         `json:"local_api_token"`
	StateDir              string         `json:"state_dir"`
	Peers                 []Peer         `json:"peers"`
	Shares                []Share        `json:"shares"`
}

func Default() (*Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	nodeSuffix, err := randomHex(6)
	if err != nil {
		return nil, err
	}
	token, err := randomHex(32)
	if err != nil {
		return nil, err
	}
	return &Config{
		NodeID:        "node-" + nodeSuffix,
		NodeName:      hostnameOr("LAN Agent Mesh Node"),
		ListenAddr:    "127.0.0.1:47831",
		AdvertiseURL:  "",
		LocalAPIToken: token,
		StateDir:      filepath.Join(home, ".lan-agent-mesh"),
		Peers:         []Peer{},
		Shares:        []Share{},
	}, nil
}

func LoadOrCreate(path string) (*Config, bool, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		var cfg Config
		if err := json.Unmarshal(b, &cfg); err != nil {
			return nil, false, fmt.Errorf("decode config: %w", err)
		}
		if err := cfg.Validate(); err != nil {
			return nil, false, err
		}
		cfg.Path = path
		return &cfg, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	cfg, err := Default()
	if err != nil {
		return nil, false, err
	}
	if err := cfg.Save(path); err != nil {
		return nil, false, err
	}
	cfg.Path = path
	return cfg, true, nil
}

func (c *Config) Save(path string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (c *Config) Validate() error {
	if strings.TrimSpace(c.NodeID) == "" {
		return errors.New("node_id is required")
	}
	if strings.TrimSpace(c.NodeName) == "" {
		return errors.New("node_name is required")
	}
	if strings.TrimSpace(c.ListenAddr) == "" {
		return errors.New("listen_addr is required")
	}
	if len(c.LocalAPIToken) < 24 {
		return errors.New("local_api_token must contain at least 24 characters")
	}
	if strings.TrimSpace(c.StateDir) == "" {
		return errors.New("state_dir is required")
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return errors.New("tls_cert_file and tls_key_file must be configured together")
	}
	for label, path := range map[string]string{"tls_cert_file": c.TLSCertFile, "tls_key_file": c.TLSKeyFile, "tls_ca_file": c.TLSCAFile} {
		if path != "" {
			if _, err := os.Stat(path); err != nil {
				return fmt.Errorf("%s cannot be accessed: %w", label, err)
			}
		}
	}
	if len(c.Peers) > 0 && !c.AllowInsecurePeerHTTP {
		if c.TLSCertFile == "" || c.TLSKeyFile == "" {
			return errors.New("TLS certificate and key are required when peers are configured; set allow_insecure_peer_http=true only for isolated development networks")
		}
	}
	seenPeers := map[string]bool{}
	for _, p := range c.Peers {
		if p.NodeID == "" || p.BaseURL == "" || len(p.Token) < 24 {
			return fmt.Errorf("peer %q requires node_id, base_url and a token of at least 24 characters", p.Name)
		}
		if p.NodeID == c.NodeID {
			return errors.New("peer must not use the local node ID")
		}
		if seenPeers[p.NodeID] {
			return fmt.Errorf("duplicate peer node_id %q", p.NodeID)
		}
		seenPeers[p.NodeID] = true
		u, err := url.Parse(p.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("peer %q has invalid base_url", p.NodeID)
		}
		if u.Scheme == "http" && !c.AllowInsecurePeerHTTP {
			return fmt.Errorf("peer %q must use https unless allow_insecure_peer_http=true", p.NodeID)
		}
	}
	seenAdapters := map[string]bool{}
	for _, a := range c.Adapters {
		if err := a.Validate(); err != nil {
			return fmt.Errorf("adapter %q: %w", a.ID, err)
		}
		if seenAdapters[a.ID] {
			return fmt.Errorf("duplicate adapter %q", a.ID)
		}
		seenAdapters[a.ID] = true
		for _, owner := range a.Owners {
			if owner != c.NodeID && !seenPeers[owner] {
				return fmt.Errorf("unknown owner node %q", owner)
			}
		}
	}
	seenShares := map[string]bool{}
	for _, s := range c.Shares {
		if strings.TrimSpace(s.Name) == "" || strings.ContainsAny(s.Name, `/\\`) {
			return fmt.Errorf("invalid share name %q", s.Name)
		}
		if seenShares[s.Name] {
			return fmt.Errorf("duplicate share name %q", s.Name)
		}
		seenShares[s.Name] = true
		if !filepath.IsAbs(s.Path) {
			return fmt.Errorf("share %q path must be absolute", s.Name)
		}
		info, err := os.Stat(s.Path)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("share %q path must exist and be a directory: %s", s.Name, s.Path)
		}
	}
	return nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hostnameOr(fallback string) string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return fallback
	}
	return h
}
