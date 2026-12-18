package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type metrics struct{ NsOp, BytesOp, AllocsOp float64 }
type sample struct {
	Side string
	metrics
}

func (r *report) collect(dir string, formal bool) error {
	for _, side := range []string{"A", "B"} {
		raw, err := r.execute(dir, "check-"+side+".log", "", 10*time.Second, "../../"+side+".test", "-test.v", "-test.run=^TestEquivalent$")
		if err != nil {
			if strings.Contains(raw, "--- FAIL: TestEquivalent") {
				r.Status = "semantic_mismatch"
			}
			return err
		}
		if !strings.Contains(raw, "--- PASS: TestEquivalent") {
			return fmt.Errorf("missing equivalence check on %s", side)
		}
	}
	// Three fresh processes per side. These are exploratory observations only.
	groups := map[string][]metrics{}
	r.Order = "ABBAAB"
	if formal {
		r.Order = strings.Repeat("ABBA", 10)
		for _, side := range []string{"A", "B"} {
			if _, err := r.execute(dir, "warm-"+side+".log", "", 10*time.Second, "../../"+side+".test", "-test.run=^$", "-test.bench=^BenchmarkDecode$", "-test.benchtime=100ms"); err != nil {
				return err
			}
		}
	}
	for i, ch := range r.Order {
		side := string(ch)
		log := fmt.Sprintf("%02d-%s.log", i+1, side)
		raw, err := r.execute(dir, log, "", 10*time.Second, "../../"+side+".test", "-test.run=^$", "-test.bench=^BenchmarkDecode$", "-test.benchtime=100ms", "-test.benchmem")
		if err != nil {
			return err
		}
		m, err := parse(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", log, err)
		}
		r.Samples = append(r.Samples, sample{side, m})
		groups[side] = append(groups[side], m)
	}
	if formal {
		return r.decide(groups)
	}
	r.A, r.B = median(groups["A"]), median(groups["B"])
	r.Ratio = r.B.NsOp / r.A.NsOp
	return nil
}

func parse(raw string) (metrics, error) {
	var m metrics
	found := false
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "BenchmarkDecode" {
			continue
		}
		if found || len(f) != 8 || f[3] != "ns/op" || f[5] != "B/op" || f[7] != "allocs/op" {
			return m, fmt.Errorf("unexpected benchmark row %q", line)
		}
		if n, e := strconv.Atoi(f[1]); e != nil || n <= 0 {
			return m, fmt.Errorf("invalid iteration count")
		}
		for i, p := range []*float64{&m.NsOp, &m.BytesOp, &m.AllocsOp} {
			v, e := strconv.ParseFloat(f[2+i*2], 64)
			if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || (i == 0 && v == 0) {
				return m, fmt.Errorf("invalid %s", f[3+i*2])
			}
			*p = v
		}
		found = true
	}
	if !found {
		return m, fmt.Errorf("missing BenchmarkDecode")
	}
	return m, nil
}

func middle(v []float64) float64 {
	slices.Sort(v)
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

func median(ms []metrics) *metrics {
	var ns, bytes, allocs []float64
	for _, m := range ms {
		ns = append(ns, m.NsOp)
		bytes = append(bytes, m.BytesOp)
		allocs = append(allocs, m.AllocsOp)
	}
	return &metrics{middle(ns), middle(bytes), middle(allocs)}
}
