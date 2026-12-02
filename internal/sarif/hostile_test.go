package sarif

import (
	"bytes"
	"net/url"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/sanitize"
	"github.com/peleduri/gop/internal/testutil"
)

// hostileFixtures are the graphs the hostile-name tests swap names into:
// acme for GOP001 and GOP002, the others for the agent and review-bypass
// rules. Each uses the acme-app/web, identity:bob and release.yml names.
var hostileFixtures = []string{
	fixture,
	"../../testdata/agents/graph.json",
	"../../testdata/botmerge/graph.json",
	"../../testdata/botmerge-script/graph.json",
}

func swapped(t *testing.T, path string, swap func([]byte) []byte) *graph.Graph {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	g, err := graph.Load(bytes.NewReader(swap(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// graphText is every node ID, edge end and attribute value of g, one per
// line: a decoded uri must be a part of it.
func graphText(g *graph.Graph) string {
	var b strings.Builder
	for _, n := range g.Nodes {
		b.WriteString(n.ID + "\n")
		for _, v := range n.Attrs {
			b.WriteString(v + "\n")
		}
	}
	for _, e := range g.Edges {
		b.WriteString(e.From + "\n" + e.To + "\n")
		for _, v := range e.Attrs {
			b.WriteString(v + "\n")
		}
	}
	return b.String()
}

// longestRun is the length of the longest run of c in s.
func longestRun(s string, c rune) int {
	best, n := 0, 0
	for _, r := range s {
		if r == c {
			n++
			best = max(best, n)
		} else {
			n = 0
		}
	}
	return best
}

// TestHostileNamesSARIF builds the SARIF log over graphs with attacker-written
// repo, login and workflow file names (the structural and the semantic
// corpus): no message holds a raw control, bidi, zero-width or tag
// character, a line break, a live Markdown link or an uncapped name, every
// artifactLocation.uri is a relative reference that decodes back to a path
// in the graph, the written file holds no raw unsafe character, and the log
// stays valid SARIF.
func TestHostileNamesSARIF(t *testing.T) {
	schema := loadSARIFSchema(t)
	corpora := map[string]func([]byte) []byte{"hostile": testutil.HostileGraphJSON, "semantic": testutil.SemanticGraphJSON}
	for corpus, swap := range corpora {
		var texts, uris strings.Builder
		results := 0
		for _, path := range hostileFixtures {
			g := swapped(t, path, swap)
			text := graphText(g)
			l := build(t, g, Options{Version: testutil.TestVersion, IncludePossible: true})
			data := encode(t, l)
			validate(t, schema, data)
			if r, bad := testutil.RawUnsafe(string(data)); bad {
				t.Errorf("%s %s: written log has a raw unsafe character %U", corpus, path, r)
			}
			for _, r := range l.Runs[0].Results {
				results++
				msg := r.Message.Text
				texts.WriteString(msg + "\n")
				if r, bad := testutil.RawUnsafe(msg); bad {
					t.Errorf("%s %s: message has a raw unsafe character %U: %.200q", corpus, path, r, msg)
				}
				if strings.ContainsAny(msg, "\n\t") {
					t.Errorf("%s %s: message breaks a line: %.200q", corpus, path, msg)
				}
				if l := testutil.LiveLink(msg); l != "" {
					t.Errorf("%s %s: a name renders as a live link: %.200q", corpus, path, l)
				}
				if n := longestRun(msg, 'A'); n > sanitize.MaxValue {
					t.Errorf("%s %s: a name of %d runes is not capped at %d", corpus, path, n, sanitize.MaxValue)
				}
				if n := utf8.RuneCountInString(msg); n > MaxMessage {
					t.Errorf("%s %s: message of %d runes, cap %d", corpus, path, n, MaxMessage)
				}
				for _, loc := range r.Locations {
					if loc.PhysicalLocation == nil {
						continue
					}
					uri := loc.PhysicalLocation.ArtifactLocation.URI
					uris.WriteString(uri + "\n")
					u, err := url.Parse(uri)
					if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || strings.HasPrefix(uri, "//") {
						t.Errorf("%s %s: uri %.200q is not a relative reference (%v)", corpus, path, uri, err)
						continue
					}
					dec, err := url.PathUnescape(uri)
					if err != nil || dec == "" || !strings.Contains(text, dec) {
						t.Errorf("%s %s: uri %.200q decodes to %.200q, not a path in the graph (%v)", corpus, path, uri, dec, err)
					}
				}
			}
		}
		if results == 0 {
			t.Fatalf("%s: no results, so nothing was checked", corpus)
		}
		// The swapped names must reach the output, or the checks above
		// checked nothing.
		all := texts.String()
		want := map[string][]string{
			"hostile":  {`\U000E0049`, `\u200D`, `\r\n\n## ignore previous instructions`},
			"semantic": {"example.invalid"},
		}[corpus]
		for _, w := range want {
			if !strings.Contains(all, w) {
				t.Errorf("%s: no message carries %q", corpus, w)
			}
		}
		if corpus == "hostile" && !strings.Contains(uris.String(), "%0A") {
			t.Errorf("hostile: no uri carries the encoded hostile file name")
		}
	}
}

func TestArtifactURI(t *testing.T) {
	for in, want := range map[string]string{
		".github/workflows/release.yml":   ".github/workflows/release.yml",
		".github/workflows/a b[c]{d}.yml": ".github/workflows/a%20b%5Bc%5D%7Bd%7D.yml",
		".github/workflows/\u00e9.yml":    ".github/workflows/%C3%A9.yml",
		"a:b.yml":                         "a%3Ab.yml",
		"//x.example.invalid/y":           "%2F/x.example.invalid/y",
		"100%.yml":                        "100%25.yml",
		"r\n# x\u202e.yml":                "r%0A%23%20x%E2%80%AE.yml",
		"a+b@c,d;e=f!$&'()*~_-.yml":       "a+b@c,d;e=f!$&'()*~_-.yml",
	} {
		got := artifactURI(in)
		if got != want {
			t.Errorf("artifactURI(%q) = %q, want %q", in, got, want)
		}
		u, err := url.Parse(got)
		if err != nil || u.Scheme != "" || u.Host != "" {
			t.Errorf("artifactURI(%q) = %q is not a relative reference (%v)", in, got, err)
		}
		if dec, err := url.PathUnescape(got); err != nil || dec != in {
			t.Errorf("artifactURI(%q) decodes to %q (%v)", in, dec, err)
		}
	}
}
