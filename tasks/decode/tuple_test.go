package decode

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func tuple(t testing.TB) ([]any, bool) {
	t.Helper()
	raw, err := os.ReadFile("workload.json")
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Fields int
		Reuse  bool
	}
	if err = json.Unmarshal(raw, &w); err != nil || w.Fields < 1 || w.Fields > 6 {
		t.Fatalf("invalid workload: %s", raw)
	}
	values := []any{"example", uint64(1844674407370955161), int32(42), 1234.567, true, []string{"a", "b", "c"}}
	return values[:w.Fields], w.Reuse
}

func pointers(values []any) []any {
	dst := make([]any, len(values))
	for i, v := range values {
		dst[i] = reflect.New(reflect.TypeOf(v)).Interface()
	}
	return dst
}

func checkTuple(t *testing.T, data []byte) {
	want, reuse := tuple(t)
	dst := pointers(want)
	for round := 0; round < 2; round++ {
		if !reuse {
			dst = pointers(want)
		}
		before := append([]any(nil), dst...)
		if err := decode(data, &dst); err != nil {
			t.Fatal(err)
		}
		if len(dst) != len(want) {
			t.Fatalf("got %d fields, want %d", len(dst), len(want))
		}
		for i, v := range want {
			if dst[i] != before[i] || !reflect.DeepEqual(reflect.ValueOf(dst[i]).Elem().Interface(), v) {
				t.Fatalf("round %d field %d: unexpected value or pointer (%T)", round, i, dst[i])
			}
		}
	}
}

func benchTuple(b *testing.B, data []byte) {
	values, reuse := tuple(b)
	dst := pointers(values)
	for b.Loop() {
		if !reuse {
			dst = pointers(values)
		}
		if err := decode(data, &dst); err != nil {
			b.Fatal(err)
		}
	}
}
