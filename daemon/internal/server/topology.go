package server

import (
	"context"
	"encoding/json"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
	"io"
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"
)

type publicAgent struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Runtime      string   `json:"runtime,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Online       bool     `json:"online"`
}
type device struct {
	ID     string        `json:"node_id"`
	Name   string        `json:"name"`
	Online bool          `json:"online"`
	Route  string        `json:"route"`
	Path   []string      `json:"path"`
	Links  []string      `json:"links"`
	Agents []publicAgent `json:"agents"`
}
type topology struct {
	Self    string   `json:"self"`
	Sharing bool     `json:"sharing"`
	Nodes   []device `json:"nodes"`
}
type observation struct {
	at    time.Time
	nodes []device
}

const reportLife = 12 * time.Second

// Local records are authoritative. Never reflect a learned path back through a
// node already in it, and never forward stale or disconnected observations.
func (s *Server) graph(recipient string) topology {
	me := s.cfg.NodeID
	here := device{ID: me, Name: s.cfg.NodeName, Online: true, Route: "local", Path: []string{me}, Agents: []publicAgent{}, Links: []string{}}
	for _, a := range s.store.Agents() {
		if a.NodeID == me {
			here.Agents = append(here.Agents, publicAgent{a.ID, a.Name, a.Runtime, a.Capabilities, a.Online})
		}
	}
	sort.Slice(here.Agents, func(i, j int) bool { return here.Agents[i].ID < here.Agents[j].ID })
	peers := s.peers()
	sort.Slice(peers, func(i, j int) bool { return peers[i].NodeID < peers[j].NodeID })
	list := map[string]device{}
	d := &s.network
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, p := range peers {
		if recipient == "" {
			list[p.NodeID] = device{ID: p.NodeID, Name: p.Name, Route: "offline", Path: []string{me, p.NodeID}, Agents: []publicAgent{}}
		}
	}
	for _, p := range peers {
		obs, ok := d.reports[p.NodeID]
		if !ok || time.Since(obs.at) > reportLife {
			continue
		}
		here.Links = append(here.Links, p.NodeID)
		for _, item := range obs.nodes {
			if item.ID == me || slices.Contains(item.Path, me) || slices.Contains(item.Path, recipient) {
				continue
			}
			if old, ok := list[item.ID]; ok && old.Online && len(old.Path) <= 1+len(item.Path) {
				continue
			}
			item.Path = append([]string{me}, item.Path...)
			item.Route = "indirect"
			if item.ID == p.NodeID {
				item.Route = "direct"
				if poll := s.polls[p.NodeID]; poll != nil && poll.active() {
					item.Route = "peer_poll"
				}
			}
			list[item.ID] = item
		}
	}
	out := topology{Self: me, Sharing: s.cfg.ShareTopology, Nodes: []device{here}}
	for _, n := range list {
		out.Nodes = append(out.Nodes, n)
	}
	sort.Slice(out.Nodes, func(i, j int) bool {
		a, b := out.Nodes[i], out.Nodes[j]
		if a.Online != b.Online {
			return a.Online
		}
		if len(a.Path) != len(b.Path) {
			return len(a.Path) < len(b.Path)
		}
		return a.ID < b.ID
	})
	return out
}
func (s *Server) serveTopology(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.graph(""))
}
func (s *Server) servePeerTopology(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.ShareTopology {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, 200, s.graph(r.Header.Get("X-Mesh-Node-ID")))
}
func (s *Server) collect(ctx context.Context, p config.Peer) {
	resp, err := s.peerRequestContext(ctx, p, "GET", "/v1/peer/topology", nil)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return
	}
	var t topology
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&t) != nil || t.Self != p.NodeID || len(t.Nodes) == 0 || len(t.Nodes) > 1024 || t.Nodes[0].ID != p.NodeID {
		return
	}
	seen := map[string]bool{}
	for _, n := range t.Nodes {
		if n.ID == "" || seen[n.ID] || !n.Online || len(n.Path) == 0 || len(n.Path) > 64 || n.Path[0] != p.NodeID || n.Path[len(n.Path)-1] != n.ID || len(n.Agents) > 1024 {
			return
		}
		seen[n.ID] = true
		for i, hop := range n.Path {
			if hop == "" || slices.Contains(n.Path[:i], hop) || hop == s.cfg.NodeID {
				return
			}
		}
	}
	s.network.mu.Lock()
	s.network.reports[p.NodeID] = observation{time.Now(), t.Nodes}
	s.network.mu.Unlock()
}
func (s *Server) syncTopology(ctx context.Context) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		round, cancel := context.WithTimeout(ctx, 2400*time.Millisecond)
		var wg sync.WaitGroup
		for _, p := range s.peers() {
			wg.Add(1)
			go func() { defer wg.Done(); s.collect(round, p) }()
		}
		wg.Wait()
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.network.changed:
		}
	}
}
