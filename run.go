package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type task struct {
	Pair    string `json:"pair"`
	Probes  int    `json:"probes"`
	Seconds int    `json:"seconds"`
}
type workload struct {
	Fields int  `json:"fields"`
	Reuse  bool `json:"reuse"`
}
type state struct {
	Task           task
	Phase          string
	Deadline       time.Time
	Used           int
	Candidates     map[string]workload
	Selected, Seal string
	GoVersion      string
	Hashes         map[string]string
}
type options struct {
	dir, path, id string
	abstain       bool
}

func dispatch(op string, args []string, in io.Reader) error {
	f := flag.NewFlagSet(op, flag.ContinueOnError)
	var o options
	switch op {
	case "start", "replay":
		key := "task"
		if op == "replay" {
			key = "bundle"
		}
		f.StringVar(&o.path, key, "", "input "+key)
		f.StringVar(&o.dir, "out", "", "new output directory")
	case "probe", "submit", "verify":
		f.StringVar(&o.dir, "run", "", "run directory")
		if op == "submit" {
			f.StringVar(&o.id, "id", "", "measured candidate")
			f.BoolVar(&o.abstain, "abstain", false, "submit no candidate")
		}
	default:
		return fmt.Errorf("expected start, probe, submit, verify or replay")
	}
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || o.dir == "" || ((op == "start" || op == "replay") && o.path == "") {
		return errors.New("missing path or extra arguments")
	}
	var raw []byte
	if op == "probe" {
		var err error
		raw, err = io.ReadAll(io.LimitReader(in, 4097))
		if err != nil {
			return err
		}
	}
	return locked(func() error {
		if op == "start" {
			return start(o)
		}
		if op == "replay" {
			return replay(o)
		}
		var s state
		if err := read(o.dir, "state.json", &s); err != nil {
			return err
		}
		var result any
		var err error
		switch op {
		case "probe":
			result, err = s.probe(o.dir, raw)
		case "submit":
			result, err = s.submit(o)
		case "verify":
			result, err = s.verify(o.dir)
		}
		if e := event(o.dir, op, summary(result), err); e != nil {
			return errors.Join(err, e)
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(summary(result))
	})
}

func strict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func read(dir, name string, v any) error {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	return strict(data, v)
}
func save(dir, name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if err = os.WriteFile(path+".tmp", append(data, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
func event(dir, op string, result any, failure error) error {
	file, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	e := map[string]any{"time": time.Now(), "operation": op, "result": result}
	if failure != nil {
		e["error"] = failure.Error()
	}
	err = json.NewEncoder(file).Encode(e)
	return errors.Join(err, file.Close())
}
func create(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	return os.Mkdir(dir, 0700)
}
func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func newReport(pair string) *report {
	return &report{Pair: pair, Platform: runtime.GOOS + "/" + runtime.GOARCH, SHA256: map[string]string{}}
}

func start(o options) error {
	var t task
	if err := read("", o.path, &t); err != nil {
		return err
	}
	switch t.Pair {
	case "aa", "slow", "wrong", "jsonv2":
	default:
		return errors.New("invalid pair")
	}
	if t.Probes < 1 || t.Probes > 1000 || t.Seconds < 1 || t.Seconds > 86400 {
		return errors.New("invalid budget")
	}
	if err := create(o.dir); err != nil {
		return err
	}
	if err := save(o.dir, "task.json", t); err != nil {
		return err
	}
	r := newReport(t.Pair)
	if err := snapshot(o.dir, r); err != nil {
		return failed(o.dir, r, err)
	}
	if err := r.build(o.dir); err != nil {
		return failed(o.dir, r, err)
	}
	if err := save(o.dir, "build.json", r); err != nil {
		return err
	}
	s := state{Task: t, Phase: "open", Deadline: time.Now().Add(time.Duration(t.Seconds) * time.Second), Candidates: map[string]workload{}, Hashes: r.SHA256, GoVersion: r.GoVersion}
	if err := save(o.dir, "state.json", s); err != nil {
		return err
	}
	view := map[string]any{"fields": []int{1, 2, 3, 4, 5, 6}, "reuse": []bool{false, true}, "objective": "B/A ns/op", "probes": t.Probes, "deadline": s.Deadline}
	if err := event(o.dir, "start", view, nil); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(view)
}

func candidate(raw []byte) (workload, error) {
	if len(raw) > 4096 {
		return workload{}, errors.New("request over 4096 bytes")
	}
	// Reject duplicated and case-aliased keys, which encoding/json otherwise merges.
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return workload{}, errors.New("expected a workload object")
	}
	var fields *int
	var reuse *bool
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return workload{}, err
		}
		switch {
		case key == "fields" && fields == nil:
			if err = d.Decode(&fields); err != nil || fields == nil {
				return workload{}, errors.New("fields must be an integer")
			}
		case key == "reuse" && reuse == nil:
			if err = d.Decode(&reuse); err != nil || reuse == nil {
				return workload{}, errors.New("reuse must be a boolean")
			}
		default:
			return workload{}, errors.New("unknown or repeated workload key")
		}
	}
	if tok, err = d.Token(); err != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return workload{}, errors.New("invalid workload JSON")
	}
	if fields == nil || *fields < 1 || *fields > 6 || reuse == nil {
		return workload{}, errors.New("require fields 1..6 and boolean reuse")
	}
	return workload{*fields, *reuse}, nil
}

