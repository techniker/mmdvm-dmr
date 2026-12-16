package store

import (
	"testing"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/model"
)

func TestStoreBasics(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutUser("admin", "short", "admin"); err == nil {
		t.Fatal("short password accepted")
	}
	if err := s.PutUser("admin", "correct horse", "admin"); err != nil {
		t.Fatal(err)
	}
	if r, ok := s.CheckPassword("admin", "correct horse"); !ok || r != "admin" {
		t.Fatal("login failed")
	}
	if _, ok := s.CheckPassword("admin", "nope"); ok {
		t.Fatal("bad password accepted")
	}
	sid, _ := s.NewSession("admin", time.Hour)
	if u, ok := s.Session(sid); !ok || u.Role != "admin" {
		t.Fatal("session")
	}
	now := time.Now().UTC()
	c := &model.Call{ID: NewID(), Channel: "edge:2", Slot: 2, Src: 2620001, Dst: 262, Type: "group", Start: now, Origin: "rf", Tags: []string{"fire"}}
	if err := s.SaveCall(c); err != nil {
		t.Fatal(err)
	}
	end := now.Add(3 * time.Second)
	c.End, c.DurationMs, c.Frames, c.AudioPath = &end, 3000, 50, "x.ambe"
	if err := s.SaveCall(c); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCallMeta(c.ID, []string{"fire", "drill"}, "note"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Calls(CallQuery{Tag: "drill"})
	if err != nil || len(list) != 1 || !list[0].HasAudio || list[0].Notes != "note" || list[0].DurationMs != 3000 {
		t.Fatalf("calls %+v %v", list, err)
	}
	if l, _ := s.Calls(CallQuery{Text: "262"}); len(l) != 1 {
		t.Fatal("text search")
	}
	s.AddPosition(model.Position{ID: 2620001, TS: now, Lat: 50.1, Lon: 8.6, Source: "lrrp"})
	sub, ok := s.Subscriber(2620001)
	if !ok || sub.Position == nil || sub.Position.Lat != 50.1 {
		t.Fatalf("subscriber %+v", sub)
	}
	s.SaveMessage(model.Message{ID: "m1", Direction: "out", Src: 1, Dst: 2620001, Text: "hi", State: "queued", TS: now})
	ms, _ := s.Messages(2620001, nil, 10)
	if len(ms) != 1 || ms[0].Text != "hi" {
		t.Fatalf("messages %+v", ms)
	}
	var cfg map[string]any
	if ok, _ := s.GetJSON("config", &cfg); ok {
		t.Fatal("unexpected config")
	}
	_ = s.PutJSON("config", map[string]any{"a": 1})
	if ok, _ := s.GetJSON("config", &cfg); !ok || cfg["a"].(float64) != 1 {
		t.Fatal("kv")
	}
}
