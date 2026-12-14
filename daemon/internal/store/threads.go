package store

import (
	"errors"
	"sort"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
)

var ErrThreadExists = errors.New("thread already exists")
var ErrThreadNotFound = errors.New("thread not found")
var ErrThreadClosed = errors.New("thread is not active")
var ErrNotParticipant = errors.New("agent is not a thread participant")

func (s *Store) CreateThread(t model.ConversationThread) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Threads[t.ID]; ok {
		return ErrThreadExists
	}
	if t.Status == "" {
		t.Status = "active"
	}
	s.data.Threads[t.ID] = t
	return s.saveLocked(row{"thread", t.ID, t})
}

// UpsertThreadReplica stores only the thread metadata on participant nodes. The
// canonical transcript remains on OwnerNodeID to preserve one global sequence.
func (s *Store) UpsertThreadReplica(t model.ConversationThread) error {
	return s.MergeThreadReplicas([]model.ConversationThread{t})
}

// Merge one owner's metadata in a single write. A delayed push or refresh
// must never roll back the transcript sequence or replace another owner.
func (s *Store) MergeThreadReplicas(threads []model.ConversationThread) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range threads {
		if old, ok := s.data.Threads[t.ID]; ok && (!old.RemoteReplica || old.OwnerNodeID != t.OwnerNodeID) {
			return ErrThreadExists
		}
	}
	previous := make(map[string]model.ConversationThread)
	for _, t := range threads {
		old, exists := s.data.Threads[t.ID]
		if exists && (old.LastSequence > t.LastSequence ||
			(old.LastSequence == t.LastSequence && !t.UpdatedAt.After(old.UpdatedAt))) {
			continue
		}
		if _, saved := previous[t.ID]; !saved {
			previous[t.ID] = old
		}
		t.RemoteReplica = true
		s.data.Threads[t.ID] = t
	}
	if len(previous) == 0 {
		return nil
	}
	changes := make([]row, 0, len(previous))
	for id := range previous {
		changes = append(changes, row{"thread", id, s.data.Threads[id]})
	}
	if err := s.saveLocked(changes...); err != nil {
		for id, old := range previous {
			if old.ID == "" {
				delete(s.data.Threads, id)
			} else {
				s.data.Threads[id] = old
			}
		}
		return err
	}
	return nil
}

func (s *Store) GetThread(id string) (model.ConversationThread, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.data.Threads[id]
	return t, ok
}

