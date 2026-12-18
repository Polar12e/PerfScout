package main

import (
	"fmt"
	"golang.org/x/perf/benchmath"
)

const protocol = "v1: ns/op median ratio >= 1.10, two-sided U p < 0.05; 20x100ms each, ABBA x10, warmup 100ms, GOMAXPROCS=1, half drift <=20%"

func passes(ratio, p float64) bool { return ratio >= 1.10 && p < 0.05 }

func (r *report) decide(groups map[string][]metrics) error {
	var samples []*benchmath.Sample
	for _, side := range []string{"A", "B"} {
		ms := groups[side]
		if len(ms) != 20 {
			return fmt.Errorf("%s: expected 20 samples, got %d", side, len(ms))
		}
		drift := median(ms[10:]).NsOp / median(ms[:10]).NsOp
		if drift < 0.8 || drift > 1.2 {
			return fmt.Errorf("%s: second/first half median %.3f exceeds drift tolerance", side, drift)
		}
		var values []float64
		for _, m := range ms {
			values = append(values, m.NsOp)
		}
		samples = append(samples, benchmath.NewSample(values, &benchmath.DefaultThresholds))
	}
	r.A, r.B = median(groups["A"]), median(groups["B"])
	r.Ratio = r.B.NsOp / r.A.NsOp
	cmp := benchmath.AssumeNothing.Compare(samples[0], samples[1])
	r.P = &cmp.P
	r.Status = "not_confirmed"
	r.Reason = "effect or significance threshold not met"
	if len(cmp.Warnings) > 0 {
		r.Reason = fmt.Sprint(cmp.Warnings)
	} else if passes(r.Ratio, cmp.P) {
		r.Status = "confirmed"
		r.Reason = protocol
	}
	return nil
}
