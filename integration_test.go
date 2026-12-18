//go:build integration

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPipeline(t *testing.T) {
	for _, tc := range []struct{ pair, status string }{
		{"aa", "measured"}, {"slow", "measured"}, {"wrong", "semantic_mismatch"}, {"jsonv2", "measured"}, {"missing-go", "environment_error"},
	} {
		t.Run(tc.pair, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "run")
			pair := tc.pair
			if pair == "missing-go" {
				pair = "aa"
				t.Setenv("PATH", t.TempDir())
			}
			err := run(pair, dir)
			if (err == nil) != (tc.status == "measured") {
				t.Fatalf("unexpected error: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "result.json"))
			if err != nil {
				t.Fatal(err)
			}
			var r report
			if err = json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			if r.Status != tc.status {
				t.Fatal(r.Status, r.Error)
			}
			if r.Status == "measured" {
				var order string
				for _, s := range r.Samples {
					order += s.Side
				}
				if order != "ABBAAB" || r.Ratio <= 0 || r.A == nil || r.B == nil {
					t.Fatalf("invalid report: %+v", r)
				}
			} else if len(r.Samples) != 0 || r.Ratio != 0 {
				t.Fatal("measured failed fixture")
			}
			if run(pair, dir) == nil {
				t.Fatal("reused evidence directory")
			}
		})
	}
}

func TestPipelineLifecycle(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "run")
	taskPath := filepath.Join(root, "task.json")
	if err := save(root, "task.json", task{Pair: "aa", Probes: 2, Seconds: 120}); err != nil {
		t.Fatal(err)
	}
	call := func(op, raw string, args ...string) error {
		return dispatch(op, args, strings.NewReader(raw))
	}
	if err := call("start", "", "--task", taskPath, "--out", dir); err != nil {
		t.Fatal(err)
	}
	if err := call("probe", "{}", "--run", dir); err == nil {
		t.Fatal("invalid probe")
	}
	if err := call("probe", `{"fields":6,"reuse":true}`, "--run", dir); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- call("submit", "", "--run", dir, "--id", "c002") }()
	}
	a, b := <-done, <-done
	if (a == nil) == (b == nil) {
		t.Fatalf("expected one concurrent submission: %v, %v", a, b)
	}
	if err := call("verify", "", "--run", dir); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(root, "detached")
	if err := os.Rename(filepath.Join(dir, "bundle"), bundle); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	replay := filepath.Join(root, "replay")
	if err := call("replay", "", "--bundle", bundle, "--out", replay); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{bundle, replay} {
		var r report
		if err := read(path, "result.json", &r); err != nil {
			t.Fatal(err)
		}
		if len(r.Samples) != 40 || r.P == nil || r.Order != strings.Repeat("ABBA", 10) {
			t.Fatal("missing formal samples")
		}
	}
}
