package saga

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestStringList_acceptsArrayAndStringForms(t *testing.T) {
	cases := []struct {
		name, in string
		want     []string
	}{
		{"array", `["a", " b ", ""]`, []string{"a", "b"}},
		{"comma string", `"a, b ,c"`, []string{"a", "b", "c"}},
		{"newline string", `"a\nb"`, []string{"a", "b"}},
		{"array encoded as string", `"[\"a\", \"b, c\"]"`, []string{"a", "b, c"}},
		{"empty string", `""`, []string{}},
		{"null", `null`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got StringList
			if err := json.Unmarshal([]byte(c.in), &got); err != nil {
				t.Fatalf("unmarshal %s: %v", c.in, err)
			}
			if c.want == nil {
				if got != nil {
					t.Errorf("got %#v, want nil", got)
				}
				return
			}
			if !reflect.DeepEqual([]string(got), c.want) {
				t.Errorf("got %#v, want %#v", got, c.want)
			}
		})
	}
}

func TestStringList_rejectsOtherTypes(t *testing.T) {
	var got StringList
	if err := json.Unmarshal([]byte(`42`), &got); err == nil {
		t.Errorf("number accepted: %#v", got)
	}
}

// The field-data failure: topic_write with synonyms as a plain string.
func TestTopicWriteArgs_synonymsAsString(t *testing.T) {
	var args TopicWriteArgs
	raw := `{"name":"n","body":"b","synonyms":"mqtt broker, mtls 8883"}`
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if want := []string{"mqtt broker", "mtls 8883"}; !reflect.DeepEqual([]string(args.Synonyms), want) {
		t.Errorf("synonyms = %#v, want %#v", args.Synonyms, want)
	}
}
