// Package strictjson checks local and published manifests before use.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// Case-folded aliases, duplicate keys and null are ambiguous with Go's default
// decoding. Reject them before decoding the typed document.
func unambiguous(d *json.Decoder, depth int) bool {
	if depth > 12 {
		return false
	}
	t, err := d.Token()
	if err != nil || t == nil {
		return false
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			key, ok := k.(string)
			if e != nil || !ok || seen[key] || key != strings.ToLower(key) {
				return false
			}
			seen[key] = true
			if !unambiguous(d, depth+1) {
				return false
			}
		}
	case json.Delim('['):
		for d.More() {
			if !unambiguous(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}

func Decode(data []byte, dst any) error {
	if !utf8.Valid(data) || !unambiguous(json.NewDecoder(bytes.NewReader(data)), 0) {
		return errors.New("invalid or ambiguous JSON")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid or unknown field in JSON")
	}
	return nil
}
