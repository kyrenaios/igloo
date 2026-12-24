// Package store keeps chats, messages and sync state in a local SQLite file.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"

	_ "modernc.org/sqlite"

	"igloo/internal/model"
)

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS chats (id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS messages (
	chat TEXT NOT NULL, id TEXT NOT NULL, ts INTEGER NOT NULL, body TEXT NOT NULL, data TEXT NOT NULL,
	PRIMARY KEY (chat, id)
);
CREATE INDEX IF NOT EXISTS messages_by_time ON messages (chat, ts);
CREATE TABLE IF NOT EXISTS kv (k TEXT PRIMARY KEY, v BLOB NOT NULL);
`

// Open opens the database at path; ":memory:" keeps everything in memory.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
		if err = os.Chmod(path, 0o600); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;" + schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func scanJSON[T any](rows *sql.Rows, err error) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var data string
		var v T
		if err = rows.Scan(&data); err != nil {
			return nil, err
		} else if err = json.Unmarshal([]byte(data), &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) Chats() ([]model.Chat, error) {
	return scanJSON[model.Chat](s.db.Query("SELECT data FROM chats"))
}

func (s *Store) PutChat(c model.Chat) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT OR REPLACE INTO chats (id, data) VALUES (?, ?)", c.ID, string(data))
	return err
}

func (s *Store) DeleteChat(id string) error {
	if err := s.ClearMessages(id); err != nil {
		return err
	}
	_, err := s.db.Exec("DELETE FROM chats WHERE id = ?", id)
	return err
}

// Messages returns the stored messages of a chat, oldest first.
func (s *Store) Messages(chat string) ([]model.Message, error) {
	return scanJSON[model.Message](s.db.Query("SELECT data FROM messages WHERE chat = ? ORDER BY ts, id", chat))
}

func (s *Store) PutMessages(msgs ...model.Message) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range msgs {
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT OR REPLACE INTO messages (chat, id, ts, body, data) VALUES (?, ?, ?, ?, ?)",
			m.ChatID, m.ID, m.Time.UnixMilli(), m.Text, string(data))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteMessage(chat, id string) error {
	_, err := s.db.Exec("DELETE FROM messages WHERE chat = ? AND id = ?", chat, id)
	return err
}

func (s *Store) ClearMessages(chat string) error {
	_, err := s.db.Exec("DELETE FROM messages WHERE chat = ?", chat)
	return err
}

// Search finds stored messages containing the text, newest first.
func (s *Store) Search(text string, limit int) ([]model.Message, error) {
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
	return scanJSON[model.Message](s.db.Query(
		`SELECT data FROM messages WHERE body LIKE ? ESCAPE '\' ORDER BY ts DESC LIMIT ?`, "%"+esc+"%", limit))
}

// Get returns nil if the key isn't stored.
func (s *Store) Get(key string) ([]byte, error) {
	var v []byte
	err := s.db.QueryRow("SELECT v FROM kv WHERE k = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (s *Store) Put(key string, v []byte) error {
	_, err := s.db.Exec("INSERT OR REPLACE INTO kv (k, v) VALUES (?, ?)", key, v)
	return err
}

func (s *Store) Delete(key string) error {
	_, err := s.db.Exec("DELETE FROM kv WHERE k = ?", key)
	return err
}

// Reset forgets everything, for switching to another account.
func (s *Store) Reset() error {
	_, err := s.db.Exec("DELETE FROM messages; DELETE FROM chats; DELETE FROM kv")
	return err
}
