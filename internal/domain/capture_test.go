package domain

import (
	"encoding/json"
	"os"
	"testing"
)

func TestCapture(t *testing.T) {
	raw, err := os.ReadFile("testdata/capture.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Today, Now string
		Cases      [][2]json.RawMessage
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		var text string
		var want Captured
		if err := json.Unmarshal(c[0], &text); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(c[1], &want); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(Capture(text, f.Today, f.Now))
		exp, _ := json.Marshal(want)
		if string(got) != string(exp) {
			t.Errorf("%s\n got %s\nwant %s", text, got, exp)
		}
	}
}
