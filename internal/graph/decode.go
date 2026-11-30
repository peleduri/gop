package graph

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
	"strings"
)

// decodeGraph reads one JSON object into a Graph as a stream: the nodes,
// edges and coverage arrays are decoded one element at a time, so the raw
// document is never held in memory, and repeated strings (node IDs in from
// and to, kinds, evidence, source_api, attrs keys and short values) are
// interned so every copy shares one string. Every other top-level field is
// small and decoded the usual way. Field names match like encoding/json:
// case-insensitively, the last of a repeated field wins.
func decodeGraph(r io.Reader) (*Graph, error) {
	// encoding/json's own v1 options: the same field matching, duplicate
	// key and UTF-8 rules as json.Unmarshal.
	opts := jsonv1.DefaultOptionsV1()
	dec := jsontext.NewDecoder(r, opts)
	t, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	if t.Kind() != '{' {
		return nil, fmt.Errorf("the document is not a JSON object (got %v)", t.Kind())
	}
	var g Graph
	in := interner{}
	var rest bytes.Buffer // the other top-level fields, as a JSON object
	rest.WriteByte('{')
	for dec.PeekKind() != '}' {
		t, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		key := t.String()
		switch {
		case strings.EqualFold(key, "nodes"):
			g.Nodes = nil
			err = decodeArray(dec, key, func() error {
				var n Node
				if err := json.UnmarshalDecode(dec, &n, opts); err != nil {
					return err
				}
				in.node(&n)
				g.Nodes = append(g.Nodes, n)
				return nil
			})
		case strings.EqualFold(key, "edges"):
			g.Edges = nil
			err = decodeArray(dec, key, func() error {
				var e Edge
				if err := json.UnmarshalDecode(dec, &e, opts); err != nil {
					return err
				}
				in.edge(&e)
				g.Edges = append(g.Edges, e)
				return nil
			})
		case strings.EqualFold(key, "coverage"):
			g.Coverage = nil
			err = decodeArray(dec, key, func() error {
				var c Coverage
				if err := json.UnmarshalDecode(dec, &c, opts); err != nil {
					return err
				}
				g.Coverage = append(g.Coverage, c)
				return nil
			})
		default:
			var v jsontext.Value
			if v, err = dec.ReadValue(); err == nil {
				if rest.Len() > 1 {
					rest.WriteByte(',')
				}
				k, _ := jsonv1.Marshal(key)
				rest.Write(k)
				rest.WriteByte(':')
				rest.Write(v)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	if _, err := dec.ReadToken(); err != nil { // }
		return nil, err
	}
	rest.WriteByte('}')
	// The small top-level fields go through the Graph type itself, so their
	// decoding rules stay those of encoding/json; the arrays decoded above
	// are not in rest and are kept.
	nodes, edges, cov := g.Nodes, g.Edges, g.Coverage
	if err := jsonv1.Unmarshal(rest.Bytes(), &g); err != nil {
		return nil, err
	}
	g.Nodes, g.Edges, g.Coverage = nodes, edges, cov
	return &g, nil
}

// decodeArray reads a JSON array (or null) element by element.
func decodeArray(dec *jsontext.Decoder, key string, elem func() error) error {
	t, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch t.Kind() {
	case 'n':
		return nil
	case '[':
	default:
		return fmt.Errorf("%s: want an array, got %v", key, t.Kind())
	}
	for dec.PeekKind() != ']' {
		if dec.PeekKind() == jsontext.KindInvalid {
			_, err := dec.ReadToken()
			return fmt.Errorf("%s: %w", key, err)
		}
		if err := elem(); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	_, err = dec.ReadToken() // ]
	return err
}

// interner shares one copy of each repeated string.
type interner map[string]string

// maxInterned bounds the attrs values interned: long values (file lists,
// notes) are rarely repeated.
const maxInterned = 64

func (in interner) s(v string) string {
	if v == "" {
		return ""
	}
	if c, ok := in[v]; ok {
		return c
	}
	in[v] = v
	return v
}

func (in interner) attrs(m map[string]string) {
	for k, v := range m {
		if len(v) <= maxInterned {
			v = in.s(v)
		}
		// The interned key equals k, so this replaces the entry (key
		// and value) and never adds one while ranging.
		m[in.s(k)] = v
	}
}

func (in interner) node(n *Node) {
	n.ID = in.s(n.ID)
	n.Kind = NodeKind(in.s(string(n.Kind)))
	n.Evidence = Evidence(in.s(string(n.Evidence)))
	in.attrs(n.Attrs)
	for k, v := range n.AttrEvidence {
		n.AttrEvidence[in.s(k)] = Evidence(in.s(string(v)))
	}
}

func (in interner) edge(e *Edge) {
	e.From = in.s(e.From)
	e.To = in.s(e.To)
	e.Kind = EdgeKind(in.s(string(e.Kind)))
	e.Evidence = Evidence(in.s(string(e.Evidence)))
	e.SourceAPI = in.s(e.SourceAPI)
	in.attrs(e.Attrs)
}
