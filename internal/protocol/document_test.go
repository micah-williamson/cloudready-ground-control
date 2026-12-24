package protocol

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"reflect"
	"regexp"
	"testing"
)

// Every message in PROTOCOL.md is one of the examples, so the document can't say something else than the code.
func TestTheDocumentHasTheExamples(t *testing.T) {
	document, err := os.ReadFile("../../PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	var all []any
	for _, file := range []string{"from-server.json", "from-computer.json"} {
		var some []any
		example(t, file, &some)
		all = append(all, some...)
	}
	var setup map[string]map[string]any
	example(t, "setup.json", &setup)
	for _, one := range setup {
		for _, value := range one {
			all = append(all, value)
		}
	}

	shown := map[any]bool{}
	for _, block := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllSubmatch(document, -1) {
		var value map[string]any
		if err := json.Unmarshal(jsontext.Value(block[1]), &value); err != nil {
			t.Errorf("%v\n%s", err, block[1])
			continue
		}
		found := false
		for _, one := range all {
			found = found || reflect.DeepEqual(one, any(value))
		}
		if !found {
			t.Errorf("not in the examples:\n%s", block[1])
		}
		if kind, ok := value["type"]; ok {
			shown[kind] = true
		}
	}
	for _, m := range []Message{Connected{}, Start{}, Key{}, Name{}, Stop{}, Interrupt{}, Notify{}, End{}, Answer{}, Choose{}, Hello{}, Agent{}, AskPerson{}, Needs{}, Withdraw{}, NewKey{}, Wake{}, Terminals{}, Blocked{}, Ended{}, Alive{}} {
		if !shown[m.kind()] {
			t.Errorf("the document has no example of %q", m.kind())
		}
	}
}
