package edge

import (
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
)

func configNode(t *testing.T) *Node {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := engine.New(engine.Config{}, st, vocoder.NewPool(nil, 1, nil), log)
	t.Cleanup(func() { e.Close(); st.Close() })
	return New(filepath.Join(t.TempDir(), "config.json"), t.TempDir(), "test", e, Defaults(), log, nil, func() {})
}

// A saved list replaces the old one: nothing of the old entries remains, and
// the configuration in use is not changed behind its back.
func TestPutConfigReplacesLists(t *testing.T) {
	n := configNode(t)
	if err := n.SetTalkgroups([]model.Talkgroup{{ID: 9, Name: "Local", Slot: 1}, {ID: 100, Name: "Ops", Slot: 2}}); err != nil {
		t.Fatal(err)
	}
	before := n.cfg
	if err := n.SetTalkgroups([]model.Talkgroup{{ID: 5, Name: "New"}, {ID: 9, Name: "Local"}}); err != nil {
		t.Fatal(err)
	}
	if got := n.Talkgroups(); len(got) != 2 || got[0] != (model.Talkgroup{ID: 5, Name: "New"}) || got[1] != (model.Talkgroup{ID: 9, Name: "Local"}) {
		t.Errorf("talkgroups %+v", got)
	}
	if before.Dispatch.Talkgroups[0].ID != 9 {
		t.Errorf("previous configuration changed: %+v", before.Dispatch.Talkgroups)
	}
}

// Sections and fields that are not sent stay as they are.
func TestPutConfigMerges(t *testing.T) {
	n := configNode(t)
	if err := n.SetTalkgroups([]model.Talkgroup{{ID: 9, Name: "Local"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := n.PutConfig(json.RawMessage(`{"announce":{"voice":"x"},"dispatch":{"hangTimeMs":1234}}`)); err != nil {
		t.Fatal(err)
	}
	c := n.cfg
	if len(c.Dispatch.Talkgroups) != 1 || c.Dispatch.HangTimeMs != 1234 || c.Dispatch.PTTTimeoutSec != 120 || c.Announce.Voice != "x" || c.Announce.ID.Text == "" {
		t.Errorf("%+v %+v", c.Dispatch, c.Announce)
	}
}
