package mcpserver

import (
	"context"
	"fmt"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/peleduri/gop/internal/graph"
)

// Loader reads the graph to serve and, optionally, the baseline the diff
// tool compares it with (nil for none).
type Loader func() (g, baseline *graph.Graph, err error)

// loadGate holds requests that read the graph until it is loaded and
// indexed. initialize, ping and the tool, resource and prompt lists answer
// at once.
type loadGate struct {
	done chan struct{}
	err  error // set before done is closed
}

// graphMethods are the requests that read the graph.
var graphMethods = map[string]bool{
	"tools/call": true, "resources/read": true, "prompts/get": true, "completion/complete": true,
}

func (l *loadGate) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if graphMethods[method] {
			select {
			case <-l.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if l.err != nil {
				return nil, fmt.Errorf("gop could not load the graph: %w", l.err)
			}
		}
		return next(ctx, method, req)
	}
}

// NewLoadingServer returns an MCP server at once and runs load in the
// background: the client's initialize and list requests are answered while
// a large graph is still being read, and every request that needs the graph
// waits until it is loaded and indexed (or fails with the load error). The
// returned channel is closed when loading ends.
func NewLoadingServer(load Loader, version string, opts ServerOptions) (*mcp.Server, <-chan struct{}) {
	e, d := &Engine{}, &differ{}
	gate := &loadGate{done: make(chan struct{})}
	go func() {
		defer close(gate.done)
		g, base, err := load()
		if err != nil {
			gate.err = err
			return
		}
		if base == nil {
			base = opts.Baseline
		}
		// Written before done is closed and only read by handlers that
		// waited for done, so the handlers see the loaded values.
		*e = *NewEngine(g)
		*d = differ{old: base, cur: g}
	}()
	return newServer(e, d, version, opts, gate), gate.done
}

// ServeLoading is ServeWith with the graph loaded in the background (see
// NewLoadingServer).
func ServeLoading(ctx context.Context, load Loader, version string, opts ServerOptions) error {
	s, _ := NewLoadingServer(load, version, opts)
	return serveStream(ctx, s, os.Stdin, os.Stdout)
}
