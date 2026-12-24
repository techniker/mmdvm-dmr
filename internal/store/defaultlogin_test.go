package store

import (
	"testing"
	"time"
)

func TestDefaultLogin(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.DefaultLoginActive() {
		t.Fatal("active before it was created")
	}
	if err := s.EnsureDefaultLogin(); err != nil {
		t.Fatal(err)
	}
	if role, ok := s.CheckPassword("admin", "admin"); !ok || role != "admin" {
		t.Fatal("default login refused")
	}
	sid, _ := s.NewSession("admin", time.Hour)
	if u, ok := s.Session(sid); !ok || !u.MustChangePassword {
		t.Fatal("session must ask for a new password")
	}
	s.Close()

	// The state survives a restart.
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	if !s.DefaultLoginActive() {
		t.Fatal("state lost after reopen")
	}
	if err := s.PutUser("admin", "short", "admin"); err == nil || !s.DefaultLoginActive() {
		t.Fatal("a refused password must not end the setup")
	}
	if err := s.PutUser("admin", "correct horse", "admin"); err != nil {
		t.Fatal(err)
	}
	if u, ok := s.Session(sid); !ok || u.MustChangePassword || s.DefaultLoginActive() {
		t.Fatal("setup not finished by the password change")
	}
	// A later start must not bring the factory password back.
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureDefaultLogin(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.CheckPassword("admin", "admin"); ok || s.DefaultLoginActive() {
		t.Fatal("default login came back")
	}
}

func TestDefaultLoginSkippedWhenProvisioned(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutUser("operator", "correct horse", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureDefaultLogin(); err != nil {
		t.Fatal(err)
	}
	if s.UserCount() != 1 || s.DefaultLoginActive() {
		t.Fatal("default login created next to a provisioned account")
	}
}
