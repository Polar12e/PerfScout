// Command search runs either baseline as an external client of probe and submit.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
)

type point struct {
	Fields int  `json:"fields"`
	Reuse  bool `json:"reuse"`
}
type observation struct {
	ID, Status string
	Ratio      float64
	Remaining  int
	Bytes      int
	Workload   point
}
type trace struct {
	Strategy        string
	Seed            int64
	Budget          int
	Explore, Shrink []observation
	Before, After   *observation
}

func space(seed int64) []point {
	var points []point
	for i := 1; i <= 6; i++ {
		points = append(points, point{i, false}, point{i, true})
	}
	rng := rand.New(rand.NewSource(seed))
	rng.Shuffle(len(points), func(i, j int) { points[i], points[j] = points[j], points[i] })
	return points
}

func next(points []point, seen map[point]observation, local bool) point {
	// Iterate in seeded order to break ties and to restart at an unseen point.
	var fallback, best point
	var score float64
	for _, p := range points {
		if _, ok := seen[p]; ok {
			continue
		}
		if fallback.Fields == 0 {
			fallback = p
		}
		if !local {
			return p
		}
		for _, q := range []point{{p.Fields - 1, p.Reuse}, {p.Fields + 1, p.Reuse}, {p.Fields, !p.Reuse}} {
			if s := seen[q].Ratio; s > score {
				score = s
				best = p
			}
		}
	}
	if score > 0 {
		return best
	}
	return fallback
}

func (tr *trace) search(probe func(point) (observation, error)) error {
	if tr.Budget < 3 || tr.Budget > 12 || (tr.Strategy != "local" && tr.Strategy != "random") {
		return fmt.Errorf("use local or random and budget 3..12")
	}
	points := space(tr.Seed)
	seen := map[point]observation{}
	limit := tr.Budget
	for len(seen) < limit-2 {
		p := next(points, seen, tr.Strategy == "local")
		o, err := probe(p)
		if err != nil {
			return err
		}
		limit = min(limit, len(seen)+1+o.Remaining)
		seen[p] = o
		tr.Explore = append(tr.Explore, o)
		if o.Status == "measured" && o.Ratio >= 1.10 && (tr.Before == nil || o.Ratio > tr.Before.Ratio) {
			tr.Before = &o
		}
	}
	tr.After = tr.Before
	// Keep reuse fixed. Reuse cached measurements; new reductions consume probes.
	for tr.After != nil && tr.After.Workload.Fields > 1 {
		p := tr.After.Workload
		p.Fields--
		o, ok := seen[p]
		if !ok {
			if len(seen) >= limit {
				break
			}
			var err error
			o, err = probe(p)
			if err != nil {
				return err
			}
			seen[p] = o
			tr.Shrink = append(tr.Shrink, o)
		}
		if o.Status != "measured" || o.Ratio < 1.10 {
			break
		}
		tr.After = &o
	}
	return nil
}

func run() error {
	var tr trace
	flag.Int64Var(&tr.Seed, "seed", 42, "shuffle seed")
	flag.IntVar(&tr.Budget, "budget", 8, "maximum attempts including two reserved for reduction")
	flag.StringVar(&tr.Strategy, "strategy", "local", "random or local")
	dir := flag.String("run", "", "freshly started run")
	tool := flag.String("tool", "./bin/perfscout", "host binary")
	flag.Parse()
	if *dir == "" || flag.NArg() != 0 {
		return fmt.Errorf("expected --run DIR")
	}
	err := tr.search(func(p point) (observation, error) {
		var o observation
		raw, err := json.Marshal(p)
		if err != nil {
			return o, err
		}
		cmd := exec.Command(*tool, "probe", "--run", *dir)
		cmd.Stdin = bytes.NewReader(raw)
		cmd.Stderr = os.Stderr
		result, err := cmd.Output()
		if err != nil {
			return o, err
		}
		err = json.Unmarshal(result, &o)
		return o, err
	})
	if err != nil {
		return err
	}
	args := []string{"submit", "--run", *dir}
	if tr.After == nil {
		args = append(args, "--abstain")
	} else {
		args = append(args, "--id", tr.After.ID)
	}
	cmd := exec.Command(*tool, args...)
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(tr)
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
