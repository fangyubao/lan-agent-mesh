package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type Task struct {
	ID         string    `json:"id"`
	OwnerNode  string    `json:"owner_node_id"`
	Owner      string    `json:"owner_agent_id"`
	TargetNode string    `json:"target_node_id"`
	Target     string    `json:"target_agent_id"`
	Capability string    `json:"capability,omitempty"`
	Input      string    `json:"input"`
	State      string    `json:"state"`
	Result     string    `json:"result,omitempty"`
	Progress   string    `json:"progress,omitempty"`
	Attempt    int       `json:"attempt"`
	LeaseUntil int64     `json:"lease_until,omitempty"`
	Created    time.Time `json:"created_at"`
	Updated    time.Time `json:"updated_at"`
}

type Action struct {
	Agent    string `json:"agent_id"`
	State    string `json:"state,omitempty"`
	Attempt  int    `json:"attempt,omitempty"`
	Progress string `json:"progress,omitempty"`
	Result   string `json:"result,omitempty"`
}

var ErrDenied = errors.New("task is not assigned to this participant")
var ErrConflict = errors.New("task state or attempt conflict")

func (t *Task) refresh() {
	if t.State == "running" && t.LeaseUntil <= time.Now().Unix() {
		t.State = "queued"
		t.LeaseUntil = 0
		t.Progress = ""
	}
}
func (t Task) visible(node, agent string) bool {
	return (t.OwnerNode == node && t.Owner == agent) || (t.TargetNode == node && t.Target == agent)
}

func (s *Store) Tasks(node, agent, state string, assigned bool) ([]Task, error) {
	rows, err := s.db.Query("SELECT body FROM tasks WHERE owner_agent=? OR (target_node=? AND target_agent=?) ORDER BY rowid", agent, node, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		var t Task
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, err
		}
		t.refresh()
		if !t.visible(node, agent) || (assigned && (t.TargetNode != node || t.Target != agent)) || (state != "" && t.State != state) {
			continue
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func readTask(q interface{ QueryRow(string, ...any) *sql.Row }, id string) (Task, error) {
	var b []byte
	var t Task
	if err := q.QueryRow("SELECT body FROM tasks WHERE id=?", id).Scan(&b); err != nil {
		return t, err
	}
	if err := json.Unmarshal(b, &t); err != nil {
		return t, err
	}
	t.refresh()
	return t, nil
}
func (s *Store) Task(id, node, agent string) (Task, error) {
	t, err := readTask(s.db, id)
	if err == nil && !t.visible(node, agent) {
		return Task{}, ErrDenied
	}
	return t, err
}

func persistTask(tx *sql.Tx, t Task) (Task, error) {
	t.Updated = time.Now().UTC()
	b, err := json.Marshal(t)
	if err != nil {
		return Task{}, err
	}
	_, err = tx.Exec("INSERT INTO tasks(id,owner_agent,target_node,target_agent,body) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", t.ID, t.Owner, t.TargetNode, t.Target, b)
	if err != nil {
		return Task{}, err
	}
	if err = recordEvent(tx, "task."+t.State, t.ID, t.Owner); err != nil {
		return Task{}, err
	}
	if t.TargetNode == t.OwnerNode && t.Target != t.Owner {
		if err = recordEvent(tx, "task."+t.State, t.ID, t.Target); err != nil {
			return Task{}, err
		}
	}
	return t, tx.Commit()
}

func (s *Store) CreateTask(t Task) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	prev, err := readTask(tx, t.ID)
	if err == nil {
		if prev.Owner != t.Owner || prev.Target != t.Target || prev.TargetNode != t.TargetNode || prev.Input != t.Input || prev.Capability != t.Capability {
			return Task{}, ErrConflict
		}
		return prev, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, err
	}
	t.Created = time.Now().UTC()
	t.State = "queued"
	return persistTask(tx, t)
}

// The requester owns the only writable copy. A stale worker cannot finish
// another worker's attempt after a lease expires.
func (s *Store) Act(id, node, op string, a Action) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := readTask(tx, id)
	if err != nil {
		return Task{}, err
	}
	if op == "cancel" {
		if t.OwnerNode != node || a.Agent != t.Owner {
			return Task{}, ErrDenied
		}
		if t.State == "cancelled" {
			return t, nil
		}
		if t.State != "queued" && t.State != "running" {
			return Task{}, ErrConflict
		}
		t.State = "cancelled"
		t.LeaseUntil = 0
	} else {
		if node != t.TargetNode || a.Agent != t.Target {
			return Task{}, ErrDenied
		}
		switch op {
		case "claim":
			if t.State != "queued" {
				return Task{}, ErrConflict
			}
			t.Attempt++
			t.State = "running"
			t.LeaseUntil = time.Now().Unix() + 120
		case "update":
			if t.Attempt != a.Attempt || a.Attempt < 1 {
				return Task{}, ErrConflict
			}
			if t.State != "running" {
				if (t.State == "completed" || t.State == "failed") && a.State == t.State && a.Result == t.Result {
					return t, nil
				}
				return Task{}, ErrConflict
			}
			switch a.State {
			case "running":
				t.LeaseUntil = time.Now().Unix() + 120
			case "completed", "failed":
				t.LeaseUntil = 0
				t.Result = a.Result
			default:
				return Task{}, ErrConflict
			}
			t.State = a.State
			if a.Progress != "" {
				t.Progress = a.Progress
			}
		default:
			return Task{}, ErrConflict
		}
	}
	return persistTask(tx, t)
}

type Event struct {
	ID     int64  `json:"id"`
	Kind   string `json:"kind"`
	Object string `json:"object_id"`
	Agent  string `json:"agent_id,omitempty"`
}

func recordEvent(tx *sql.Tx, kind, id, agent string) error {
	res, err := tx.Exec("INSERT INTO events(kind,object_id,agent) VALUES(?,?,?)", kind, id, agent)
	if err != nil {
		return err
	}
	seq, err := res.LastInsertId()
	if err == nil && seq%256 == 0 {
		_, err = tx.Exec("DELETE FROM events WHERE seq<=?", seq-10000)
	}
	return err
}
func (s *Store) Events(after int64, agent string) ([]Event, error) {
	rows, err := s.db.Query("SELECT seq,kind,object_id,agent FROM events WHERE seq>? AND (agent='' OR agent=? OR ?='') ORDER BY seq LIMIT 100", after, agent, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Kind, &e.Object, &e.Agent); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
