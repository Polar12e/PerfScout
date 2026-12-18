package decode

import (
	"encoding/json"
	"os"
	"testing"
)

// The host sets this once at link time for calibration controls.
var mode = "base"

type record struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func decode(data []byte, dst any) error {
	switch mode {
	case "wrong":
		// Intentionally leave the target untouched.
		return nil
	case "slow":
		// Extra validation deliberately adds work without changing valid output.
		if !json.Valid(data) {
			return &json.SyntaxError{}
		}
	}
	return json.Unmarshal(data, dst)
}

func input(t testing.TB) []byte {
	t.Helper()
	data, err := os.ReadFile("input.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEquivalent(t *testing.T) {
	data := input(t)
	if len(data) > 1 && data[1] != '{' {
		checkTuple(t, data)
		return
	}
	want := []record{{9007199254740993, "alpha"}, {42, "北京"}}
	for round := 0; round < 2; round++ {
		var got []record
		if err := decode(data, &got); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Fatalf("round %d: got %d records, want %d", round, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("record %d: got %+v, want %+v", i, got[i], want[i])
			}
		}
	}
}

func BenchmarkDecode(b *testing.B) {
	data := input(b)
	b.ReportAllocs()
	if len(data) > 1 && data[1] != '{' {
		benchTuple(b, data)
		return
	}
	for b.Loop() {
		var dst []record
		if err := decode(data, &dst); err != nil {
			b.Fatal(err)
		}
	}
}
