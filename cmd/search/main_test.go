package main

import "testing"

func TestSearch(t *testing.T) {
	var first point
	for _, strategy := range []string{"random", "local"} {
		tr := trace{Strategy: strategy, Seed: 42, Budget: 5}
		seen := map[point]bool{}
		err := tr.search(func(p point) (observation, error) {
			if seen[p] || len(seen) >= tr.Budget {
				t.Fatalf("repeated or over budget %v", p)
			}
			seen[p] = true
			return observation{Workload: p, Ratio: 1 + float64(p.Fields)/10, Remaining: tr.Budget - len(seen), Status: "measured"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if strategy == "random" {
			first = tr.Explore[0].Workload
		} else if first != tr.Explore[0].Workload {
			t.Fatal("different initial points")
		}
		if len(tr.Explore) != 3 || tr.Before == nil || tr.After == nil || tr.After.Workload.Fields >= tr.Before.Workload.Fields || tr.After.Workload.Reuse != tr.Before.Workload.Reuse {
			t.Fatalf("bad reduction: %+v", tr)
		}
	}
}
func TestAbstain(t *testing.T) {
	tr := trace{Strategy: "local", Budget: 8}
	err := tr.search(func(p point) (observation, error) {
		return observation{Workload: p, Ratio: 1.09, Status: "measured", Remaining: 0}, nil
	})
	if err != nil || tr.After != nil || len(tr.Explore) != 1 {
		t.Fatalf("unexpected submission or extra query: %+v %v", tr, err)
	}
}
func TestNeighbor(t *testing.T) {
	points := []point{{6, false}, {2, false}, {3, true}}
	seen := map[point]observation{{1, false}: {Ratio: 1.2}, {4, true}: {Ratio: 1.3}}
	if next(points, seen, true) != (point{3, true}) || next(points, seen, false) != points[0] {
		t.Fatal("wrong priority")
	}
}
