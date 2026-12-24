package sysutil

import (
	"bytes"
	"encoding/json"
)

// MergeJSON applies a partial JSON document to base and decodes the result
// into out, which must point to a zero value. Objects are merged; lists and
// values are replaced. Decoding a document straight into a copy of base would
// write into the lists both share and mix old entries with new ones.
func MergeJSON(base any, patch []byte, out any) error {
	b, err := json.Marshal(base)
	if err != nil {
		return err
	}
	m, err := mergeRaw(b, patch)
	if err != nil {
		return err
	}
	return json.Unmarshal(m, out)
}

func mergeRaw(base, patch json.RawMessage) (json.RawMessage, error) {
	if !isObject(base) || !isObject(patch) {
		return patch, nil
	}
	var b, p map[string]json.RawMessage
	if err := json.Unmarshal(base, &b); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(patch, &p); err != nil {
		return nil, err
	}
	for k, v := range p {
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			continue // not set: keep the stored value
		}
		m, err := mergeRaw(b[k], v)
		if err != nil {
			return nil, err
		}
		b[k] = m
	}
	return json.Marshal(b)
}

func isObject(r json.RawMessage) bool {
	r = bytes.TrimSpace(r)
	return len(r) > 0 && r[0] == '{'
}
