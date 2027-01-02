package policy

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestResolve(t *testing.T) {
	data, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name    string
		Sources Sources
		Want    json.RawMessage
		Ignored []string
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatal("invalid cases", err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			want := Defaults()
			if err := json.Unmarshal(tc.Want, &want); err != nil {
				t.Fatal(err)
			}
			got, ignored := Resolve(tc.Sources)
			if !reflect.DeepEqual(got, want) || !slices.Equal(ignored, tc.Ignored) {
				t.Fatalf("got %+v ignored %v, want %+v ignored %v", got, ignored, want, tc.Ignored)
			}
		})
	}
}
