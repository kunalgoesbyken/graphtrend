package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const (
	maxCommits   = 50
	maxGraphSize = 100 << 20
	topGods      = 10
)

type row struct {
	sha, subject, source, err string
	m                         *metrics
}

func git(repo string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func committedGraph(repo, sha string) (string, bool, error) {
	ref := sha + ":graphify-out/graph.json"
	size, err := git(repo, "cat-file", "-s", ref)
	if err != nil {
		return "", false, nil
	}
	if n, _ := strconv.Atoi(strings.TrimSpace(size)); n > maxGraphSize {
		return "", true, fmt.Errorf("graph.json is %d bytes, over the %d cap", n, maxGraphSize)
	}
	data, err := git(repo, "show", ref)
	return data, true, err
}

func builtGraph(repo, name, graphify, work, sha, tag string, edit func(dir string) error) (string, error) {
	dir := filepath.Join(work, sha[:12]+tag, name)
	if _, err := git(repo, "worktree", "add", "--detach", dir, sha); err != nil {
		return "", err
	}
	defer git(repo, "worktree", "remove", "--force", dir)
	if err := os.RemoveAll(filepath.Join(dir, "graphify-out")); err != nil {
		return "", err
	}
	if edit != nil {
		if err := edit(dir); err != nil {
			return "", err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, graphify, "update", ".")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GRAPHIFY_NO_TIPS=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("graphify update failed: %v: %.200s", err, out)
	}
	path := filepath.Join(dir, "graphify-out", "graph.json")
	if info, err := os.Stat(path); err != nil || info.Size() > maxGraphSize {
		return "", fmt.Errorf("no usable graph.json after build: %v", err)
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

func collect(repo, name, graphify, work string, n int) ([]row, error) {
	out, err := git(repo, "log", "--first-parent", "-n", strconv.Itoa(n), "--format=%H%x09%s")
	if err != nil {
		return nil, err
	}
	var rows []row
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		sha, subject, _ := strings.Cut(line, "\t")
		rows = append([]row{{sha: sha, subject: subject}}, rows...)
	}
	for i := range rows {
		r := &rows[i]
		data, found, err := committedGraph(repo, r.sha)
		r.source = "committed"
		if !found && err == nil {
			r.source = "built"
			if data, err = builtGraph(repo, name, graphify, work, r.sha, "", nil); err != nil {
				err = fmt.Errorf("no graph.json, build failed: %w", err)
			}
		}
		if err == nil {
			if r.m, err = parseGraph([]byte(data)); err != nil {
				err = fmt.Errorf("bad graph.json: %w", err)
			}
		}
		if err != nil {
			r.err = clip(strings.SplitN(err.Error(), "\n", 2)[0], 90)
			fmt.Fprintf(os.Stderr, "%.7s %s: %s\n", r.sha, r.source, r.err)
			continue
		}
		if r.source == "committed" && r.m.BuiltAt != "" && !strings.HasPrefix(r.sha, r.m.BuiltAt) && !strings.HasPrefix(r.m.BuiltAt, r.sha[:7]) {
			r.subject = fmt.Sprintf("[graph built at %.7s] %s", r.m.BuiltAt, r.subject)
		}
		fmt.Fprintf(os.Stderr, "%.7s %s: %s\n", r.sha, r.source, r.m.summary())
	}
	return rows, nil
}

func verdict(name string, d float64, same, tool bool, spread map[string]float64) string {
	switch {
	case tool:
		return "tool?"
	case same && d == 0:
		return "="
	case same:
		return "jitter"
	case d == 0:
		return "0"
	case math.Abs(d) <= spread[name]:
		return "~"
	case name == "cohesion":
		return fmt.Sprintf("%+.3f", d)
	}
	return fmt.Sprintf("%+d", int(d))
}

func render(rows []row, spread map[string]float64) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "commit\tnodes\tedges\tcomms\tcohesion\tchurn n/e\ttop god nodes\tsubject")
	best := map[string][2]string{}
	bestD, rng := map[string]float64{}, map[string][2]float64{}
	var prev *row
	var godLines []string
	for i := range rows {
		r := &rows[i]
		if r.m == nil {
			fmt.Fprintf(tw, "%.7s\t-\t-\t-\t-\t-\t-\t%s\n", r.sha, r.err)
			continue
		}
		m := r.m
		cells := []string{fmt.Sprint(m.Nodes), fmt.Sprint(m.Edges), "-", "-"}
		if m.Communities > 0 {
			cells[2], cells[3] = fmt.Sprint(m.Communities), fmt.Sprintf("%.3f", m.Cohesion)
			widen(rng, "communities", float64(m.Communities))
			widen(rng, "cohesion", m.Cohesion)
		}
		churnCol := ""
		if prev != nil {
			p := prev.m
			cn, ce := churn(p, m)
			same, tool := cn == 0 && ce == 0, p.Tool != m.Tool
			churnCol = fmt.Sprintf("%d/%d", cn, ce)
			names := []string{"nodes", "edges", "communities", "cohesion"}
			ds := []float64{float64(m.Nodes - p.Nodes), float64(m.Edges - p.Edges), float64(m.Communities - p.Communities), m.Cohesion - p.Cohesion}
			for k, name := range names {
				if k >= 2 && (m.Communities == 0 || p.Communities == 0) {
					continue
				}
				v := verdict(name, ds[k], same, tool, spread)
				cells[k] += " (" + v + ")"
				if strings.ContainsAny(v, "+-") && math.Abs(ds[k]) > math.Abs(bestD[name]) {
					best[name], bestD[name] = [2]string{v, fmt.Sprintf("%.7s %s", r.sha, clip(r.subject, 50))}, ds[k]
				}
			}
			if !tool {
				godLines = append(godLines, godChanges(r, prev)...)
			}
		}
		fmt.Fprintf(tw, "%.7s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.sha, cells[0], cells[1], cells[2], cells[3], churnCol, godsText(m.Gods), clip(r.subject, 50))
		prev = r
	}
	tw.Flush()
	fmt.Println("\nbiggest mover per number (tool changes, identical graphs and in-noise moves left out):")
	for _, name := range []string{"nodes", "edges", "communities", "cohesion"} {
		line := fmt.Sprintf("  %-12s no move", name)
		if b, ok := best[name]; ok {
			line = fmt.Sprintf("  %-12s %-7s at %s", name, b[0], b[1])
		}
		if r, ok := rng[name]; ok && spread[name] > 0 && r[1]-r[0] <= 2*spread[name] {
			line += fmt.Sprintf("\n  %-12s whole table range %.3g to %.3g is inside the noise band: not a trend", "", r[0], r[1])
		}
		fmt.Println(line)
	}
	fmt.Printf("\ngod node changes (top %d, matched by label):\n", topGods)
	if len(godLines) == 0 {
		fmt.Println("  none")
	}
	for _, l := range godLines {
		fmt.Println("  " + l)
	}
}

func widen(rng map[string][2]float64, name string, v float64) {
	r, ok := rng[name]
	if !ok {
		r = [2]float64{v, v}
	}
	rng[name] = [2]float64{min(r[0], v), max(r[1], v)}
}

func godChanges(r, p *row) []string {
	prevByLabel, cur := map[string]god{}, map[string]bool{}
	for _, g := range p.m.Gods {
		prevByLabel[g.Label] = g
	}
	var parts []string
	for _, g := range r.m.Gods {
		cur[g.Label] = true
		if old, ok := prevByLabel[g.Label]; !ok {
			parts = append(parts, fmt.Sprintf("+%s(%d)", g.Label, g.Degree))
		} else if old.ID != g.ID {
			parts = append(parts, fmt.Sprintf("~%s moved", g.Label))
		}
	}
	for _, g := range p.m.Gods {
		if !cur[g.Label] {
			parts = append(parts, fmt.Sprintf("-%s(%d)", g.Label, g.Degree))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%.7s  %s", r.sha, strings.Join(parts, " "))}
}

func godsText(gods []god) string {
	var parts []string
	for _, g := range gods[:min(len(gods), 3)] {
		parts = append(parts, fmt.Sprintf("%s %d", g.Label, g.Degree))
	}
	return strings.Join(parts, ", ")
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "~"
	}
	return s
}

func main() {
	repo := flag.String("repo", ".", "git repository to read")
	graphify := flag.String("graphify", "graphify", "path to the graphify executable")
	n := flag.Int("n", 8, "number of commits, newest last")
	noise := flag.Int("noise", 8, "extra builds of the newest commit, each with one empty function added, to measure the noise band (0 = off)")
	flag.Parse()
	if *n < 1 || *n > maxCommits {
		fmt.Fprintf(os.Stderr, "-n must be 1..%d\n", maxCommits)
		os.Exit(2)
	}
	abs, err := filepath.Abs(*repo)
	if err != nil {
		fatal(err)
	}
	name := filepath.Base(abs)
	work, err := os.MkdirTemp("", "graphtrend-")
	if err != nil {
		fatal(err)
	}
	defer os.RemoveAll(work)
	src := filepath.Join(work, "src")
	if _, err := git(*repo, "clone", "--quiet", "--shared", "--no-checkout", ".", src); err != nil {
		os.RemoveAll(work)
		fatal(err)
	}
	rows, err := collect(src, name, *graphify, work, *n)
	if err != nil {
		os.RemoveAll(work)
		fatal(err)
	}
	var spread map[string]float64
	note := ""
	if last := rows[len(rows)-1]; *noise > 0 && last.m != nil {
		spread, note = noiseSpread(src, name, *graphify, work, last, *noise)
	}
	render(rows, spread)
	if note != "" {
		fmt.Println("\n" + note)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
