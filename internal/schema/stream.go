package schema

import (
	"bufio"
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"strconv"
	"strings"
)

// MaxProblems caps the errors, and separately the warnings, a Result lists.
// The full counts are in ErrorCount and WarningCount.
const MaxProblems = 1000

// streamed are the top-level arrays ValidateReader checks one element at a
// time.
var streamed = map[string]bool{"nodes": true, "edges": true, "coverage": true}

// peekSize is how much of the input ValidateReader reads ahead to decide
// whether it can stream: the document must be an object whose first field
// is "schema" with a known version, as gop writes it.
const peekSize = 4096

// ValidateReader is Validate on a stream: it reads the nodes, edges and
// coverage arrays one element at a time and keeps only what the cross-checks
// need (the node IDs, the coverage scopes and the not_visible facts), so
// memory stays well below the size of the document. A document that does not
// start with its "schema" field is read whole and validated like Validate.
// Errors and warnings are capped at MaxProblems each.
func ValidateReader(r io.Reader) (*Result, error) {
	br := bufio.NewReaderSize(r, peekSize)
	head, _ := br.Peek(peekSize)
	if !streamable(head) {
		data, err := io.ReadAll(br)
		if err != nil {
			return nil, err
		}
		return Validate(data)
	}
	res, err := validateStream(br)
	var se schemaError
	switch {
	case errors.As(err, &se):
		return nil, se.err
	case err != nil:
		// As Validate: a document that is not JSON gets that one error.
		msg := err.Error()
		if errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(msg, "unexpected EOF") {
			msg = "unexpected end of JSON input" // json.Unmarshal's words
		}
		return &Result{Errors: []Problem{{Pointer: "", Message: "not valid JSON: " + msg}}, Warnings: []Problem{}}, nil
	}
	return res, nil
}

// schemaError is a broken embedded schema, the one error ValidateReader
// returns instead of reporting.
type schemaError struct{ err error }

func (e schemaError) Error() string { return e.err.Error() }

// streamable reports whether the document starts `{"schema": "<known>"`.
func streamable(head []byte) bool {
	dec := jsontext.NewDecoder(bytes.NewReader(head))
	if t, err := dec.ReadToken(); err != nil || t.Kind() != '{' {
		return false
	}
	if t, err := dec.ReadToken(); err != nil || t.Kind() != '"' || t.String() != "schema" {
		return false
	}
	t, err := dec.ReadToken()
	if err != nil || t.Kind() != '"' {
		return false
	}
	_, known := Known[t.String()]
	return known
}

func validateStream(r io.Reader) (*Result, error) {
	opts := jsonv1.DefaultOptionsV1()
	dec := jsontext.NewDecoder(r, opts)
	if _, err := dec.ReadToken(); err != nil { // {
		return nil, err
	}
	top := map[string]any{} // every field, with the streamed arrays left empty
	ck := newChecker()
	var c *compiled
	for dec.PeekKind() != '}' {
		if dec.PeekKind() == jsontext.KindInvalid {
			_, err := dec.ReadToken()
			return nil, err
		}
		t, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		key := t.String()
		if c == nil {
			// The first field is "schema" with a known version (streamable).
			var v any
			if err := json.UnmarshalDecode(dec, &v, opts); err != nil {
				return nil, err
			}
			top[key] = v
			version, _ := v.(string)
			if c, err = compiledFor(version); err != nil {
				return nil, schemaError{err}
			}
			ck.version = version
			continue
		}
		items, ok := c.arrayItems(key)
		if !streamed[key] || !ok || dec.PeekKind() != '[' {
			var v any
			if err := json.UnmarshalDecode(dec, &v, opts); err != nil {
				return nil, err
			}
			top[key] = v
			continue
		}
		top[key] = []any{}
		if _, err := dec.ReadToken(); err != nil { // [
			return nil, err
		}
		for i := 0; dec.PeekKind() != ']'; i++ {
			if dec.PeekKind() == jsontext.KindInvalid {
				_, err := dec.ReadToken()
				return nil, err
			}
			var v any
			if err := json.UnmarshalDecode(dec, &v, opts); err != nil {
				return nil, err
			}
			ptr := "/" + key + "/" + strconv.Itoa(i)
			ck.errors.add(c.validate(items, v, ptr)...)
			obj, _ := v.(map[string]any)
			switch key {
			case "nodes":
				ck.node(i, obj)
			case "edges":
				ck.edge(i, obj)
			case "coverage":
				ck.coverage(obj)
			}
		}
		if _, err := dec.ReadToken(); err != nil { // ]
			return nil, err
		}
		if key == "nodes" {
			ck.nodesDone = true
		}
	}
	if _, err := dec.ReadToken(); err != nil { // }
		return nil, err
	}
	// Anything after the object is ignored, as json.Unmarshal would reject
	// it: read it to report trailing garbage the same way.
	if _, err := dec.ReadToken(); err != io.EOF {
		if err == nil {
			err = errors.New("invalid character after top-level value")
		}
		return nil, err
	}
	ck.errors.add(c.validate(c.root, top, "")...)
	return ck.result(top), nil
}

// arrayItems returns the items schema of a top-level array property.
func (c *compiled) arrayItems(key string) (any, bool) {
	root, _ := c.root.(map[string]any)
	props, _ := root["properties"].(map[string]any)
	p, _ := props[key].(map[string]any)
	if p["type"] != "array" {
		return nil, false
	}
	items, ok := p["items"]
	return items, ok
}
