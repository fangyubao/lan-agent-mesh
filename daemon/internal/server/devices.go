package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Existing peer lists stay immutable: tests and legacy configurations can use
// them without a configuration file. Only new pairs live in added.
type deviceNetwork struct {
	mu       sync.RWMutex
	added    []config.Peer
	clients  map[string]*http.Client
	ctx      context.Context
	code     string
	expires  time.Time
	accepted *config.Peer
	reports  map[string]observation
	changed  chan struct{}
}

func (d *deviceNetwork) init(s *Server) error {
	d.clients = map[string]*http.Client{}
	d.reports = map[string]observation{}
	d.changed = make(chan struct{}, 1)
	for _, p := range s.cfg.Peers {
		if p.Certificate != "" {
			c, err := trustedClient(s.client, p)
			if err != nil {
				return err
			}
			d.clients[p.NodeID] = c
		}
	}
	s.mux.Handle("GET /v1/topology", s.localAuth(http.HandlerFunc(s.serveTopology)))
	s.mux.Handle("POST /v1/devices/invite", s.localAuth(http.HandlerFunc(s.makeInvite)))
	s.mux.Handle("POST /v1/devices/add", s.localAuth(http.HandlerFunc(s.join)))
	s.mux.HandleFunc("POST /v1/pair", s.accept)
	s.paired.Handle("GET /v1/peer/topology", s.peerAuth(http.HandlerFunc(s.servePeerTopology)))
	return nil
}
func (s *Server) peers() []config.Peer {
	d := &s.network
	d.mu.RLock()
	defer d.mu.RUnlock()
	return append(append([]config.Peer{}, s.cfg.Peers...), d.added...)
}
func (s *Server) pollFor(id string) *peerPoll {
	s.network.mu.RLock()
	defer s.network.mu.RUnlock()
	return s.polls[id]
}
func (s *Server) peerClient(p config.Peer) *http.Client {
	s.network.mu.RLock()
	defer s.network.mu.RUnlock()
	if c := s.network.clients[p.NodeID]; c != nil {
		return c
	}
	return s.client
}
func (s *Server) startNetwork(ctx context.Context) {
	d := &s.network
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ctx = ctx
	for _, p := range append(append([]config.Peer{}, s.cfg.Peers...), d.added...) {
		if s.polls[p.NodeID] != nil {
			go s.pullPeer(ctx, p)
		}
	}
	if s.cfg.ShareTopology {
		go s.syncTopology(ctx)
	}
}

func trustedClient(base *http.Client, p config.Peer) (*http.Client, error) {
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || net.ParseIP(u.Hostname()) == nil || u.Port() == "" {
		return nil, errors.New("expected https://IP:port")
	}
	if len(p.NodeID) == 0 || len(p.NodeID) > 128 || len(p.Name) > 160 || strings.ContainsAny(p.NodeID, " \t\r\n/\\") {
		return nil, errors.New("invalid device identity")
	}
	block, rest := pem.Decode([]byte(p.Certificate))
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 || len(p.Certificate) > 16384 {
		return nil, errors.New("invalid device certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || cert.VerifyHostname(u.Hostname()) != nil || time.Now().After(cert.NotAfter) || time.Now().Before(cert.NotBefore) {
		return nil, errors.New("device certificate or address mismatch")
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	tr := base.Transport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, VerifyConnection: func(c tls.ConnectionState) error {
		if len(c.PeerCertificates) == 0 || !c.PeerCertificates[0].Equal(cert) {
			return errors.New("unexpected peer certificate")
		}
		return nil
	}}
	return &http.Client{Transport: tr, CheckRedirect: base.CheckRedirect}, nil
}
func (s *Server) identity() (config.Peer, error) {
	if !s.cfg.ShareTopology || s.cfg.Path == "" || s.cfg.TLSCertFile == "" {
		return config.Peer{}, errors.New("run setup to enable HTTPS and topology sharing")
	}
	raw, err := os.ReadFile(s.cfg.TLSCertFile)
	if err != nil {
		return config.Peer{}, err
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return config.Peer{}, errors.New("invalid certificate")
	}
	p := config.Peer{NodeID: s.cfg.NodeID, Name: s.cfg.NodeName, BaseURL: s.cfg.AdvertiseURL, Certificate: string(pem.EncodeToMemory(block))}
	_, err = trustedClient(s.client, p)
	return p, err
}
func (s *Server) makeInvite(w http.ResponseWriter, r *http.Request) {
	me, err := s.identity()
	if err != nil {
		writeError(w, 400, "setup_required", err.Error())
		return
	}
	key, err := newID()
	if err != nil {
		writeError(w, 500, "random", "could not create invitation")
		return
	}
	d := &s.network
	d.mu.Lock()
	defer d.mu.Unlock()
	d.code = key
	d.expires = time.Now().Add(10 * time.Minute)
	d.accepted = nil
	me.Token = key
	b, _ := json.Marshal(me)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"invite": "mesh1." + base64.RawURLEncoding.EncodeToString(b), "expires": d.expires})
}
func sameDevice(a, b config.Peer) bool {
	return a.NodeID == b.NodeID && a.Certificate == b.Certificate && a.BaseURL == b.BaseURL
}

