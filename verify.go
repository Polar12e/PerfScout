package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type manifest struct {
	Task                    task
	ID, Protocol, GoVersion string
	Hashes                  map[string]string
	Replay                  string
}

func failed(dir string, r *report, cause error) error {
	if r.Status != "semantic_mismatch" {
		r.Status = "environment_error"
	}
	r.Error = cause.Error()
	return errors.Join(cause, save(dir, "result.json", r))
}
func snapshot(dir string, r *report) error {
	if err := os.MkdirAll(filepath.Join(dir, "tasks/decode"), 0700); err != nil {
		return err
	}
	for _, name := range fixture {
		b, err := source.ReadFile(name)
		if err != nil {
			return err
		}
		r.SHA256[name] = digest(b)
		if err = os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			return err
		}
	}
	return nil
}
func prepareProbe(root, dir string, w workload, hashes map[string]string) error {
	if err := os.MkdirAll(filepath.Join(dir, "tasks/decode"), 0700); err != nil {
		return err
	}
	for _, name := range []string{"A.test", "B.test"} {
		path := filepath.Join(root, name)
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if digest(b) != hashes[name] {
			return fmt.Errorf("%s changed", name)
		}
		if err = os.Link(path, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	if err := save(dir, "tasks/decode/workload.json", w); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "tasks/decode/input.json"), inputBytes(w), 0600)
}

func (s *state) freeze(dir, id string, w workload) (string, error) {
	dst, err := os.MkdirTemp(dir, ".freeze-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dst)
	m := manifest{s.Task, id, protocol, s.GoVersion, maps.Clone(s.Hashes), "perfscout replay --bundle BUNDLE --out NEW_DIR"}
	if err := os.MkdirAll(filepath.Join(dst, "repro/tasks/decode"), 0700); err != nil {
		return "", err
	}
	for _, name := range fixture {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		if digest(data) != m.Hashes[name] {
			return "", fmt.Errorf("changed %s", name)
		}
		if err = os.WriteFile(filepath.Join(dst, "repro", name), data, 0600); err != nil {
			return "", err
		}
	}
	for _, name := range []string{"input.json", "workload.json"} {
		data, err := os.ReadFile(filepath.Join(dir, id, "tasks/decode", name))
		if err != nil {
			return "", err
		}
		if name == "input.json" && !bytes.Equal(data, inputBytes(w)) {
			return "", errors.New("changed input")
		}
		if name == "workload.json" {
			actual, e := candidate(data)
			if e != nil || actual != w {
				return "", errors.New("changed workload")
			}
		}
		m.Hashes[name] = digest(data)
		if err = os.WriteFile(filepath.Join(dst, name), data, 0600); err != nil {
			return "", err
		}
	}
	if err := save(dst, "manifest.json", m); err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(dst, "manifest.json"))
	if err != nil {
		return "", err
	}
	seal := digest(data)
	if err = os.WriteFile(filepath.Join(dst, "manifest.sha256"), []byte(seal), 0600); err != nil {
		return "", err
	}
	return seal, os.Rename(dst, filepath.Join(dir, "bundle"))
}

func (s *state) verify(dir string) (any, error) {
	dst := filepath.Join(dir, "bundle")
	var r report
	switch s.Phase {
	case "open":
		if time.Now().Before(s.Deadline) {
			return nil, errors.New("submit or abstain before verification")
		}
		r.Status = "budget_exhausted"
		r.Reason = "deadline expired without submission"
	case "abstained":
		r.Status = "not_confirmed"
		r.Reason = "abstained"
	case "frozen":
	default:
		return nil, errors.New("verification already consumed")
	}
	s.Phase = "closed"
	if err := save(dir, "state.json", s); err != nil {
		return nil, err
	}
	if r.Status != "" {
		if err := create(dst); err != nil {
			return nil, err
		}
		return r, save(dst, "result.json", r)
	}
	return confirm(dst, dst, s.Seal)
}
func replay(o options) error {
	if err := create(o.dir); err != nil {
		return err
	}
	r, err := confirm(o.path, o.dir, "")
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(summary(r))
}
func confirm(src, dst, seal string) (*report, error) {
	r := newReport("")
	if err := r.rebuild(src, dst, seal); err != nil {
		return r, failed(dst, r, err)
	}
	path := filepath.Join(dst, "samples/tasks/decode")
	if err := r.collect(path, true); err != nil {
		return r, failed(dst, r, err)
	}
	if err := summarize(path); err != nil {
		return r, failed(dst, r, err)
	}
	return r, save(dst, "result.json", r)
}

func (r *report) rebuild(src, dst, seal string) error {
	data, err := os.ReadFile(filepath.Join(src, "manifest.json"))
	if err != nil {
		return err
	}
	recorded, err := os.ReadFile(filepath.Join(src, "manifest.sha256"))
	if err != nil {
		return err
	}
	if string(recorded) != digest(data) || (seal != "" && string(recorded) != seal) {
		return errors.New("manifest digest mismatch")
	}
	var m manifest
	if err = strict(data, &m); err != nil {
		return err
	}
	if m.Protocol != protocol {
		return errors.New("unsupported protocol")
	}
	switch m.Task.Pair {
	case "aa", "slow", "wrong", "jsonv2":
	default:
		return errors.New("unsupported implementation pair")
	}
	r.Pair = m.Task.Pair
	work := filepath.Join(dst, "samples")
	if err = create(work); err != nil {
		return err
	}
	// Never compile untrusted bundle additions. Only rebuild a byte-identical embedded fixture.
	if err = snapshot(work, r); err != nil {
		return err
	}
	for _, name := range fixture {
		b, err := os.ReadFile(filepath.Join(src, "repro", name))
		if err != nil {
			return err
		}
		if digest(b) != r.SHA256[name] {
			return fmt.Errorf("untrusted or incompatible fixture repro/%s", name)
		}
	}
	var w workload
	for _, name := range []string{"workload.json", "input.json"} {
		b, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			return err
		}
		r.SHA256[name] = digest(b)
		if r.SHA256[name] != m.Hashes[name] {
			return fmt.Errorf("changed %s", name)
		}
		if name == "workload.json" {
			w, err = candidate(b)
			if err != nil {
				return err
			}
		} else if !bytes.Equal(b, inputBytes(w)) {
			return errors.New("input does not match workload")
		}
		if err = os.WriteFile(filepath.Join(work, "tasks/decode", name), b, 0600); err != nil {
			return err
		}
	}
	if err = r.build(work); err != nil {
		return err
	}
	if r.GoVersion != m.GoVersion || !maps.Equal(r.SHA256, m.Hashes) {
		return fmt.Errorf("rebuild mismatch: need %s and identical hashes, got %s", m.GoVersion, r.GoVersion)
	}
	return nil
}

func summarize(dir string) error {
	for _, side := range []string{"A", "B"} {
		var out strings.Builder
		for i, ch := range strings.Repeat("ABBA", 10) {
			if string(ch) != side {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%02d-%s.log", i+1, side)))
			if err != nil {
				return err
			}
			out.Write(b)
		}
		if err := os.WriteFile(filepath.Join(dir, side+".txt"), []byte(out.String()), 0600); err != nil {
			return err
		}
	}
	return nil
}
