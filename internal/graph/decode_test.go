package graph

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unsafe"
)

// TestDecodeMatchesEncodingJSON: the streaming decoder gives the graph
// json.Unmarshal gives, on generated graphs and on documents with odd but
// accepted shapes.
func TestDecodeMatchesEncodingJSON(t *testing.T) {
	var docs []string
	for _, seed := range []uint64{1, 2, 3, 4} {
		b, err := json.Marshal(genGraph(propRand(seed), 30))
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, string(b))
	}
	docs = append(docs,
		`{}`,
		`{"schema":"gop.graph/v2","nodes":null,"edges":null,"coverage":null}`,
		`{"Schema":"gop.graph/v2","NODES":[{"id":"org:a","kind":"org"}],"Edges":[{"from":"a","to":"b","kind":"USES","evidence":"live"}]}`,
		`{"nodes":[{"id":"x"}],"nodes":[{"id":"y"}],"unknown":{"a":[1,2]},"partial":true}`,
		`{"edges":[{"from":"a","to":"b","kind":"USES","evidence":"live","attrs":{"ref_kind":"tag","k":"`+strings.Repeat("v", 100)+`"}}]}`,
		` {"org_collected_at":{"acme":"2026-01-01T00:00:00Z"},"audit_retention_days":90} `,
	)
	for _, d := range docs {
		var want Graph
		if err := json.Unmarshal([]byte(d), &want); err != nil {
			t.Fatalf("%.80s: %v", d, err)
		}
		got, err := decodeGraph(strings.NewReader(d))
		if err != nil {
			t.Fatalf("%.80s: %v", d, err)
		}
		if !reflect.DeepEqual(&want, got) {
			t.Errorf("%.80s: streaming decode differs from json.Unmarshal", d)
		}
	}
	for _, bad := range []string{``, `[]`, `{"nodes":{}}`, `{"nodes":[{"id":1}]}`, `{"edges":[`, `{"schema":5}`, `{"nodes":[]`} {
		if _, err := decodeGraph(strings.NewReader(bad)); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

// TestDecodeInterns: edge endpoints share the node ID strings.
func TestDecodeInterns(t *testing.T) {
	b, err := json.Marshal(genEnterprise(1, 2, 20, 5, 5))
	if err != nil {
		t.Fatal(err)
	}
	g, err := Load(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, n := range g.Nodes {
		ids[n.ID] = n.ID
	}
	shared := 0
	for _, e := range g.Edges {
		if id, ok := ids[e.From]; ok && unsafeSameString(id, e.From) {
			shared++
		}
	}
	if shared == 0 {
		t.Error("no edge shares its from string with the node")
	}
}

func unsafeSameString(a, b string) bool {
	return len(a) == len(b) && (len(a) == 0 || unsafe.StringData(a) == unsafe.StringData(b))
}
