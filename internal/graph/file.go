package graph

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// GzipExt is the file extension that makes gop write a graph (or any --out
// file) gzip-compressed. Reading needs no extension: Open and Load detect
// gzip by its magic bytes.
const GzipExt = ".gz"

// IsGzipPath reports whether path names a file gop writes gzip-compressed.
func IsGzipPath(path string) bool { return strings.HasSuffix(strings.ToLower(path), GzipExt) }

// Write encodes g as JSON: compact by default, two-space indented when
// indent is set (for people reading the file). Load reads both.
func Write(w io.Writer, g *Graph, indent bool) error {
	enc := json.NewEncoder(w)
	if indent {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(g)
}

// Decompress returns a reader of r's content, transparently gunzipped when r
// starts with the gzip magic bytes. The returned closer releases the gzip
// reader (a no-op for plain input) and does not close r.
func Decompress(r io.Reader) (io.Reader, func() error, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	magic, err := br.Peek(2)
	if err != nil || magic[0] != 0x1f || magic[1] != 0x8b {
		// Too short for gzip (or a read error, which the decoder reports).
		return br, func() error { return nil }, nil
	}
	zr, err := gzip.NewReader(br)
	if err != nil {
		return nil, nil, fmt.Errorf("graph: gzip: %w", err)
	}
	return zr, zr.Close, nil
}

// Open opens a graph file for reading, gunzipping it when it is
// gzip-compressed. Close the returned ReadCloser.
func Open(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r, closeZ, err := Decompress(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &openFile{Reader: r, closeZ: closeZ, f: f}, nil
}

type openFile struct {
	io.Reader
	closeZ func() error
	f      *os.File
}

func (o *openFile) Close() error {
	zerr := o.closeZ()
	if err := o.f.Close(); err != nil {
		return err
	}
	return zerr
}
