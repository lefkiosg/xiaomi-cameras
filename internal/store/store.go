// Package store persists settings and the encrypted Xiaomi session.
package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Session struct {
	UserID string `json:"user_id"`
	Token  string `json:"token"`
}

type Dir string

func (d Dir) Path(name ...string) string {
	return filepath.Join(append([]string{string(d)}, name...)...)
}

func (d Dir) SaveSession(s Session) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if b, err = seal(b); err != nil {
		return err
	}
	return WriteFile(d.Path("session.bin"), b)
}

func (d Dir) LoadSession() (s Session, err error) {
	b, err := os.ReadFile(d.Path("session.bin"))
	if err != nil {
		return s, err
	}
	if b, err = unseal(b); err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

func (d Dir) ClearSession() error {
	err := os.Remove(d.Path("session.bin"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (d Dir) LoadJSON(name string, v any) error {
	b, err := os.ReadFile(d.Path(name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (d Dir) SaveJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(d.Path(name), b)
}

// WriteFile replaces a file atomically.
func WriteFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync() // or a power cut could leave an empty file behind
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
