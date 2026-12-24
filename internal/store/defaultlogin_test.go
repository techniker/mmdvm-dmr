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
	other, _ := s.NewSession("admin", time.Hour)
	if err := s.SetFirstPassword("correct horse", sid); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Session(other); ok {
		t.Fatal("other factory session survived the password change")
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

// A device that already booted with the factory login and is provisioned with
// another admin name later must not keep admin/admin.
func TestProvisionedAdminReplacesDefaultLogin(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	if err := s.EnsureDefaultLogin(); err != nil {
		t.Fatal(err)
	}
	sid, _, ok, err := s.Login("admin", "admin", time.Hour)
	if err != nil || !ok {
		t.Fatal("default login refused", err)
	}
	if err := s.PutUser("viewer", "correct horse", "viewer"); err != nil || !s.DefaultLoginActive() {
		t.Fatal("a viewer must not end the setup", err)
	}
	if err := s.PutUser("operator", "correct horse", "admin"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureDefaultLogin(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.CheckPassword("admin", "admin"); ok || s.DefaultLoginActive() {
		t.Fatal("factory account still usable")
	}
	if _, ok := s.Session(sid); ok {
		t.Fatal("factory session still valid")
	}
	if _, ok := s.CheckPassword("operator", "correct horse"); !ok {
		t.Fatal("provisioned admin refused")
	}
}

func TestProvisionedPasswordEndsFactorySessions(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.EnsureDefaultLogin(); err != nil {
		t.Fatal(err)
	}
	sid, _ := s.NewSession("admin", time.Hour)
	// A login whose password check finished just before the change.
	hash, _, ok := s.verify("admin", "admin")
	if !ok {
		t.Fatal("default login refused")
	}
	if err := s.PutUser("admin", "correct horse", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Session(sid); ok {
		t.Fatal("factory session became a full admin session")
	}
	if _, ok, err := s.sessionFor("admin", hash, time.Hour); ok || err != nil {
		t.Fatal("session created for a replaced password", err)
	}
}

// 0.1.39 could leave the factory account next to a provisioned admin; opening
// the database must repair that.
func TestStaleFactoryLoginRemovedOnOpen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	if err := s.EnsureDefaultLogin(); err != nil {
		t.Fatal(err)
	}
	sid, _ := s.NewSession("admin", time.Hour)
	if _, err := s.db.Exec(`INSERT INTO users(username,hash,role) VALUES('operator','x','admin')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.CheckPassword("admin", "admin"); ok || s.DefaultLoginActive() || s.UserCount() != 1 {
		t.Fatal("stale factory account kept")
	}
	if _, ok := s.Session(sid); ok {
		t.Fatal("stale factory session kept")
	}
}

func TestPasswordChangeEndsSessions(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutUser("operator", "correct horse", "dispatcher"); err != nil {
		t.Fatal(err)
	}
	mine, _ := s.NewSession("operator", time.Hour)
	other, _ := s.NewSession("operator", time.Hour)
	if err := s.PutUser("operator", "", "viewer"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Session(other); !ok {
		t.Fatal("a role change must not sign out")
	}
	if err := s.PutUserKeep("operator", "another horse", "viewer", mine); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Session(mine); !ok {
		t.Fatal("own session lost")
	}
	if _, ok := s.Session(other); ok {
		t.Fatal("other session kept after a password change")
	}
}
