package mcpserver

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/peleduri/gop/internal/graph"
)

// TestLoadingServerAnswersBeforeLoad: with a graph that takes long to load,
// initialize and the tool list answer at once, a tool call waits for the
// load and then answers as the eager server does.
func TestLoadingServerAnswersBeforeLoad(t *testing.T) {
	g := loadAcme(t)
	release := make(chan struct{})
	srv, loaded := NewLoadingServer(func() (*graph.Graph, *graph.Graph, error) {
		<-release
		return g, nil, nil
	}, "test", ServerOptions{})
	defer close(release)

	start := time.Now()
	cs := connectServer(t, srv) // runs initialize
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) == 0 {
		t.Fatalf("tools/list before the load: %v", err)
	}
	if el := time.Since(start); el > time.Second {
		t.Errorf("initialize and tools/list took %v while the graph was loading, want < 1s", el)
	}

	type answer struct {
		res *mcp.CallToolResult
		err error
	}
	got := make(chan answer, 1)
	go func() {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "top_risks", Arguments: map[string]any{"n": 3}})
		got <- answer{res, err}
	}()
	select {
	case a := <-got:
		t.Fatalf("top_risks answered before the graph loaded: %+v", a)
	case <-time.After(100 * time.Millisecond):
	}
	release <- struct{}{}
	<-loaded
	a := <-got
	if a.err != nil || a.res.IsError {
		t.Fatalf("top_risks after the load: %v %+v", a.err, a.res)
	}
	var out TopRisksOutput
	want := call(t, connectGraph(t, g), "top_risks", map[string]any{"n": 3}, &out)
	if !reflect.DeepEqual(a.res.Content, want.Content) {
		t.Error("the loading server's answer differs from the eager server's")
	}
}

// TestLoadingServerLoadError: a graph that fails to load fails every tool
// call with the load error; the lists still work.
func TestLoadingServerLoadError(t *testing.T) {
	srv, loaded := NewLoadingServer(func() (*graph.Graph, *graph.Graph, error) {
		return nil, nil, errors.New("graph: decode: unexpected EOF")
	}, "test", ServerOptions{})
	<-loaded
	cs := connectServer(t, srv)
	if _, err := cs.ListTools(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "coverage", Arguments: map[string]any{}})
	if err == nil && (res == nil || !res.IsError) {
		t.Fatalf("coverage on a graph that failed to load: %+v", res)
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	} else {
		msg = res.Content[0].(*mcp.TextContent).Text
	}
	if !strings.Contains(msg, "could not load the graph") || !strings.Contains(msg, "unexpected EOF") {
		t.Errorf("error %q does not name the load failure", msg)
	}
}
