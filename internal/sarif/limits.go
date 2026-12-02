package sarif

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"sort"
)

// GitHub code scanning SARIF upload limits, from
// https://docs.github.com/en/code-security/code-scanning/integrating-with-code-scanning/sarif-support-for-code-scanning#file-compatibility
// A file over any of them is rejected, so Limit keeps a log under all of them.
const (
	// LimitsURL documents the limits below.
	LimitsURL = "https://docs.github.com/en/code-security/code-scanning/integrating-with-code-scanning/sarif-support-for-code-scanning#file-compatibility"
	// MaxResultsPerRun is the most results one run may hold.
	MaxResultsPerRun = 25000
	// ShownResultsPerRun is how many of a run's results code scanning
	// shows, prioritized by severity.
	ShownResultsPerRun = 5000
	// MaxLocationsPerResult is the most locations one result may hold.
	MaxLocationsPerResult = 1000
	// MaxGzipBytes is the largest gzip-compressed SARIF file code scanning
	// accepts (10 MB, counted here as 10,000,000 bytes to stay clear of it).
	MaxGzipBytes = 10_000_000
)

// Invocation is a SARIF invocation: gop writes one only to carry a
// notification (results left out to fit the upload limits).
type Invocation struct {
	ExecutionSuccessful        bool           `json:"executionSuccessful"`
	ToolExecutionNotifications []Notification `json:"toolExecutionNotifications,omitempty"`
}

// Notification is a SARIF notification.
type Notification struct {
	Level   string  `json:"level"`
	Message Message `json:"message"`
}

// Cut is what Limit left out of a log.
type Cut struct {
	// Total is how many results the log had; Kept how many it keeps.
	Total, Kept int
	// Reason is the limit that cut: "results" (the result cap) or "size"
	// (the gzip file size).
	Reason string
	// Max is the result cap Limit applied.
	Max int
}

// Dropped is how many results were left out.
func (c Cut) Dropped() int { return c.Total - c.Kept }

// Limit keeps l within the code scanning upload limits and max results
// (0 or more than MaxResultsPerRun means MaxResultsPerRun): at most
// MaxLocationsPerResult locations per result, at most max results, and a
// gzip size under MaxGzipBytes. When it has to leave results out, it keeps
// the most important ones (importance), keeps them in the log's order, and
// adds one warning notification with the count and how to get the rest.
// A log already within the limits is not changed.
func Limit(l *Log, max int) (Cut, error) {
	if max <= 0 || max > MaxResultsPerRun {
		max = MaxResultsPerRun
	}
	if len(l.Runs) == 0 {
		return Cut{}, nil
	}
	run := &l.Runs[0]
	for i := range run.Results {
		if len(run.Results[i].Locations) > MaxLocationsPerResult {
			run.Results[i].Locations = run.Results[i].Locations[:MaxLocationsPerResult]
		}
	}
	all := run.Results
	cut := Cut{Total: len(all), Kept: len(all), Max: max}
	keep := func(n int) {
		run.Results = mostImportant(all, n)
		cut.Kept = len(run.Results)
	}
	if len(all) > max {
		cut.Reason = "results"
		keep(max)
	}
	for {
		size, err := gzipSize(l)
		if err != nil {
			return cut, err
		}
		if size <= MaxGzipBytes || cut.Kept == 0 {
			break
		}
		cut.Reason = "size"
		// Shrink in proportion, with headroom, so a few passes are enough.
		keep(min(cut.Kept-1, int(float64(cut.Kept)*float64(MaxGzipBytes)/float64(size)*0.95)))
	}
	if cut.Dropped() > 0 {
		run.Invocations = []Invocation{{ExecutionSuccessful: true, ToolExecutionNotifications: []Notification{{
			Level: "warning", Message: Message{Text: cut.Text()}}}}}
	}
	return cut, nil
}

// Text is the notification gop adds to a cut log.
func (c Cut) Text() string {
	why := fmt.Sprintf("GitHub code scanning's %d-result limit", MaxResultsPerRun)
	if c.Max > 0 && c.Max < MaxResultsPerRun {
		why = fmt.Sprintf("--max-results %d", c.Max)
	}
	if c.Reason == "size" {
		why = fmt.Sprintf("GitHub code scanning's %d MB gzip file limit", MaxGzipBytes/1_000_000)
	}
	return fmt.Sprintf("gop left out %d of %d results to stay within %s (%s). The %d kept are the most severe, then those whose fix removes the most reach. "+
		"For the full list, run gop report --format json, or write one log per repo with gop sarif --split-by-repo DIR.",
		c.Dropped(), c.Total, why, LimitsURL, c.Kept)
}

// mostImportant returns the n most important of rs (importance), in rs's order.
func mostImportant(rs []Result, n int) []Result {
	if n >= len(rs) {
		return rs
	}
	if n <= 0 {
		return []Result{}
	}
	idx := make([]int, len(rs))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return moreImportant(rs[idx[i]], rs[idx[j]]) })
	chosen := idx[:n]
	sort.Ints(chosen)
	out := make([]Result, 0, n)
	for _, i := range chosen {
		out = append(out, rs[i])
	}
	return out
}

// moreImportant orders results for a cut: severity first (as code scanning
// prioritizes), then confirmed before possible, known advisories and exposed
// agents before other rules, the share of reach the fix removes, and the
// fingerprint, so the same log is always cut the same way.
func moreImportant(a, b Result) bool {
	if sa, sb := severityRank(a.Properties.Severity), severityRank(b.Properties.Severity); sa != sb {
		return sa > sb
	}
	if a.Properties.Possible != b.Properties.Possible {
		return !a.Properties.Possible
	}
	if pa, pb := rulePriority(a.RuleID), rulePriority(b.RuleID); pa != pb {
		return pa < pb
	}
	if a.Properties.ReachRemovedPct != b.Properties.ReachRemovedPct {
		return a.Properties.ReachRemovedPct > b.Properties.ReachRemovedPct
	}
	return a.PartialFingerprints[FingerprintKey] < b.PartialFingerprints[FingerprintKey]
}

// rulePriority puts known advisories, then exposed agents, before the rest,
// as the log's own order does.
func rulePriority(rule string) int {
	switch rule {
	case RuleAdvisory:
		return 0
	case RuleAgent:
		return 1
	}
	return 2
}

// gzipSize is the gzip-compressed size of l as Write writes it.
func gzipSize(l *Log) (int, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := Write(zw, l); err != nil {
		return 0, err
	}
	if err := zw.Close(); err != nil {
		return 0, err
	}
	return buf.Len(), nil
}
