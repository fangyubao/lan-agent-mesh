package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/model"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

type row struct {
	kind, key string
	value     any
}

func (s *Store) Close() error { return s.db.Close() }

// Open accepts the old JSON path. Import only on first initialization;
// version and records commit together. A legacy file is never overwritten.
func Open(legacy string) (*Store, error) {
	dir := filepath.Dir(legacy)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "mesh.sqlite")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err = s.initialize(legacy); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) initialize(legacy string) error {
	if _, err := s.db.Exec(`PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS records(kind TEXT NOT NULL,k TEXT NOT NULL,body BLOB NOT NULL, PRIMARY KEY(kind,k));
 CREATE TABLE IF NOT EXISTS tasks(id TEXT PRIMARY KEY,owner_agent TEXT NOT NULL,target_node TEXT NOT NULL,target_agent TEXT NOT NULL,body BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS tasks_owner ON tasks(owner_agent);
 CREATE INDEX IF NOT EXISTS tasks_target ON tasks(target_node,target_agent);
 CREATE TABLE IF NOT EXISTS events(seq INTEGER PRIMARY KEY AUTOINCREMENT,kind TEXT NOT NULL,object_id TEXT NOT NULL,agent TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS events_agent ON events(agent,seq);`); err != nil {
		return err
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 1 {
		return fmt.Errorf("newer mesh database schema %d", version)
	}
	if version == 0 {
		var old state
		b, err := os.ReadFile(legacy)
		if err == nil {
			if err = json.Unmarshal(b, &old); err != nil {
				return fmt.Errorf("import %s: %w", legacy, err)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		var changes []row
		for id, x := range old.Agents {
			changes = append(changes, row{"agent", id, x})
		}
		for _, x := range old.Messages {
			changes = append(changes, row{"message", x.ID, x})
		}
		for id, x := range old.Transfers {
			changes = append(changes, row{"transfer", id, x})
		}
		for id, x := range old.Contexts {
			changes = append(changes, row{"context", id, x})
		}
		for id, x := range old.Threads {
			changes = append(changes, row{"thread", id, x})
		}
		for _, turns := range old.ThreadMessages {
			for _, x := range turns {
				changes = append(changes, turnRow(x))
			}
		}
		for id, x := range old.ThreadCursors {
			changes = append(changes, row{"cursor", id, x})
		}
		if err = s.commit(changes, true); err != nil {
			return err
		}
	}
	return s.reload()
}

func turnRow(m model.ThreadMessage) row {
	return row{"turn", m.ThreadID + "/" + strconv.FormatInt(m.Sequence, 10), m}
}

func (s *Store) reload() error {
	d := state{Agents: map[string]model.Agent{}, Messages: []model.Message{}, Transfers: map[string]model.Transfer{}, Contexts: map[string]model.ContextRecord{}, Threads: map[string]model.ConversationThread{}, ThreadMessages: map[string][]model.ThreadMessage{}, ThreadCursors: map[string]model.ThreadCursor{}}
	rows, err := s.db.Query("SELECT kind,k,body FROM records ORDER BY rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, k string
		var b []byte
		if err := rows.Scan(&kind, &k, &b); err != nil {
			return err
		}
		switch kind {
		case "agent":
			err = decodeRecord(b, k, d.Agents)
		case "message":
			var m model.Message
			err = json.Unmarshal(b, &m)
			d.Messages = append(d.Messages, m)
		case "transfer":
			err = decodeRecord(b, k, d.Transfers)
		case "context":
			err = decodeRecord(b, k, d.Contexts)
		case "thread":
			err = decodeRecord(b, k, d.Threads)
		case "turn":
			var m model.ThreadMessage
			err = json.Unmarshal(b, &m)
			d.ThreadMessages[m.ThreadID] = append(d.ThreadMessages[m.ThreadID], m)
		case "cursor":
			err = decodeRecord(b, k, d.ThreadCursors)
		default:
			return errors.New("unknown record type")
		}
		if err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	s.data = d
	return nil
}
func decodeRecord[T any](b []byte, k string, dst map[string]T) error {
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	dst[k] = v
	return nil
}
func (s *Store) saveLocked(changes ...row) error {
	if err := s.commit(changes, false); err != nil {
		return errors.Join(err, s.reload())
	}
	return nil
}
func (s *Store) commit(changes []row, initial bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range changes {
		if c.value == nil {
			if _, err = tx.Exec("DELETE FROM records WHERE kind=? AND k=?", c.kind, c.key); err != nil {
				return err
			}
			continue
		}
		b, err := json.Marshal(c.value)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO records(kind,k,body) VALUES(?,?,?) ON CONFLICT(kind,k) DO UPDATE SET body=excluded.body", c.kind, c.key, b); err != nil {
			return err
		}
		if !initial {
			var kind, id, agent string
			switch x := c.value.(type) {
			case model.Message:
				kind, id, agent = "message.changed", x.ID, x.ToAgentID
			case model.ConversationThread:
				kind, id = "thread.changed", x.ID
			case model.Transfer:
				kind, id = "transfer.changed", x.ID
			case model.ContextRecord:
				kind, id = "context.changed", x.ID
			}
			if kind != "" {
				if err := recordEvent(tx, kind, id, agent); err != nil {
					return err
				}
			}
		}
	}
	if initial {
		if _, err = tx.Exec("PRAGMA user_version=1"); err != nil {
			return err
		}
	}
	return tx.Commit()
}
