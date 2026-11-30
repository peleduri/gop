package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/peleduri/gop/internal/graph"
)

// readGraphBytes reads a graph file, gunzipped when it is compressed.
func readGraphBytes(path string) ([]byte, error) {
	f, err := graph.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

// fileStats is graph.ComputeStats on a file.
func fileStats(path string) (*graph.Stats, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := graph.ComputeStats(f)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st.FileBytes = fi.Size()
	return st, nil
}

// writeStats prints the stats tables of gop validate --stats.
func writeStats(w io.Writer, st *graph.Stats) {
	size := commas(st.JSONBytes) + " bytes of JSON"
	if st.FileBytes > 0 && st.FileBytes != st.JSONBytes {
		size += ", " + commas(st.FileBytes) + " bytes on disk"
	}
	fmt.Fprintf(w, "\nwhat fills the graph (%s)\n", size)
	for _, t := range []struct {
		title string
		rows  []graph.StatCount
	}{
		{"section", st.Sections},
		{"node kind", st.NodeKinds},
		{"edge kind", st.EdgeKinds},
		{"node field", st.NodeFields},
		{"edge field", st.EdgeFields},
		{"attrs key", st.AttrKeys},
		{"source_api", st.SourceAPIs},
		{"coverage fact", st.Coverage},
	} {
		if len(t.rows) == 0 {
			continue
		}
		fmt.Fprintln(w)
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
		fmt.Fprintf(tw, "%s\tcount\tbytes\tshare\t\n", t.title)
		for _, r := range t.rows {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t\n", r.Name, commas(int64(r.Count)), commas(r.Bytes), share(r.Bytes, st.JSONBytes))
		}
		_ = tw.Flush()
	}
}

func share(n, total int64) string {
	if total <= 0 {
		return "-"
	}
	return strconv.FormatFloat(100*float64(n)/float64(total), 'f', 1, 64) + "%"
}

// commas formats n with thousands separators.
func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := n < 0
	if neg {
		s = s[1:]
	}
	out := make([]byte, 0, len(s)+len(s)/3)
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}