func (s *state) open() error {
	if s.Phase != "open" {
		return errors.New("strategy session closed")
	}
	if !time.Now().Before(s.Deadline) {
		return errors.New("budget_exhausted")
	}
	return nil
}
func (s *state) probe(dir string, raw []byte) (any, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if s.Used >= s.Task.Probes {
		return nil, errors.New("no probes remaining")
	}
	s.Used++
	if err := save(dir, "state.json", s); err != nil {
		return nil, err
	}
	id := fmt.Sprintf("c%03d", s.Used)
	feedback := map[string]any{"id": id, "remaining": s.Task.Probes - s.Used, "deadline": s.Deadline}
	w, err := candidate(raw)
	if err != nil {
		return feedback, err
	}
	feedback["workload"] = w
	feedback["bytes"] = len(inputBytes(w))
	path := filepath.Join(dir, id)
	if err = create(path); err != nil {
		return feedback, err
	}
	r := newReport(s.Task.Pair)
	if err = prepareProbe(dir, path, w, s.Hashes); err == nil {
		err = r.collect(filepath.Join(path, "tasks/decode"), false)
	}
	if err != nil {
		if r.Status == "semantic_mismatch" {
			r.Error = err.Error()
			feedback["status"] = r.Status
			return feedback, save(path, "result.json", r)
		}
		feedback["status"] = "environment_error"
		return feedback, failed(path, r, err)
	}
	r.Status = "measured"
	if err = save(path, "result.json", r); err != nil {
		return feedback, err
	}
	s.Candidates[id] = w
	feedback["status"] = r.Status
	feedback["ratio"] = r.Ratio
	feedback["a"] = r.A
	feedback["b"] = r.B
	return feedback, save(dir, "state.json", s)
}
func (s *state) submit(o options) (any, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if (o.id != "") == o.abstain {
		return nil, errors.New("specify exactly one of --id or --abstain")
	}
	if o.abstain {
		s.Phase = "abstained"
	} else {
		w, ok := s.Candidates[o.id]
		if !ok {
			return nil, errors.New("unknown or unmeasured candidate")
		}
		seal, err := s.freeze(o.dir, o.id, w)
		if err != nil {
			return nil, err
		}
		s.Selected = o.id
		s.Seal = seal
		s.Phase = "frozen"
	}
	return map[string]string{"phase": s.Phase, "id": s.Selected, "sha256": s.Seal}, save(o.dir, "state.json", s)
}

func inputBytes(w workload) []byte {
	fields := []string{`"example"`, "1844674407370955161", "42", "1234.567", "true", `["a","b","c"]`}
	return []byte("[\n\t\t" + strings.Join(fields[:w.Fields], ",\n\t\t") + "\n\t]")
}

// Detailed command lines and raw samples stay in the private evidence files.
func summary(value any) any {
	if ptr, ok := value.(*report); ok {
		value = *ptr
	}
	if r, ok := value.(report); ok {
		return map[string]any{"status": r.Status, "reason": r.Reason, "ratio": r.Ratio, "p": r.P, "samples": len(r.Samples), "a": r.A, "b": r.B}
	}
	return value
}
