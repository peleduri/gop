package schema

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// TestStreamMatchesTree: ValidateReader gives the same Result as Validate
// on every fixture, and on fixtures reordered so the stream cannot be used
// or the edges come before the nodes.
func TestStreamMatchesTree(t *testing.T) {
	files, err := filepath.Glob("testdata/*/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("fixtures: %v", err)
	}
	files = append(files, "../../testdata/acme/graph.json")
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		variants := map[string][]byte{"as is": data}
		var top map[string]json.RawMessage
		if json.Unmarshal(data, &top) == nil {
			variants["edges first"] = reorder(top, "schema", "edges", "coverage", "nodes")
			variants["schema last"] = reorder(top, "nodes", "edges", "coverage", "schema")
		}
		for name, d := range variants {
			want, err := Validate(d)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ValidateReader(bytes.NewReader(d))
			if err != nil {
				t.Fatalf("%s %s: %v", f, name, err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Errorf("%s %s: stream result differs\nwant %+v\ngot  %+v", f, name, want, got)
			}
		}
	}
}

// reorder writes the fields of top with the named ones first, in order.
func reorder(top map[string]json.RawMessage, first ...string) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	seen := map[string]bool{}
	write := func(k string) {
		v, ok := top[k]
		if !ok || seen[k] {
			return
		}
		seen[k] = true
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(v)
	}
	for _, k := range first {
		write(k)
	}
	for _, k := range sortedKeys(top) {
		write(k)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func TestStreamInvalidJSON(t *testing.T) {
	for _, d := range []string{
		`{"schema":"gop.graph/v2","nodes":[{"id":"org:a"`,
		`{"schema":"gop.graph/v2","nodes":[]} trailing`,
		`{"schema":"gop.graph/v2","nodes":[],}`,
	} {
		r, err := ValidateReader(strings.NewReader(d))
		if err != nil {
			t.Fatal(err)
		}
		if r.Valid || len(r.Errors) != 1 || r.Errors[0].Pointer != "" || !strings.HasPrefix(r.Errors[0].Message, "not valid JSON") {
			t.Errorf("%q: %+v", d, r)
		}
	}
}

// TestStreamCapsProblems: 100,000 bad edges give MaxProblems listed errors
// and the full count.
func TestStreamCapsProblems(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"schema":"gop.graph/v2","collected_at":"2026-01-01T00:00:00Z","enterprise":"acme","nodes":[{"id":"org:acme","kind":"org","name":"acme","evidence":"live"}],"edges":[`)
	const n = 100000
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"from":"org:acme","to":"repo:acme/r%d","kind":"CAN_PUSH","evidence":"live","source_api":"rest:x","observed_at":"2026-01-01T00:00:00Z"}`, i)
	}
	b.WriteString(`],"coverage":[]}`)
	for _, name := range []string{"stream", "tree"} {
		var r *Result
		var err error
		if name == "stream" {
			r, err = ValidateReader(strings.NewReader(b.String()))
		} else {
			r, err = Validate([]byte(b.String()))
		}
		if err != nil {
			t.Fatal(err)
		}
		if r.Valid || len(r.Errors) != MaxProblems || r.ErrorCount != n {
			t.Errorf("%s: valid %v, %d errors listed, error_count %d; want %d listed of %d", name, r.Valid, len(r.Errors), r.ErrorCount, MaxProblems, n)
		}
	}
}

// genReader writes a valid graph of n repos and n edges as it is read, so
// the document never exists in memory.
func genReader(n int) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		w := bufio.NewWriter(pw)
		fmt.Fprint(w, `{"schema":"gop.graph/v2","collected_at":"2026-01-01T00:00:00Z","enterprise":"acme","nodes":[{"id":"org:acme","kind":"org","name":"acme","evidence":"live"}`)
		for i := range n {
			fmt.Fprintf(w, `,{"id":"repo:acme/r%d","kind":"repo","name":"acme/r%d","evidence":"live","attrs":{"visibility":"private","source_api":"rest:repos"}}`, i, i)
		}
		fmt.Fprint(w, `],"edges":[`)
		for i := range n {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"from":"org:acme","to":"repo:acme/r%d","kind":"CAN_PUSH","evidence":"live","source_api":"rest:collaborators","observed_at":"2026-01-01T00:00:00Z","attrs":{"via":"default_perm"}}`, i)
		}
		fmt.Fprint(w, `],"coverage":[]}`)
		_ = w.Flush()
		_ = pw.Close()
	}()
	return countingReader{pr, new(int64)}
}

type countingReader struct {
	r io.Reader
	n *int64
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	*c.n += int64(n)
	return n, err
}

// liveSampler reads through r and, every step bytes, collects garbage and
// records the live heap: what the reader's consumer holds at that point,
// whatever the collector's pacing.
type liveSampler struct {
	r       io.Reader
	n, next int64
	step    int64
	peak    uint64
}

func (l *liveSampler) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.n += int64(n)
	if l.n >= l.next {
		l.next += l.step
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		l.peak = max(l.peak, m.HeapAlloc)
	}
	return n, err
}

// TestStreamMemory: validating a large graph holds far less than the
// document: the live heap stays under half the input size (the old path
// held several times it). Skipped under the race detector, which inflates
// the heap.
func TestStreamMemory(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("large generated graph; heap sizes are not meaningful under -race")
	}
	l := &liveSampler{r: genReader(200000), step: 4 << 20}
	res, err := ValidateReader(l)
	if err != nil || !res.Valid {
		t.Fatalf("valid %v err %v errors %v", res != nil && res.Valid, err, res)
	}
	t.Logf("input %d MB, peak live heap %d MB", l.n>>20, l.peak>>20)
	if int64(l.peak) > l.n/2 {
		t.Errorf("live heap reached %d bytes for a %d-byte document, want under half", l.peak, l.n)
	}
}
