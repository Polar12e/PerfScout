package main

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

//go:embed tasks/decode/*.go tasks/decode/input.json go.mod
var source embed.FS

var fixture = []string{"go.mod", "tasks/decode/decode_test.go", "tasks/decode/tuple_test.go"}

type report struct {
	P      *float64 `json:",omitempty"`
	Reason string   `json:",omitempty"`
	Order  string

	Pair                string
	Status              string
	Error               string `json:",omitempty"`
	GoVersion, Platform string
	SHA256              map[string]string
	Commands            []command
	Samples             []sample
	A, B                *metrics `json:",omitempty"`
	Ratio               float64  `json:",omitempty"`
}

type command struct {
	Log                     string
	Args                    []string
	Experiment              string
	WallSeconds, CPUSeconds float64
}

func main() {
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		if err := dispatch(os.Args[1], os.Args[2:], os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	pair := flag.String("pair", "aa", "aa, slow, wrong or jsonv2")
	out := flag.String("out", "", "new evidence directory (required)")
	flag.Parse()
	if flag.NArg() != 0 || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*pair, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(pair, out string) error {
	switch pair {
	case "aa", "slow", "wrong", "jsonv2":
	default:
		return fmt.Errorf("unknown pair %q", pair)
	}
	return locked(func() error { return legacy(pair, out) })
}

func locked(fn func() error) error {
	// Linux advisory lock shared by local PerfScout invocations.
	lock, err := os.OpenFile(filepath.Join(os.TempDir(), "perfscout-measure.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("measurement lock: %w", err)
	}
	return fn()
}

func legacy(pair, out string) error {
	var err error
	if err = os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return err
	}
	if err = os.Mkdir(out, 0755); err != nil {
		return err
	}
	r := report{Pair: pair, Platform: runtime.GOOS + "/" + runtime.GOARCH, SHA256: map[string]string{}}
	err = r.measure(out)
	if err != nil {
		if r.Status == "" {
			r.Status = "environment_error"
		}
		r.Error = err.Error()
	} else {
		r.Status = "measured"
	}
	data, e := json.MarshalIndent(r, "", "  ")
	if e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(out, "result.json"), append(data, '\n'), 0644); e != nil {
		return e
	}
	if err == nil {
		fmt.Println(string(data))
	}
	return err
}

// Only pass the settings needed to find Go and its cache.
func (r *report) execute(dir, log, experiment string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0", "GOMAXPROCS=1", "GOEXPERIMENT=" + experiment}
	start := time.Now()
	raw, err := cmd.CombinedOutput()
	c := command{Log: log, Args: args, Experiment: experiment, WallSeconds: time.Since(start).Seconds()}
	if p := cmd.ProcessState; p != nil {
		c.CPUSeconds = (p.UserTime() + p.SystemTime()).Seconds()
	}
	r.Commands = append(r.Commands, c)
	path := filepath.Join(dir, log)
	if e := os.WriteFile(path, raw, 0644); e != nil {
		return "", e
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return string(raw), fmt.Errorf("%s: %w (see %s)", args[0], err, path)
	}
	return string(raw), nil
}

func (r *report) measure(dir string) error {
	// Build from a saved copy, so both sides use the same fixture.
	if err := os.MkdirAll(filepath.Join(dir, "tasks/decode"), 0755); err != nil {
		return err
	}
	for _, name := range append(fixture, "tasks/decode/input.json") {
		data, err := source.ReadFile(name)
		if err != nil {
			return err
		}
		r.SHA256[name] = fmt.Sprintf("%x", sha256.Sum256(data))
		if err = os.WriteFile(filepath.Join(dir, name), data, 0644); err != nil {
			return err
		}
	}
	if err := r.build(dir); err != nil {
		return err
	}
	return r.collect(filepath.Join(dir, "tasks/decode"), false)
}
func (r *report) build(dir string) error {
	version, err := r.execute(dir, "version.log", "", 10*time.Second, "go", "version")
	if err != nil {
		return err
	}
	r.GoVersion = strings.TrimSpace(version)
	var baselineFiles string
	for _, side := range []string{"A", "B"} {
		mode, experiment := "base", ""
		if side == "B" {
			switch r.Pair {
			case "slow", "wrong":
				mode = r.Pair
			case "jsonv2":
				experiment = "jsonv2"
			}
		}
		if r.Pair == "jsonv2" {
			if side == "A" {
				experiment = "nojsonv2"
			}
			files, e := r.execute(dir, "sources-"+side+".log", experiment, 10*time.Second, "go", "list", "-f", "{{.GoFiles}}", "encoding/json")
			if e != nil {
				return e
			}
			if side == "A" {
				baselineFiles = files
			} else if files == baselineFiles {
				return fmt.Errorf("both builds selected identical encoding/json sources")
			}
		}
		binary := side + ".test"
		_, err = r.execute(dir, "build-"+side+".log", experiment, 2*time.Minute, "go", "test", "-c", "-trimpath", "-ldflags", "-X perfscout/tasks/decode.mode="+mode, "-o", binary, "./tasks/decode")
		if err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(dir, binary))
		if err != nil {
			return err
		}
		r.SHA256[binary] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if (r.SHA256["A.test"] == r.SHA256["B.test"]) != (r.Pair == "aa") {
		return fmt.Errorf("unexpected binary hashes for %s", r.Pair)
	}
	return nil
}