func (s *Store) ListThreads(agentID, nodeID string) []model.ConversationThread {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.ConversationThread, 0)
	for _, t := range s.data.Threads {
		for _, p := range t.Participants {
			if p.NodeID == nodeID && (agentID == "" || p.AgentID == agentID) {
				out = append(out, t)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func isThreadParticipant(t model.ConversationThread, agentID, nodeID string) bool {
	for _, p := range t.Participants {
		if p.AgentID == agentID && (nodeID == "" || p.NodeID == nodeID) {
			return true
		}
	}
	return false
}

func ThreadParticipantFor(t model.ConversationThread, agentID, nodeID string) (model.ThreadParticipant, bool) {
	for _, p := range t.Participants {
		if p.AgentID == agentID && (nodeID == "" || p.NodeID == nodeID) {
			return p, true
		}
	}
	return model.ThreadParticipant{}, false
}

func (s *Store) AddThreadParticipant(threadID string, p model.ThreadParticipant, startAtLatest bool) (model.ConversationThread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.data.Threads[threadID]
	if !ok {
		return model.ConversationThread{}, ErrThreadNotFound
	}
	for _, existing := range t.Participants {
		if existing.AgentID == p.AgentID && existing.NodeID == p.NodeID {
			return t, nil
		}
	}
	t.Participants = append(t.Participants, p)
	var changes []row
	if startAtLatest {
		key := threadID + "\x00" + p.NodeID + "\x00" + p.AgentID
		s.data.ThreadCursors[key] = model.ThreadCursor{ThreadID: threadID, NodeID: p.NodeID, AgentID: p.AgentID, Sequence: t.LastSequence, UpdatedAt: time.Now().UTC()}
		changes = append(changes, row{"cursor", key, s.data.ThreadCursors[key]})
	}
	t.UpdatedAt = time.Now().UTC()
	s.data.Threads[threadID] = t
	return t, s.saveLocked(append(changes, row{"thread", t.ID, t})...)
}

func (s *Store) AppendThreadMessage(msg model.ThreadMessage) (model.ThreadMessage, model.ConversationThread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.data.Threads[msg.ThreadID]
	if !ok {
		return model.ThreadMessage{}, model.ConversationThread{}, ErrThreadNotFound
	}
	if t.RemoteReplica {
		return model.ThreadMessage{}, model.ConversationThread{}, errors.New("thread transcript is owned by another node")
	}
	for _, existing := range s.data.ThreadMessages[msg.ThreadID] {
		if existing.ID == msg.ID {
			return existing, t, nil
		}
	}
	if t.Status == "resolved" || t.Status == "cancelled" || (t.Status == "paused" && msg.Kind != "system" && msg.Kind != "user_intervention" && msg.Kind != "summary") {
		return model.ThreadMessage{}, t, ErrThreadClosed
	}
	t.LastSequence++
	msg.Sequence = t.LastSequence
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now().UTC()
	}
	s.data.ThreadMessages[msg.ThreadID] = append(s.data.ThreadMessages[msg.ThreadID], msg)
	t.UpdatedAt = msg.CreatedAt
	s.data.Threads[msg.ThreadID] = t
	return msg, t, s.saveLocked(row{"thread", t.ID, t}, turnRow(msg))
}

func (s *Store) ThreadNext(threadID, agentID, nodeID string, limit int) (model.ConversationThread, []model.ThreadMessage, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.data.Threads[threadID]
	if !ok {
		return model.ConversationThread{}, nil, 0, ErrThreadNotFound
	}
	if t.RemoteReplica {
		return model.ConversationThread{}, nil, 0, errors.New("remote thread must be queried through its owner")
	}
	if !isThreadParticipant(t, agentID, nodeID) {
		return model.ConversationThread{}, nil, 0, ErrNotParticipant
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	cursorKey := threadID + "\x00" + nodeID + "\x00" + agentID
	previous := s.data.ThreadCursors[cursorKey]
	cursor := previous.Sequence
	all := s.data.ThreadMessages[threadID]
	out := make([]model.ThreadMessage, 0, limit)
	var next int64 = cursor
	for _, msg := range all {
		if msg.Sequence <= cursor || (msg.FromAgentID == agentID && msg.FromNodeID == nodeID) {
			continue
		}
		out = append(out, msg)
		if msg.Sequence > next {
			next = msg.Sequence
		}
		if len(out) >= limit {
			break
		}
	}
	// Only a page returned by next may advance the delivery watermark.
	// A summary invite may already have a cursor beyond all delivered turns.
	if next > cursor && next > previous.DeliveredThrough {
		updated := previous
		updated.ThreadID, updated.NodeID, updated.AgentID = threadID, nodeID, agentID
		updated.DeliveredThrough = next
		updated.UpdatedAt = time.Now().UTC()
		if err := s.saveCursorLocked(cursorKey, updated); err != nil {
			return t, nil, 0, err
		}
	}
	return t, out, next, nil
}

func (s *Store) AckThread(threadID, agentID, nodeID string, sequence int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.data.Threads[threadID]
	if !ok {
		return ErrThreadNotFound
	}
	if t.RemoteReplica {
		return errors.New("remote thread must be acknowledged through its owner")
	}
	if !isThreadParticipant(t, agentID, nodeID) {
		return ErrNotParticipant
	}
	if sequence < 0 || sequence > t.LastSequence {
		return errors.New("invalid thread sequence")
	}
	key := threadID + "\x00" + nodeID + "\x00" + agentID
	cur := s.data.ThreadCursors[key]
	if sequence <= cur.Sequence {
		return nil
	}
	if sequence > cur.DeliveredThrough {
		return errors.New("cannot acknowledge beyond next_sequence returned by chat.next")
	}
	cur.Sequence = sequence
	cur.UpdatedAt = time.Now().UTC()
	return s.saveCursorLocked(key, cur)
}

func (s *Store) saveCursorLocked(key string, cur model.ThreadCursor) error {
	previous, exists := s.data.ThreadCursors[key]
	s.data.ThreadCursors[key] = cur
	if err := s.saveLocked(row{"cursor", key, cur}); err != nil {
		if exists {
			s.data.ThreadCursors[key] = previous
		} else {
			delete(s.data.ThreadCursors, key)
		}
		return err
	}
	return nil
}

func (s *Store) ThreadHistory(threadID string, after int64, limit int) ([]model.ThreadMessage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.data.Threads[threadID]; !ok {
		return nil, ErrThreadNotFound
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	all := s.data.ThreadMessages[threadID]
	out := make([]model.ThreadMessage, 0)
	for _, msg := range all {
		if msg.Sequence > after {
			out = append(out, msg)
		}
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *Store) SetThreadState(threadID, status, summary string) (model.ConversationThread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.data.Threads[threadID]
	if !ok {
		return model.ConversationThread{}, ErrThreadNotFound
	}
	if t.RemoteReplica {
		return model.ConversationThread{}, errors.New("thread state is owned by another node")
	}
	switch status {
	case "active", "paused", "resolved", "cancelled":
	default:
		return model.ConversationThread{}, errors.New("invalid thread status")
	}
	if t.Status == "resolved" || t.Status == "cancelled" {
		return t, ErrThreadClosed
	}
	if t.Status == "paused" && status == "active" || t.Status == "active" && status != "active" || status == "resolved" || status == "cancelled" {
		t.Status = status
	}
	if summary != "" {
		t.Summary = summary
	}
	t.UpdatedAt = time.Now().UTC()
	if status == "resolved" {
		t.ResolvedAt = t.UpdatedAt
	}
	s.data.Threads[threadID] = t
	return t, s.saveLocked(row{"thread", t.ID, t})
}
