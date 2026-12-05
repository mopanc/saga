package saga

import (
	"encoding/json"
	"strings"
)

// StringList is a []string that also accepts a single JSON string when
// decoded. Agents calling topic_write often send `synonyms` as one string, as
// "a, b, c" or as a JSON-encoded array ("[\"a\",\"b\"]"). Field data
// (2026-12) showed this was the most common topic_write failure, 43 of 96
// errors, each one losing the note the agent meant to save.
//
// Accepted forms:
//
//	["a", "b"]        a JSON array (the schema's form)
//	"[\"a\",\"b\"]"   a JSON array encoded as a string
//	"a, b\nc"         one string, split on commas and newlines
//
// Items are trimmed and empty items dropped.
type StringList []string

func (l *StringList) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil // encoding/json convention: null leaves the value as is
	}
	var arr []string
	if err := json.Unmarshal(data, &arr); err == nil {
		*l = cleanList(arr)
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		// Neither an array nor a string: report it as the array error the
		// schema describes.
		return json.Unmarshal(data, &arr)
	}
	if trimmed := strings.TrimSpace(s); strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
			*l = cleanList(arr)
			return nil
		}
	}
	*l = cleanList(strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }))
	return nil
}

func cleanList(in []string) StringList {
	out := make(StringList, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
