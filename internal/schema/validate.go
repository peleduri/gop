// Package schema validates graph.json against the published JSON Schema
// (schema/gop.graph.v2.schema.json, or v1 for older documents) plus the cross-references a schema can't
// express. Validation is opt-in: graph.Load does not call it.
package schema

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/peleduri/gop/internal/graph"
	pub "github.com/peleduri/gop/schema"
)

// Problem is one finding, located by its JSON pointer (RFC 6901; "" is the
// document root).
type Problem struct {
	Pointer string `json:"pointer"`
	Message string `json:"message"`
}

func (p Problem) String() string {
	ptr := p.Pointer
	if ptr == "" {
		ptr = "(root)"
	}
	return ptr + ": " + p.Message
}

// Result is the outcome of Validate. Errors make the graph invalid; warnings
// do not.
type Result struct {
	Schema string `json:"schema,omitempty"`
	Valid  bool   `json:"valid"`
	// Partial and PartialReason repeat the graph's top-level fields: a
	// partial graph (a collection that stopped early) is valid, and also
	// gets a warning at /partial.
	Partial       bool      `json:"partial,omitempty"`
	PartialReason string    `json:"partial_reason,omitempty"`
	Errors        []Problem `json:"errors"`
	Warnings      []Problem `json:"warnings"`
	// ErrorCount and WarningCount are the full counts when there were more
	// than MaxProblems errors or warnings, which Errors and Warnings then
	// cut; 0 otherwise.
	ErrorCount   int `json:"error_count,omitempty"`
	WarningCount int `json:"warning_count,omitempty"`
}

// Known maps each schema version gop understands to its JSON Schema document.
var Known = map[string][]byte{
	graph.SchemaVersion: pub.GraphV2,
	graph.SchemaV1:      pub.GraphV1,
}

// KnownVersions returns the supported schema versions, sorted.
func KnownVersions() []string { return sortedKeys(Known) }

var (
	compileMu sync.Mutex
	compiledV = map[string]*compiled{}
)

func compiledFor(version string) (*compiled, error) {
	compileMu.Lock()
	defer compileMu.Unlock()
	if c, ok := compiledV[version]; ok {
		return c, nil
	}
	c, err := compile(Known[version])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", version, err)
	}
	compiledV[version] = c
	return c, nil
}

// Validate checks a serialized graph:
//   - the document is JSON and its "schema" field names a known version;
//   - it conforms to that version's JSON Schema;
//   - every edge endpoint is declared as a node;
//   - every supplied edge names its file (attrs.file and a "supplied:" source_api);
//   - every not_visible fact has a coverage entry for its scope (warning),
//     except an undecided CAN_ASSUME match, which carries attrs.reason instead.
//
// The returned error is only for a broken embedded schema; problems with the
// graph itself are reported in the Result, at most MaxProblems errors and
// MaxProblems warnings (ErrorCount and WarningCount then give the totals).
// ValidateReader does the same checks as a stream.
func Validate(data []byte) (*Result, error) {
	r := &Result{Errors: []Problem{}, Warnings: []Problem{}}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		r.Errors = append(r.Errors, Problem{Pointer: "", Message: "not valid JSON: " + err.Error()})
		return r, nil
	}
	top, ok := doc.(map[string]any)
	if !ok {
		r.Errors = append(r.Errors, Problem{Pointer: "", Message: "must be a JSON object, got " + typeOf(doc)})
		return r, nil
	}
	version, _ := top["schema"].(string)
	if _, known := Known[version]; !known {
		msg := fmt.Sprintf("unknown schema version %s (known: %v)", show(top["schema"]), KnownVersions())
		if _, present := top["schema"]; !present {
			msg = fmt.Sprintf("missing required field \"schema\" (known versions: %v)", KnownVersions())
		}
		r.Errors = append(r.Errors, Problem{Pointer: "/schema", Message: msg})
		return r, nil
	}
	r.Schema = version
	c, err := compiledFor(version)
	if err != nil {
		return nil, err
	}
	ck := newChecker()
	ck.version = version
	ck.errors.add(c.validate(c.root, doc, "")...)
	nodes := objects(top["nodes"])
	for i, n := range nodes {
		ck.node(i, n)
	}
	ck.nodesDone = true
	for _, cv := range objects(top["coverage"]) {
		ck.coverage(cv)
	}
	for i, e := range objects(top["edges"]) {
		ck.edge(i, e)
	}
	return ck.result(top), nil
}

func objects(v any) []map[string]any {
	list, _ := v.([]any)
	out := make([]map[string]any, len(list))
	for i, x := range list {
		out[i], _ = x.(map[string]any)
	}
	return out
}

// workflowRepo returns "repo:O/R" for "workflow:O/R/<path>": coverage on a
// repo also covers the workflows in it. "" for any other ID.
func workflowRepo(id string) string {
	rest, ok := strings.CutPrefix(id, "workflow:")
	if !ok {
		return ""
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 3 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return "repo:" + parts[0] + "/" + parts[1]
}

func scopeHint(id string) string {
	if org := graph.OrgOf(id); org != "" && org != id {
		if r := workflowRepo(id); r != "" {
			return fmt.Sprintf("%q, %q or %q", id, r, org)
		}
		return fmt.Sprintf("%q or %q", id, org)
	}
	return fmt.Sprintf("%q", id)
}

// sortProblems orders problems by pointer, comparing array indexes as numbers
// so /edges/2 comes before /edges/10.
func sortProblems(ps []Problem) {
	sort.SliceStable(ps, func(i, j int) bool { return pointerLess(ps[i].Pointer, ps[j].Pointer) })
}

func pointerLess(a, b string) bool {
	at, bt := strings.Split(a, "/"), strings.Split(b, "/")
	for k := 0; k < len(at) && k < len(bt); k++ {
		if at[k] == bt[k] {
			continue
		}
		ai, aerr := strconv.Atoi(at[k])
		bi, berr := strconv.Atoi(bt[k])
		if aerr == nil && berr == nil {
			return ai < bi
		}
		return at[k] < bt[k]
	}
	return len(at) < len(bt)
}
