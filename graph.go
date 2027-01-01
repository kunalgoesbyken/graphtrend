package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type rawNode struct {
	ID, Label  string
	SourceFile string `json:"source_file"`
	FileType   string `json:"file_type"`
	Community  *int
}

type rawGraph struct {
	Directed, Multigraph bool
	Nodes                []rawNode
	Links, Edges         []struct{ Source, Target string }
	Commit               string `json:"built_at_commit"`
	Graph                struct {
		Schema  json.RawMessage `json:"schema_version"`
		Version string          `json:"graphify_version"`
	}
}

type god struct {
	ID, Label string
	Degree    int
}

type pair [2]string

type metrics struct {
	Nodes, Edges, Communities int
	Cohesion                  float64
	Gods                      []god
	Tool, BuiltAt             string
	nodeIDs                   map[string]bool
	pairs                     map[pair]bool
}

var noiseLabels = fieldSet(`str int float bool bytes bytearray complex object True False MagicMock Mock AsyncMock
NonCallableMock NonCallableMagicMock PropertyMock patch sentinel Path Any Optional List Dict Set Tuple Union Callable
Type ClassVar Final Literal Protocol Counter defaultdict OrderedDict datetime Enum os sys re json io abc typing
Foundation SwiftUI UIKit AppKit Combine String Int Double Float Bool Data URL Date UUID Sendable Codable Decodable
Encodable Equatable Hashable Identifiable Comparable AnyObject Error LocalizedError NSObject NSString NSError NSLock
View Color Font DispatchQueue`)

var jsonKeyLabels = fieldSet(`start end name id type properties value key data items title description version
dependencies devdependencies peerdependencies optionaldependencies bundleddependencies bundledependencies`)

func fieldSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, f := range strings.Fields(s) {
		set[f] = true
	}
	return set
}

func parseGraph(data []byte) (*metrics, error) {
	var g rawGraph
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &g); err != nil {
		return nil, err
	}
	if len(g.Nodes) == 0 {
		return nil, errors.New("no nodes")
	}
	links := g.Links
	if len(links) == 0 {
		links = g.Edges
	}
	m := &metrics{BuiltAt: g.Commit, Tool: strings.TrimSpace(g.Graph.Version + " schema " + string(g.Graph.Schema)), nodeIDs: map[string]bool{}, pairs: map[pair]bool{}}
	byID, degree, seen := map[string]rawNode{}, map[string]int{}, map[pair]bool{}
	for _, n := range g.Nodes {
		byID[n.ID], m.nodeIDs[n.ID] = n, true
	}
	for _, l := range links {
		if _, ok := byID[l.Source]; !ok {
			continue
		}
		if _, ok := byID[l.Target]; !ok {
			continue
		}
		p := pair{min(l.Source, l.Target), max(l.Source, l.Target)}
		m.pairs[p] = true
		dk := p
		if g.Directed {
			dk = pair{l.Source, l.Target}
		}
		if seen[dk] && !g.Multigraph {
			continue
		}
		seen[dk] = true
		m.Edges++
		degree[l.Source]++
		degree[l.Target]++
	}
	members := map[int][]string{}
	for _, n := range g.Nodes {
		if n.Community != nil {
			members[*n.Community] = append(members[*n.Community], n.ID)
		}
	}
	m.Nodes, m.Communities = len(byID), len(members)
	m.Cohesion = meanCohesion(members, m.pairs)
	m.Gods = godNodes(byID, degree)
	return m, nil
}

func meanCohesion(members map[int][]string, pairs map[pair]bool) float64 {
	community := map[string]int{}
	for c, ids := range members {
		for _, id := range ids {
			community[id] = c
		}
	}
	inside := map[int]int{}
	for p := range pairs {
		cs, ok1 := community[p[0]]
		if ct, ok2 := community[p[1]]; ok1 && ok2 && cs == ct && p[0] != p[1] {
			inside[cs]++
		}
	}
	ids := make([]int, 0, len(members))
	for c := range members {
		ids = append(ids, c)
	}
	sort.Ints(ids)
	sum, shown := 0.0, 0
	for _, c := range ids {
		if n := float64(len(members[c])); n >= 3 {
			sum += min(1.0, float64(inside[c])/(n*(n-1)/2))
			shown++
		}
	}
	if shown == 0 {
		return 0
	}
	return sum / float64(shown)
}

func isFileNodeLabel(label, sourceFile string) bool {
	sf := strings.ReplaceAll(sourceFile, "\\", "/")
	return label == sf[strings.LastIndex(sf, "/")+1:] || strings.Contains(label, "/") && (sf == label || strings.HasSuffix(sf, "/"+label))
}

func excludedFromGods(n rawNode, degree int) bool {
	l, sf := n.Label, n.SourceFile
	if l != "" && sf != "" && isFileNodeLabel(l, sf) ||
		strings.HasPrefix(l, ".") && strings.HasSuffix(l, "()") ||
		l != "" && strings.HasSuffix(l, "()") && degree <= 1 {
		return true
	}
	if sf == "" || !strings.Contains(sf[strings.LastIndex(sf, "/")+1:], ".") {
		return true
	}
	if strings.HasSuffix(strings.ToLower(sf), ".json") && jsonKeyLabels[strings.ToLower(strings.TrimSpace(l))] {
		return true
	}
	return n.FileType == "document" || n.FileType == "paper" || n.FileType == "image" || noiseLabels[l]
}

func godNodes(byID map[string]rawNode, degree map[string]int) []god {
	var all []god
	for id, n := range byID {
		if !excludedFromGods(n, degree[id]) {
			all = append(all, god{id, n.Label, degree[id]})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.Degree != b.Degree {
			return a.Degree > b.Degree
		}
		return a.Label+"\x00"+a.ID < b.Label+"\x00"+b.ID
	})
	return all[:min(len(all), topGods)]
}

func churn(a, b *metrics) (int, int) {
	return symdiff(a.nodeIDs, b.nodeIDs), symdiff(a.pairs, b.pairs)
}

func symdiff[K comparable](a, b map[K]bool) int {
	d := 0
	for k := range a {
		if !b[k] {
			d++
		}
	}
	for k := range b {
		if !a[k] {
			d++
		}
	}
	return d
}

func (m *metrics) summary() string {
	return fmt.Sprintf("%d nodes, %d edges, %d communities", m.Nodes, m.Edges, m.Communities)
}
