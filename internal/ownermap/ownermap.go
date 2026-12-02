// Package ownermap reads a supplied owner mapping file (gop enrich
// --owners): lines of "repo glob, team" that route each repo's findings to
// the team that owns it. The file is read locally; gop never calls an API
// for it.
package ownermap

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/peleduri/gop/internal/graph"
)

// MaxBytes caps the mapping file size.
const MaxBytes = 8 << 20

// Rule is one mapping line: repos matching Glob ("org/repo" with * and ?
// within a segment, compared without case) belong to Team.
type Rule struct {
	Glob string `yaml:"repo"`
	Team string `yaml:"team"`
	Line int    `yaml:"-"`
}

// Map is a parsed mapping file. The first rule that matches a repo wins.
type Map struct {
	File  string
	Rules []Rule
}

var teamRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@/-]{0,99}$`)

// ReadFile reads a CSV (repo glob, team per line; # comments) or, for a
// .yaml or .yml file, YAML mapping file.
func ReadFile(p string) (*Map, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("%s: larger than %d bytes", p, MaxBytes)
	}
	var m *Map
	switch strings.ToLower(filepath.Ext(p)) {
	case ".yaml", ".yml":
		m, err = ParseYAML(data)
	default:
		m, err = ParseCSV(data)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	m.File = filepath.Base(p)
	return m, nil
}

// ParseCSV parses "repo glob, team" lines. Blank lines and lines starting
// with # are skipped; a first line "repo,team" is a header.
func ParseCSV(data []byte) (*Map, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.Comment = '#'
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	m := &Map{}
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		line, _ := r.FieldPos(0)
		if len(rec) != 2 {
			return nil, fmt.Errorf("line %d: want 2 fields (repo glob, team), got %d", line, len(rec))
		}
		glob, team := strings.TrimSpace(rec[0]), strings.TrimSpace(rec[1])
		if len(m.Rules) == 0 && strings.EqualFold(glob, "repo") && strings.EqualFold(team, "team") {
			continue
		}
		if err := m.add(Rule{Glob: glob, Team: team, Line: line}); err != nil {
			return nil, err
		}
	}
	return m, m.check()
}

// ParseYAML parses a list of {repo, team} entries, at the top level or
// under owners:.
func ParseYAML(data []byte) (*Map, error) {
	var doc struct {
		Owners []Rule `yaml:"owners"`
	}
	var list []Rule
	if err := yaml.Unmarshal(data, &list); err != nil {
		if err2 := yaml.Unmarshal(data, &doc); err2 != nil {
			return nil, err2
		}
		list = doc.Owners
	}
	m := &Map{}
	for i, r := range list {
		r.Glob, r.Team, r.Line = strings.TrimSpace(r.Glob), strings.TrimSpace(r.Team), i+1
		if err := m.add(r); err != nil {
			return nil, fmt.Errorf("entry %w", err)
		}
	}
	return m, m.check()
}

func (m *Map) add(r Rule) error {
	org, repo, ok := strings.Cut(r.Glob, "/")
	if !ok || org == "" || repo == "" || strings.Contains(repo, "/") {
		return fmt.Errorf("line %d: repo glob %q must be org/repo (* and ? allowed)", r.Line, r.Glob)
	}
	if _, err := path.Match(r.Glob, ""); err != nil {
		return fmt.Errorf("line %d: repo glob %q: %w", r.Line, r.Glob, err)
	}
	if !teamRe.MatchString(r.Team) {
		return fmt.Errorf("line %d: team %q must be 1 to 100 letters, digits or . _ @ / -", r.Line, r.Team)
	}
	r.Glob = strings.ToLower(r.Glob)
	m.Rules = append(m.Rules, r)
	return nil
}

func (m *Map) check() error {
	if len(m.Rules) == 0 {
		return errors.New("no mapping lines (want repo glob, team)")
	}
	return nil
}

// Team returns the team of the first rule matching "org/repo", false when
// none does.
func (m *Map) Team(full string) (string, bool) {
	full = strings.ToLower(full)
	for _, r := range m.Rules {
		if ok, _ := path.Match(r.Glob, full); ok {
			return r.Team, true
		}
	}
	return "", false
}

// Stats is what Apply did.
type Stats struct {
	Repos   int            // repo nodes in the graph
	Matched int            // repos a rule matched
	Owners  map[string]int // repos with an owner, by source
	Unused  []Rule         // rules that matched no repo
}

// Apply records the mapping on every repo node it matches as
// owner_supplied (attr evidence supplied), then resolves owner_team in
// order (nil: graph.DefaultOwnerOrder). A previous owner_supplied is
// replaced: the latest mapping file wins.
func Apply(g *graph.Graph, m *Map, order []string) Stats {
	st := Stats{}
	used := make([]bool, len(m.Rules))
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Kind != graph.KindRepo {
			continue
		}
		st.Repos++
		delete(n.Attrs, graph.AttrOwnerSupplied)
		if n.AttrEvidence != nil {
			delete(n.AttrEvidence, graph.AttrOwnerSupplied)
		}
		full := strings.TrimPrefix(n.ID, "repo:")
		for j, r := range m.Rules {
			if ok, _ := path.Match(r.Glob, strings.ToLower(full)); !ok {
				continue
			}
			if n.Attrs == nil {
				n.Attrs = map[string]string{}
			}
			n.Attrs[graph.AttrOwnerSupplied] = r.Team
			if n.Evidence != graph.Supplied {
				if n.AttrEvidence == nil {
					n.AttrEvidence = map[string]graph.Evidence{}
				}
				n.AttrEvidence[graph.AttrOwnerSupplied] = graph.Supplied
			}
			used[j] = true
			st.Matched++
			break
		}
	}
	st.Owners = graph.ResolveOwners(g, order)
	for j, u := range used {
		if !u {
			st.Unused = append(st.Unused, m.Rules[j])
		}
	}
	return st
}
