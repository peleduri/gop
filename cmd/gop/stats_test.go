package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/collect"
	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/mcpserver"
)

// TestGzipGraphFiles: gop demo --out *.gz writes gzip, every reader takes
// it (validate, report, stdin), and the default output is compact.
func TestGzipGraphFiles(t *testing.T) {
	dir := t.TempDir()
	gz := filepath.Join(dir, "graph.json.gz")
	plain := filepath.Join(dir, "graph.json")
	indented := filepath.Join(dir, "indented.json")
	for _, args := range [][]string{
		{"demo", "--out", gz}, {"demo", "--out", plain}, {"demo", "--out", indented, "--indent"},
	} {
		if r := runApp(t, nil, nil, args...); r.code != exitOK {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	zb, err := os.ReadFile(gz)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	ib, err := os.ReadFile(indented)
	if err != nil {
		t.Fatal(err)
	}
	if len(zb) < 2 || zb[0] != 0x1f || zb[1] != 0x8b {
		t.Fatal("graph.json.gz is not gzip")
	}
	if bytes.Count(pb, []byte("\n")) != 1 || len(pb) >= len(ib) {
		t.Errorf("default output is not compact: %d lines, %d bytes (indented %d)", bytes.Count(pb, []byte("\n")), len(pb), len(ib))
	}
	for _, p := range []string{gz, plain, indented} {
		v := runApp(t, nil, nil, "validate", "--graph", p)
		if v.code != exitOK || !strings.Contains(v.stdout, ": valid (gop.graph/v2, 0 errors, 0 warnings)") {
			t.Errorf("validate %s: %+v", p, v)
		}
	}
	md := runApp(t, nil, nil, "report", "--graph", gz, "--format", "md", "--out", "-")
	want := runApp(t, nil, nil, "report", "--graph", plain, "--format", "md", "--out", "-")
	if md.code != exitOK || md.stdout != want.stdout {
		t.Errorf("report from gzip differs from report from plain (code %d)", md.code)
	}
	// stdin
	var out, errb bytes.Buffer
	a := &app{stdin: bytes.NewReader(zb), stdout: &out, stderr: &errb, getenv: func(string) string { return "" },
		collect: func(context.Context, collect.Config) (*graph.Graph, error) { t.Fatal("collect"); return nil, nil },
		serve:   func(context.Context, mcpserver.Loader, string, mcpserver.ServerOptions) error { return nil }}
	if code := a.run([]string{"report", "--graph", "-", "--format", "md", "--out", "-"}); code != exitOK || out.String() != want.stdout {
		t.Errorf("report from gzip stdin: code %d stderr %q", code, errb.String())
	}
}

// TestValidateStats: --stats adds what fills the file, and its total is the
// JSON size of the file, compressed or not.
func TestValidateStats(t *testing.T) {
	dir := t.TempDir()
	gz := filepath.Join(dir, "graph.json.gz")
	plain := filepath.Join(dir, "graph.json")
	for _, p := range []string{gz, plain} {
		if r := runApp(t, nil, nil, "demo", "--out", p); r.code != exitOK {
			t.Fatalf("demo: %+v", r)
		}
	}
	fi, err := os.Stat(plain)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{plain, gz} {
		r := runApp(t, nil, nil, "validate", "--graph", p, "--stats", "--format", "json")
		if r.code != exitOK {
			t.Fatalf("validate --stats %s: %+v", p, r)
		}
		var got struct {
			Valid bool         `json:"valid"`
			Stats *graph.Stats `json:"stats"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
			t.Fatal(err)
		}
		if !got.Valid || got.Stats == nil || got.Stats.JSONBytes != fi.Size() {
			t.Fatalf("%s: valid %v stats %+v, want json_bytes %d", p, got.Valid, got.Stats, fi.Size())
		}
		if (p == gz) != (got.Stats.FileBytes < got.Stats.JSONBytes) {
			t.Errorf("%s: file_bytes %d json_bytes %d", p, got.Stats.FileBytes, got.Stats.JSONBytes)
		}
	}
	r := runApp(t, nil, nil, "validate", "--graph", gz, "--stats")
	for _, want := range []string{"what fills the graph (", "bytes on disk", "edge kind", "CAN_PUSH", "edge field", "observed_at", "source_api", "attrs key"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("validate --stats text lacks %q:\n%s", want, r.stdout)
		}
	}
	if r := runApp(t, nil, nil, "validate", "--graph", plain, "--format", "json"); strings.Contains(r.stdout, `"stats"`) {
		t.Error("stats without --stats")
	}
}

func TestCommas(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -1234: "-1,234"} {
		if got := commas(n); got != want {
			t.Errorf("commas(%d) = %q, want %q", n, got, want)
		}
	}
}
