package edge

import (
	"encoding/hex"
	"strings"
)

// parseEPKey parses a 40-bit Enhanced Privacy key (10 hex digits; spaces,
// colons and dashes are ignored).
func parseEPKey(s string) ([5]byte, bool) {
	var k [5]byte
	s = strings.NewReplacer(" ", "", ":", "", "-", "").Replace(strings.TrimSpace(s))
	s = strings.TrimPrefix(strings.ToLower(s), "0x")
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 5 {
		return k, false
	}
	copy(k[:], b)
	return k, true
}

// epKeys returns the configured keys by key ID.
func epKeys(keys []PrivacyKey) map[uint8][5]byte {
	m := map[uint8][5]byte{}
	for _, k := range keys {
		if v, ok := parseEPKey(k.Key); ok && k.ID >= 1 && k.ID <= 255 {
			m[uint8(k.ID)] = v
		}
	}
	return m
}

// maskPrivacyKeys returns the config with the key values removed.
func maskPrivacyKeys(c Config) Config {
	out := make([]PrivacyKey, len(c.Dispatch.PrivacyKeys))
	for i, k := range c.Dispatch.PrivacyKeys {
		out[i] = PrivacyKey{ID: k.ID, Name: k.Name, Set: k.Key != ""}
	}
	c.Dispatch.PrivacyKeys = out
	return c
}

// keepPrivacyKeys fills keys left empty in next (masked on read) from prev.
func keepPrivacyKeys(prev, next *Config) {
	old := map[int]string{}
	for _, k := range prev.Dispatch.PrivacyKeys {
		old[k.ID] = k.Key
	}
	for i := range next.Dispatch.PrivacyKeys {
		k := &next.Dispatch.PrivacyKeys[i]
		if strings.TrimSpace(k.Key) == "" {
			k.Key = old[k.ID]
		}
		k.Set = false
	}
}
