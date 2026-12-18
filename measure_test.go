package main

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	row := "BenchmarkDecode    12500  830.5 ns/op  256 B/op  0 allocs/op\n"
	if m, err := parse("cpu: example\n" + row + "PASS\n"); err != nil || m != (metrics{830.5, 256, 0}) {
		t.Fatalf("got %+v, %v", m, err)
	}
	for _, bad := range []string{"PASS", row + row, "BenchmarkDecode 1", strings.Replace(row, "ns/op", "ms/op", 1), strings.Replace(row, "830.5", "NaN", 1), strings.Replace(row, "12500", "0", 1)} {
		if _, err := parse(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestMedian(t *testing.T) {
	got := median([]metrics{{9000, 5, 1}, {100, 9, 0}, {120, 1, 3}})
	if *got != (metrics{120, 5, 1}) {
		t.Fatal(got)
	}
}
