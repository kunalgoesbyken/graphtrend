package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var probes = map[string]string{".py": "\n\ndef graphtrend_probe():\n    return None\n", ".go": "\n\nfunc graphtrendProbe() {}\n"}

func noiseSpread(repo, name, graphify, work string, last row, k int) (map[string]float64, string) {
	listing, err := git(repo, "ls-tree", "-r", "--name-only", last.sha)
	if err != nil {
		return nil, "noise check failed: " + err.Error()
	}
	byExt := map[string][]string{}
	for _, f := range strings.Split(strings.TrimSpace(listing), "\n") {
		if _, ok := probes[filepath.Ext(f)]; ok {
			byExt[filepath.Ext(f)] = append(byExt[filepath.Ext(f)], f)
		}
	}
	ext := ".py"
	if len(byExt[".go"]) > len(byExt[".py"]) {
		ext = ".go"
	}
	files := byExt[ext]
	if len(files) == 0 {
		return nil, "noise check skipped: no .py or .go files to add a probe function to"
	}
	var base *metrics
	var lo, hi [2]float64
	spread, identical := map[string]float64{}, true
	for i := 0; i <= k; i++ {
		var edit func(string) error
		if i > 0 {
			target := files[i*len(files)/(k+1)]
			edit = func(dir string) error {
				f, err := os.OpenFile(filepath.Join(dir, target), os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					return err
				}
				defer f.Close()
				_, err = f.WriteString(probes[ext])
				return err
			}
		}
		data, err := builtGraph(repo, name, graphify, work, last.sha, fmt.Sprintf("-noise%d", i), edit)
		var m *metrics
		if err == nil {
			m, err = parseGraph([]byte(data))
		}
		if err != nil {
			return nil, "noise check failed: " + err.Error()
		}
		if i == 0 {
			cn, ce := churn(last.m, m)
			identical = cn+ce == 0 && m.Communities == last.m.Communities && m.Cohesion == last.m.Cohesion
			base = m
			lo = [2]float64{float64(base.Communities), base.Cohesion}
			hi = lo
			continue
		}
		for j, v := range [2]float64{float64(m.Communities), m.Cohesion} {
			lo[j], hi[j] = min(lo[j], v), max(hi[j], v)
		}
	}
	spread["communities"] = max(hi[0]-float64(base.Communities), float64(base.Communities)-lo[0])
	spread["cohesion"] = max(hi[1]-base.Cohesion, base.Cohesion-lo[1])
	return spread, fmt.Sprintf("noise check on %.7s: rebuilt unchanged gives the same graph and numbers: %v.\nAdding one empty function to each of %d %s files gives communities %g to %g (now %d) and cohesion %.3f to %.3f (now %.3f).\nMoves of communities or cohesion inside that band are marked ~ and not counted.",
		last.sha, identical, k, ext, lo[0], hi[0], base.Communities, lo[1], hi[1], base.Cohesion)
}
