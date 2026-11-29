package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/peleduri/gop/internal/graph"
)

// TestWhoCanRead: which Apps can read repo X, over the collected fixture
// where the in-house review App is installed on all repositories of acme-app.
func TestWhoCanRead(t *testing.T) {
	g, err := graph.LoadFile("../../testdata/agents/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	cs := connectGraph(t, g)
	var out WhoCanReadOutput
	call(t, cs, "who_can_read", map[string]any{"repo": "repo:acme-app/web", "kind": "app"}, &out)
	if len(out.Readers) != 1 || out.Readers[0].ID != "identity:acme-ai-reviewer[bot]" || out.Readers[0].OwnerClass != graph.AppOwnerInHouse ||
		out.Readers[0].Evidence != graph.Live || out.Readers[0].AppRepos != "all" {
		t.Fatalf("apps = %+v", out.Readers)
	}
	if !strings.HasPrefix(out.Summary, "1 GitHub App can read") || out.Note == "" {
		t.Errorf("summary %q note %q", out.Summary, out.Note)
	}
	var all WhoCanReadOutput
	call(t, cs, "who_can_read", map[string]any{"repo": "repo:acme-app/web"}, &all)
	kinds := map[string]bool{}
	for _, r := range all.Readers {
		kinds[r.Kind] = true
	}
	if !kinds[graph.ReaderApp] || !kinds[graph.ReaderPerson] || !kinds[graph.ReaderMembers] {
		t.Errorf("readers = %+v", all.Readers)
	}
	for _, args := range []map[string]any{{"repo": "org:acme-app"}, {"repo": "repo:acme-app/web", "kind": "robot"}} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "who_can_read", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("%v: no error", args)
		}
	}
}
