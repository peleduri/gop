package graph

import (
	"bytes"
	"compress/gzip"
	"reflect"
	"strings"
	"testing"
)

func encodeGraph(t *testing.T, g *Graph, indent, gz bool) []byte {
	t.Helper()
	var b bytes.Buffer
	if !gz {
		if err := Write(&b, g, indent); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	zw := gzip.NewWriter(&b)
	if err := Write(zw, g, indent); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestLoadRoundTripForms: compact, indented and gzip-compressed files of the
// same graph load to equal graphs, and their stats agree.
func TestLoadRoundTripForms(t *testing.T) {
	graphs := []*Graph{genEnterprise(3, 3, 120, 20, 30)}
	for _, seed := range []uint64{1, 2, 3, 5, 8, 13} {
		graphs = append(graphs, genGraph(propRand(seed), 40))
	}
	for i, g := range graphs {
		var want *Graph
		plain := map[bool]int64{} // stats total by indent, from the plain file
		for _, form := range []struct {
			name       string
			indent, gz bool
		}{{"compact", false, false}, {"indented", true, false}, {"compact.gz", false, true}, {"indented.gz", true, true}} {
			data := encodeGraph(t, g, form.indent, form.gz)
			got, err := Load(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("graph %d %s: %v", i, form.name, err)
			}
			if want == nil {
				want = got
			} else if !reflect.DeepEqual(want, got) {
				t.Fatalf("graph %d %s: loads to a different graph than compact", i, form.name)
			}
			st, err := ComputeStats(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("graph %d %s: stats: %v", i, form.name, err)
			}
			if !form.gz {
				plain[form.indent] = st.JSONBytes
				if st.JSONBytes != int64(len(data)) {
					t.Errorf("graph %d %s: stats total %d, file %d bytes", i, form.name, st.JSONBytes, len(data))
				}
			} else if st.JSONBytes != plain[form.indent] {
				t.Errorf("graph %d %s: stats total %d, want the uncompressed %d", i, form.name, st.JSONBytes, plain[form.indent])
			}
			checkStatCounts(t, g, st)
		}
	}
}

func checkStatCounts(t *testing.T, g *Graph, st *Stats) {
	t.Helper()
	var sum int64
	count := map[string]int{}
	for _, s := range st.Sections {
		sum += s.Bytes
		count[s.Name] = s.Count
	}
	if sum != st.JSONBytes {
		t.Errorf("sections sum to %d, total %d", sum, st.JSONBytes)
	}
	if count["nodes"] != len(g.Nodes) || count["edges"] != len(g.Edges) || count["coverage"] != len(g.Coverage) {
		t.Errorf("section counts %v, graph has %d nodes, %d edges, %d coverage", count, len(g.Nodes), len(g.Edges), len(g.Coverage))
	}
	kinds := 0
	for _, k := range st.EdgeKinds {
		kinds += k.Count
	}
	if kinds != len(g.Edges) {
		t.Errorf("edge kinds count %d edges, want %d", kinds, len(g.Edges))
	}
}

// TestCompactSmaller: the default form is compact and loads like the indented one.
func TestCompactSmaller(t *testing.T) {
	g := genEnterprise(1, 4, 400, 40, 60)
	c, i := encodeGraph(t, g, false, false), encodeGraph(t, g, true, false)
	if bytes.Contains(bytes.TrimSpace(c), []byte("\n")) {
		t.Error("compact output has newlines")
	}
	if len(c) >= len(i)*3/4 {
		t.Errorf("compact %d bytes, indented %d: want at least 25%% smaller", len(c), len(i))
	}
}

func TestStatsOtherFieldsAndErrors(t *testing.T) {
	doc := ` {"schema":"gop.graph/v2","nodes":null,"edges":[{"from":"a","to":"b","kind":"USES","source_api":"rest:x","attrs":{"ref_kind":"tag"}}],"x":[1,2]} ` + "\n"
	st, err := ComputeStats(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if st.JSONBytes != int64(len(doc)) {
		t.Errorf("total %d, want %d", st.JSONBytes, len(doc))
	}
	if len(st.AttrKeys) != 1 || st.AttrKeys[0].Name != "ref_kind" || len(st.SourceAPIs) != 1 || st.SourceAPIs[0].Name != "rest:x" {
		t.Errorf("attrs %v sources %v", st.AttrKeys, st.SourceAPIs)
	}
	// Whitespace before a closing bracket or a comma is counted too.
	for _, d := range []string{"{\n \"a\": 1\n}", "{\n \"nodes\": [\n {\"kind\":\"x\"}\n ]\n}", "{\n \"nodes\": null\n}",
		"{\"nodes\":[{\"kind\":\"x\"} ,\n {\"kind\":\"y\"}]}"} {
		st, err := ComputeStats(strings.NewReader(d))
		if err != nil || st.JSONBytes != int64(len(d)) {
			t.Errorf("%q: total %v, want %d (err %v)", d, st, len(d), err)
		}
	}
	for _, bad := range []string{``, `[]`, `{"nodes":{}}`, `{"edges":[1,`, `{"nodes":[]`} {
		if _, err := ComputeStats(strings.NewReader(bad)); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestStatsTopRows(t *testing.T) {
	a := statAcc{}
	for i := range StatTop + 5 {
		a.add(strings.Repeat("k", i+1), int64(i+1))
	}
	rows := a.rows(StatTop)
	if len(rows) != StatTop+1 || rows[StatTop].Name != "(other)" || rows[StatTop].Count != 5 || rows[StatTop].Bytes != 15 {
		t.Errorf("rows %v", rows)
	}
}

func TestLoadBadGzip(t *testing.T) {
	if _, err := Load(bytes.NewReader([]byte{0x1f, 0x8b, 0, 0})); err == nil {
		t.Error("truncated gzip: want an error")
	}
	if !IsGzipPath("x/graph.JSON.GZ") || IsGzipPath("graph.json") {
		t.Error("IsGzipPath")
	}
}
