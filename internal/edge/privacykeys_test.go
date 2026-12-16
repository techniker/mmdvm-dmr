package edge

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPrivacyKeysMaskedAndKept(t *testing.T) {
	prev := Defaults()
	prev.Dispatch.PrivacyKeys = []PrivacyKey{{ID: 3, Name: "Ops", Key: "0123456789"}}
	masked := maskPrivacyKeys(prev)
	b, _ := json.Marshal(masked.Dispatch.PrivacyKeys)
	if strings.Contains(string(b), "0123456789") || !masked.Dispatch.PrivacyKeys[0].Set {
		t.Fatalf("key leaked or not marked set: %s", b)
	}
	if prev.Dispatch.PrivacyKeys[0].Key != "0123456789" {
		t.Fatal("masking changed the stored config")
	}
	// Saved back from the UI: empty key keeps the stored one, a new one is taken.
	next := prev
	next.Dispatch.PrivacyKeys = []PrivacyKey{{ID: 3, Name: "Ops", Set: true}, {ID: 7, Key: "aa:bb:cc:dd:ee"}}
	keepPrivacyKeys(&prev, &next)
	if next.Dispatch.PrivacyKeys[0].Key != "0123456789" {
		t.Fatal("stored key lost")
	}
	if err := next.Validate(); err != nil {
		t.Fatal(err)
	}
	if k := epKeys(next.Dispatch.PrivacyKeys)[7]; k != [5]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee} {
		t.Fatalf("key 7 parsed as %x", k)
	}
	next.Dispatch.PrivacyKeys = append(next.Dispatch.PrivacyKeys, PrivacyKey{ID: 7, Key: "12"})
	if err := next.Validate(); err == nil || !strings.Contains(err.Error(), "used twice") || !strings.Contains(err.Error(), "10 hex") {
		t.Fatalf("validation: %v", err)
	}
}
