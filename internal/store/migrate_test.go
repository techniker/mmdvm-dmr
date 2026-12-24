package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// A database of an earlier version gains the new column and keeps its radios.
func TestOpenAddsInhibitedColumn(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "dispatch.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE subscribers (id INTEGER PRIMARY KEY, callsign TEXT, name TEXT, unit TEXT, notes TEXT,
		vendor TEXT, online INTEGER DEFAULT 0, last_seen INTEGER, last_channel TEXT, pos_json TEXT, battery_json TEXT);
		INSERT INTO subscribers(id,name) VALUES(1001,'Alpha')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for i := 0; i < 2; i++ { // the second time the column exists
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		sub, ok := s.Subscriber(1001)
		if !ok || sub.Name != "Alpha" || sub.Inhibited != (i == 1) {
			t.Fatalf("open %d: %+v", i, sub)
		}
		s.SetInhibited(1001, true)
		s.Close()
	}
}
