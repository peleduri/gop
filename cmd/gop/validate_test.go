package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/schema"
)

// TestValidateCapsErrors: a graph with more than schema.MaxProblems errors
// lists the first ones, says how many more there are, and exits invalid.
func TestValidateCapsErrors(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"schema":"gop.graph/v2","collected_at":"2026-01-01T00:00:00Z","enterprise":"acme","nodes":[{"id":"org:acme","kind":"org","name":"acme","evidence":"live"}],"edges":[`)
	const n = 1500
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"from":"org:acme","to":"repo:acme/r%d","kind":"CAN_PUSH","evidence":"live","source_api":"rest:x","observed_at":"2026-01-01T00:00:00Z"}`, i)
	}
	b.WriteString(`],"coverage":[]}`)
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runApp(t, nil, nil, "validate", "--graph", path)
	if r.code != exitRuntime || !strings.Contains(r.stdout, fmt.Sprintf(": invalid (gop.graph/v2, %d errors, 0 warnings)", n)) ||
		!strings.Contains(r.stdout, fmt.Sprintf("... %d more errors not listed (the first %d are)", n-schema.MaxProblems, schema.MaxProblems)) ||
		!strings.Contains(r.stderr, fmt.Sprintf("is invalid (%d errors)", n)) {
		t.Fatalf("validate: code %d stderr %q stdout head %q", r.code, r.stderr, r.stdout[:min(len(r.stdout), 200)])
	}
	if got := strings.Count(r.stdout, "\nerror   /edges/"); got != schema.MaxProblems {
		t.Errorf("%d errors listed, want %d", got, schema.MaxProblems)
	}
	j := runApp(t, nil, nil, "validate", "--graph", path, "--format", "json")
	var res schema.Result
	if err := json.Unmarshal([]byte(j.stdout), &res); err != nil {
		t.Fatal(err)
	}
	if res.Valid || len(res.Errors) != schema.MaxProblems || res.ErrorCount != n {
		t.Errorf("json: valid %v, %d errors, error_count %d", res.Valid, len(res.Errors), res.ErrorCount)
	}
}
