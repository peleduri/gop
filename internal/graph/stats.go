package graph

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
)

// Stats says what fills a serialized graph: bytes and counts by section,
// node kind, edge kind, field, attrs key and source_api. Every byte of the
// JSON document is counted once in Sections (separators and whitespace
// between elements go with the element that follows them), so the sections
// add up to JSONBytes.
type Stats struct {
	// JSONBytes is the size of the JSON document (after gunzip for a
	// compressed file).
	JSONBytes int64 `json:"json_bytes"`
	// FileBytes is the size of the file on disk, when the caller read one
	// (smaller than JSONBytes for a gzip-compressed file).
	FileBytes int64 `json:"file_bytes,omitempty"`
	// Sections: nodes, edges, coverage and "other" (every other top-level
	// field and the document's own punctuation).
	Sections []StatCount `json:"sections"`
	// NodeKinds and EdgeKinds split the nodes and edges sections by kind.
	NodeKinds []StatCount `json:"node_kinds"`
	EdgeKinds []StatCount `json:"edge_kinds"`
	// NodeFields and EdgeFields split the nodes and edges sections by field
	// ("from", "observed_at", ...): Count is how many elements have the
	// field, Bytes the bytes of `"field":value,` summed over them.
	NodeFields []StatCount `json:"node_fields"`
	EdgeFields []StatCount `json:"edge_fields"`
	// AttrKeys splits the attrs of nodes and edges by key, as
	// `"key":"value",` bytes; the StatTop largest, then "(other)".
	AttrKeys []StatCount `json:"attr_keys"`
	// SourceAPIs counts edges by source_api, with the bytes of their
	// source_api fields. Only the StatTop largest are listed; the rest are
	// summed in one "(other)" row.
	SourceAPIs []StatCount `json:"source_apis"`
	// Coverage counts coverage entries by fact.
	Coverage []StatCount `json:"coverage"`
}

// StatCount is one row of Stats.
type StatCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Bytes int64  `json:"bytes"`
}

// StatTop is how many attrs key and source_api rows Stats lists before
// "(other)".
const StatTop = 20

type statAcc map[string]*StatCount

func (a statAcc) add(name string, n int64) {
	c := a[name]
	if c == nil {
		c = &StatCount{Name: name}
		a[name] = c
	}
	c.Count++
	c.Bytes += n
}

// rows returns the rows by bytes, largest first (then name); with top > 0
// only the top largest, the rest summed into "(other)".
func (a statAcc) rows(top int) []StatCount {
	out := make([]StatCount, 0, len(a))
	for _, c := range a {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Name < out[j].Name
	})
	if top > 0 && len(out) > top {
		rest := StatCount{Name: "(other)"}
		for _, c := range out[top:] {
			rest.Count += c.Count
			rest.Bytes += c.Bytes
		}
		out = append(out[:top], rest)
	}
	return out
}

// ComputeStats reads a serialized graph (plain or gzip-compressed JSON) as a
// stream and says what fills it. It needs a JSON object with nodes, edges
// and coverage arrays, but does not validate the elements (gop validate does).
func ComputeStats(r io.Reader) (*Stats, error) {
	r, closeZ, err := Decompress(r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = closeZ() }()
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("graph: stats: %w", err)
	} else if t != json.Delim('{') {
		return nil, errors.New("graph: stats: the document is not a JSON object")
	}
	// pos is the end of the bytes counted so far; take counts the bytes up
	// to the decoder's position. More skips whitespace, so positions are
	// taken from where the last count ended, never from a More call.
	var pos int64
	take := func() int64 { o := dec.InputOffset(); n := o - pos; pos = o; return n }
	other := take() // the opening brace and any whitespace before it
	sections := statAcc{}
	nodeKinds, edgeKinds := statAcc{}, statAcc{}
	nodeFields, edgeFields := statAcc{}, statAcc{}
	attrKeys, sources, coverage := statAcc{}, statAcc{}, statAcc{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("graph: stats: %w", err)
		}
		key, _ := t.(string)
		switch key {
		case "nodes", "edges", "coverage":
			if t, err := dec.Token(); err != nil {
				return nil, fmt.Errorf("graph: stats: %s: %w", key, err)
			} else if t == nil {
				other += take()
				continue // null: an empty section
			} else if t != json.Delim('[') {
				return nil, fmt.Errorf("graph: stats: %s is not an array", key)
			}
			other += take()
			for dec.More() {
				var raw json.RawMessage
				if err := dec.Decode(&raw); err != nil {
					return nil, fmt.Errorf("graph: stats: %s: %w", key, err)
				}
				n := take()
				sections.add(key, n)
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(raw, &fields) // a non-object element counts in its section only
				switch key {
				case "nodes":
					nodeKinds.add(rawString(fields["kind"]), n)
					addFields(nodeFields, attrKeys, fields)
				case "edges":
					edgeKinds.add(rawString(fields["kind"]), n)
					addFields(edgeFields, attrKeys, fields)
					if src, ok := fields["source_api"]; ok {
						sources.add(rawString(src), fieldBytes("source_api", src))
					}
				case "coverage":
					coverage.add(rawString(fields["fact"]), n)
				}
			}
			if _, err := dec.Token(); err != nil { // ]
				return nil, fmt.Errorf("graph: stats: %s: %w", key, err)
			}
			other += take()
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, fmt.Errorf("graph: stats: %s: %w", key, err)
			}
			other += take()
		}
	}
	if _, err := dec.Token(); err != nil { // }
		return nil, fmt.Errorf("graph: stats: %w", err)
	}
	other += take()
	rest, err := io.Copy(io.Discard, dec.Buffered())
	if err != nil {
		return nil, err
	}
	tail, err := io.Copy(io.Discard, r)
	if err != nil {
		return nil, fmt.Errorf("graph: stats: %w", err)
	}
	st := &Stats{
		NodeKinds: nodeKinds.rows(0), EdgeKinds: edgeKinds.rows(0),
		NodeFields: nodeFields.rows(0), EdgeFields: edgeFields.rows(0),
		AttrKeys: attrKeys.rows(StatTop), SourceAPIs: sources.rows(StatTop), Coverage: coverage.rows(0),
	}
	for _, s := range []string{"nodes", "edges", "coverage"} {
		c := StatCount{Name: s}
		if a := sections[s]; a != nil {
			c = *a
		}
		st.Sections = append(st.Sections, c)
	}
	// Whitespace after the closing brace belongs to the document too.
	other += rest + tail
	st.Sections = append(st.Sections, StatCount{Name: "other", Count: 1, Bytes: other})
	for _, c := range st.Sections {
		st.JSONBytes += c.Bytes
	}
	return st, nil
}

// addFields counts each field of a node or edge, and each attrs key.
func addFields(fields, attrs statAcc, obj map[string]json.RawMessage) {
	for k, v := range obj {
		fields.add(k, fieldBytes(k, v))
		if k != "attrs" {
			continue
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(v, &m) == nil {
			for ak, av := range m {
				attrs.add(ak, fieldBytes(ak, av))
			}
		}
	}
}

// fieldBytes is the compact size of `"key":value,`.
func fieldBytes(key string, v json.RawMessage) int64 {
	return int64(len(key) + 4 + len(v))
}

func rawString(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) != nil || s == "" {
		return "(none)"
	}
	return s
}