// Caller holds network.mu. Keep disk and active peers in sync and never silently
// overwrite an operator's edits to the configuration while the daemon runs.
func (s *Server) addLocked(p config.Peer, c *http.Client) error {
	d := &s.network
	if p.NodeID == s.cfg.NodeID || len(p.Token) < 24 || p.DisablePull {
		return errors.New("invalid pair or own device")
	}
	cfg := *s.cfg
	cfg.Peers = append(append([]config.Peer{}, s.cfg.Peers...), d.added...)
	for _, old := range cfg.Peers {
		if sameDevice(p, old) && p.Token == old.Token {
			return nil
		}
		if old.NodeID == p.NodeID || old.BaseURL == p.BaseURL {
			return errors.New("device or address already paired")
		}
	}
	data, err := os.ReadFile(cfg.Path)
	if err != nil {
		return err
	}
	var disk config.Config
	if err = json.Unmarshal(data, &disk); err != nil {
		return err
	}
	oldJSON, _ := json.Marshal(disk)
	want, _ := json.Marshal(cfg)
	if !bytes.Equal(oldJSON, want) {
		return errors.New("configuration changed on disk; restart the daemon")
	}
	cfg.Peers = append(cfg.Peers, p)
	if err := cfg.Save(cfg.Path); err != nil {
		return err
	}
	d.added = append(d.added, p)
	d.clients[p.NodeID] = c
	s.polls[p.NodeID] = &peerPoll{requests: make(chan peerCall)}
	if d.ctx != nil {
		go s.pullPeer(d.ctx, p)
	}
	select {
	case d.changed <- struct{}{}:
	default:
	}
	return nil
}
func (s *Server) accept(w http.ResponseWriter, r *http.Request) {
	d := &s.network
	if r.TLS == nil || !s.cfg.ShareTopology {
		http.NotFound(w, r)
		return
	}
	var p config.Peer
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	if decodeJSON(r, &p) != nil {
		writeError(w, 400, "invalid_device", "invalid device")
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.code == "" || time.Now().After(d.expires) || subtle.ConstantTimeCompare([]byte(d.code), []byte(p.Token)) != 1 {
		writeError(w, 403, "invalid_invite", "invitation invalid or expired")
		return
	}
	if d.accepted != nil {
		if !sameDevice(*d.accepted, p) {
			writeError(w, 409, "used", "invitation already used")
			return
		}
		// Retry only for the identical request, with proof of the same join nonce.
		if r.Header.Get("X-Mesh-Join") != d.accepted.Token {
			writeError(w, 409, "used", "invitation already used")
			return
		}
	} else {
		client, err := trustedClient(s.client, p)
		if err != nil {
			writeError(w, 400, "invalid_peer", err.Error())
			return
		}
		p.Token = r.Header.Get("X-Mesh-Join")
		if err = s.addLocked(p, client); err != nil {
			writeError(w, 409, "pair_failed", "pairing failed, check duplicate devices or config")
			return
		}
		d.accepted = &p
	}
	writeJSON(w, 200, map[string]string{"node_id": s.cfg.NodeID})
}
func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Invite string `json:"invite"`
	}
	if decodeJSON(r, &req) != nil || !strings.HasPrefix(req.Invite, "mesh1.") || len(req.Invite) > 48000 {
		writeError(w, 400, "invalid_invite", "invalid invitation")
		return
	}
	buf, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(req.Invite, "mesh1."))
	var p config.Peer
	if err != nil || json.Unmarshal(buf, &p) != nil || p.NodeID == s.cfg.NodeID || len(p.Token) != 36 || p.DisablePull {
		writeError(w, 400, "invalid_invite", "invalid invitation or own device")
		return
	}
	me, err := s.identity()
	if err != nil {
		writeError(w, 400, "setup_required", err.Error())
		return
	}
	c, err := trustedClient(s.client, p)
	if err != nil {
		writeError(w, 400, "invalid_invite", err.Error())
		return
	}
	for _, old := range s.peers() {
		if old.NodeID == p.NodeID || old.BaseURL == p.BaseURL {
			writeError(w, 409, "duplicate", "device or address already paired")
			return
		}
	}
	me.Token = p.Token
	// Stable, private pair secret lets a joiner retry a lost response with the same invitation.
	p.Token = pairKey(s.cfg.LocalAPIToken, p)
	body, _ := json.Marshal(me)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	post, err := http.NewRequestWithContext(ctx, "POST", p.BaseURL+"/v1/pair", bytes.NewReader(body))
	if err != nil {
		writeError(w, 400, "address", "invalid address")
		return
	}
	post.Header.Set("X-Mesh-Join", p.Token)
	resp, err := c.Do(post)
	if err != nil {
		writeError(w, 502, "unreachable", "could not reach or verify inviting device")
		return
	}
	defer resp.Body.Close()
	var ack struct {
		NodeID string `json:"node_id"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&ack) != nil || ack.NodeID != p.NodeID {
		writeError(w, 409, "rejected", fmt.Sprintf("pair rejected (%d), check invitation or duplicates", resp.StatusCode))
		return
	}
	s.network.mu.Lock()
	err = s.addLocked(p, c)
	s.network.mu.Unlock()
	if err != nil {
		writeError(w, 409, "save", err.Error())
		return
	}
	writeJSON(w, 201, map[string]string{"node_id": p.NodeID, "name": p.Name})
}
func pairKey(local string, peer config.Peer) string {
	m := hmac.New(sha256.New, []byte(local))
	m.Write([]byte("mesh-pair-v1\x00" + peer.NodeID + "\x00" + peer.Token))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
