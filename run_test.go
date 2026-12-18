package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCandidate(t *testing.T) {
	for _, raw := range []string{`{"fields":1,"fields":2,"reuse":true}`, `{"Fields":1,"reuse":false}`, `{"fields":0,"reuse":true}`, `{"fields":7,"reuse":false}`, `{"fields":1}`, `{"fields":1,"reuse":null}`, `{"fields":2,"reuse":false,"extra":0}`, `{"fields":1,"reuse":true} {}`, strings.Repeat(" ", 4097)} {
		if _, err := candidate([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	w, err := candidate([]byte(`{"fields":2,"reuse":false}`))
	if err != nil || w != (workload{2, false}) || !strings.Contains(string(inputBytes(w)), "1844674407370955161") {
		t.Fatal(w, err)
	}
}

func TestBudgetAndClosing(t *testing.T) {
	d := t.TempDir()
	s := state{Task: task{Probes: 1}, Phase: "open", Deadline: time.Now().Add(time.Minute)}
	if _, err := s.probe(d, []byte("{}")); err == nil {
		t.Fatal("invalid accepted")
	}
	var disk state
	if err := read(d, "state.json", &disk); err != nil || disk.Used != 1 {
		t.Fatal("rejection not charged", err)
	}
	if _, err := s.probe(d, nil); err == nil || s.Used != 1 {
		t.Fatal("overspent")
	}
	if _, err := s.submit(options{dir: d, id: "missing"}); err == nil {
		t.Fatal("unmeasured accepted")
	}
	opt := options{dir: d, abstain: true}
	if _, err := s.submit(opt); err != nil {
		t.Fatal(err)
	}
	if _, err := s.submit(opt); err == nil {
		t.Fatal("second submission accepted")
	}
	if _, err := s.verify(d); err != nil {
		t.Fatal(err)
	}
	if _, err := s.verify(d); err == nil {
		t.Fatal("second verification accepted")
	}
	assertStatus(t, filepath.Join(d, "bundle"), "not_confirmed")
}

func assertStatus(t *testing.T, d, status string) {
	t.Helper()
	var r report
	if err := read(d, "result.json", &r); err != nil || r.Status != status {
		t.Fatalf("got %q, %v", r.Status, err)
	}
}

func TestExpired(t *testing.T) {
	d := t.TempDir()
	s := state{Phase: "open"}
	if _, err := s.submit(options{dir: d, abstain: true}); err == nil {
		t.Fatal("late submission")
	}
	if _, err := s.verify(d); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, filepath.Join(d, "bundle"), "budget_exhausted")
}

func TestTamperedBundle(t *testing.T) {
	for _, name := range []string{"manifest.json", "input.json", "workload.json", "repro/tasks/decode/tuple_test.go"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			r := newReport("aa")
			if err := snapshot(dir, r); err != nil {
				t.Fatal(err)
			}
			for _, side := range []string{"A.test", "B.test"} {
				if err := os.WriteFile(filepath.Join(dir, side), nil, 0600); err != nil {
					t.Fatal(err)
				}
				r.SHA256[side] = digest(nil)
			}
			w := workload{3, true}
			if err := prepareProbe(dir, filepath.Join(dir, "c001"), w, r.SHA256); err != nil {
				t.Fatal(err)
			}
			s := state{Phase: "open", Deadline: time.Now().Add(time.Minute), Task: task{Pair: "aa"}, Hashes: r.SHA256, Candidates: map[string]workload{"c001": w}}
			if _, err := s.submit(options{dir: dir, id: "c001"}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.probe(dir, nil); err == nil {
				t.Fatal("probe after submit")
			}
			if err := os.WriteFile(filepath.Join(dir, "bundle", name), []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.verify(dir); err == nil || !strings.Contains(err.Error(), name) && name != "manifest.json" {
				t.Fatalf("unexpected result %v", err)
			}
			assertStatus(t, filepath.Join(dir, "bundle"), "environment_error")
		})
	}
}

func TestDecision(t *testing.T) {
	if !passes(1.1, 0.049999) || passes(1.1, 0.05) || passes(1.09999, 0) {
		t.Fatal("threshold")
	}
	groups := map[string][]metrics{}
	for i := 0; i < 20; i++ {
		groups["A"] = append(groups["A"], metrics{NsOp: 100 + float64(i%3)})
		groups["B"] = append(groups["B"], metrics{NsOp: 130 + float64(i%3)})
	}
	r := newReport("slow")
	if err := r.decide(groups); err != nil || r.Status != "confirmed" || *r.P >= 0.05 {
		t.Fatal(err, r)
	}
	groups["B"] = append([]metrics(nil), groups["A"]...)
	if err := r.decide(groups); err != nil || r.Status != "not_confirmed" || *r.P != 1 {
		t.Fatal(err, r)
	}
	for i := 10; i < 20; i++ {
		groups["B"][i].NsOp = 200
	}
	if err := r.decide(groups); err == nil {
		t.Fatal("accepted drift")
	}
	groups["B"] = groups["B"][:19]
	if err := r.decide(groups); err == nil {
		t.Fatal("accepted missing sample")
	}
}
