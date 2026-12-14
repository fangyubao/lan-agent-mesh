package store

import (
	"database/sql"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
)

type state struct {
	Agents         map[string]model.Agent              `json:"agents"`
	Messages       []model.Message                     `json:"messages"`
	Transfers      map[string]model.Transfer           `json:"transfers"`
	Contexts       map[string]model.ContextRecord      `json:"contexts"`
	Threads        map[string]model.ConversationThread `json:"threads"`
	ThreadMessages map[string][]model.ThreadMessage    `json:"thread_messages"`
	ThreadCursors  map[string]model.ThreadCursor       `json:"thread_cursors"`
}

type Store struct {
	mu   sync.RWMutex
	db   *sql.DB
	data state
}

func (s *Store) UpsertAgent(a model.Agent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Agents[a.ID] = a
	return s.saveLocked(row{"agent", a.ID, a})
}

func (s *Store) Agents() []model.Agent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Agent, 0, len(s.data.Agents))
	for _, a := range s.data.Agents {
		a.Online = time.Since(a.LastSeen) < 2*time.Minute
		out = append(out, a)
	}
	return out
}

func (s *Store) AddMessage(m model.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.data.Messages {
		if existing.ID == m.ID {
			return nil
		}
	}
	changes := []row{{"message", m.ID, m}}
	s.data.Messages = append(s.data.Messages, m)
	if len(s.data.Messages) > 10000 {
		changes = append(changes, row{"message", s.data.Messages[0].ID, nil})
		s.data.Messages = append([]model.Message(nil), s.data.Messages[len(s.data.Messages)-10000:]...)
	}
	return s.saveLocked(changes...)
}

func (s *Store) Inbox(agentID string, limit int) []model.Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	out := make([]model.Message, 0)
	for i := 0; i < len(s.data.Messages) && len(out) < limit; i++ {
		m := s.data.Messages[i]
		if m.ToAgentID != "" && m.ToAgentID != agentID {
			continue
		}
		acked := false
		for _, id := range m.AckedBy {
			if id == agentID {
				acked = true
				break
			}
		}
		if !acked {
			out = append(out, m)
		}
	}
	return out
}

func (s *Store) AckMessage(messageID, agentID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Messages {
		if s.data.Messages[i].ID != messageID {
			continue
		}
		if s.data.Messages[i].ToAgentID != "" && s.data.Messages[i].ToAgentID != agentID {
			return false, nil
		}
		for _, id := range s.data.Messages[i].AckedBy {
			if id == agentID {
				return true, nil
			}
		}
		s.data.Messages[i].AckedBy = append(s.data.Messages[i].AckedBy, agentID)
		s.data.Messages[i].ReadAt = time.Now().UTC()
		return true, s.saveLocked(row{"message", messageID, s.data.Messages[i]})
	}
	return false, nil
}

func (s *Store) PutContext(record model.ContextRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.data.Contexts[record.ID]; ok {
		record.CreatedAt = existing.CreatedAt
	}
	s.data.Contexts[record.ID] = record
	return s.saveLocked(row{"context", record.ID, record})
}

func (s *Store) SearchContext(projectID, query string, limit int) []model.ContextRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]model.ContextRecord, 0)
	for _, record := range s.data.Contexts {
		if projectID != "" && record.ProjectID != projectID {
			continue
		}
		if q != "" {
			matched := strings.Contains(strings.ToLower(record.Title), q) || strings.Contains(strings.ToLower(record.Content), q)
			if !matched {
				for _, tag := range record.Tags {
					if strings.Contains(strings.ToLower(tag), q) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Store) PutTransfer(t model.Transfer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Transfers[t.ID] = t
	return s.saveLocked(row{"transfer", t.ID, t})
}

func (s *Store) GetTransfer(id string) (model.Transfer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.data.Transfers[id]
	return t, ok
}

func (s *Store) ExpiredSnapshots(at time.Time) []model.Transfer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var expired []model.Transfer
	for _, t := range s.data.Transfers {
		if t.Direction == "inbound" && (t.State == "approved" || (t.State == "expired" && t.SnapshotPath != "")) && !t.ExpiresAt.IsZero() && !at.Before(t.ExpiresAt) {
			expired = append(expired, t)
		}
	}
	return expired
}

func (s *Store) Transfers(direction, stateFilter string, limit int) []model.Transfer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	out := make([]model.Transfer, 0)
	for _, t := range s.data.Transfers {
		if direction != "" && t.Direction != direction {
			continue
		}
		if stateFilter != "" && t.State != stateFilter {
			continue
		}
		out = append(out, t)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
