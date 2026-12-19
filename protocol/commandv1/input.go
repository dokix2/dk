package commandv1

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"unicode/utf8"
)

var inputKey = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ValidInput is shared by the publisher, installed commands and job declarations.
// The handler owns the semantics of individual object fields.
func ValidInput(data []byte) bool {
	if len(data) > InputLimit {
		return false
	}
	data = bytes.TrimSpace(data)
	return len(data) > 0 && data[0] == '{' && validJSON(data, true)
}

func ValidOutput(data []byte) bool { return len(data) <= OutputLimit && validJSON(data, false) }

func validJSON(data []byte, input bool) bool {
	if !utf8.Valid(data) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if !unique(d, 0, input) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

func unique(d *json.Decoder, depth int, input bool) bool {
	if depth > 32 || input && depth > 10 {
		return false
	}
	value, err := d.Token()
	if err != nil || input && value == nil {
		return false
	}
	delim, ok := value.(json.Delim)
	if !ok {
		return true
	}
	if delim != '{' && delim != '[' {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		if delim == '{' {
			key, e := d.Token()
			s, ok := key.(string)
			if e != nil || !ok || seen[s] || input && !inputKey.MatchString(s) {
				return false
			}
			seen[s] = true
		}
		if !unique(d, depth+1, input) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}
