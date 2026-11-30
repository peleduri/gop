package schema

import (
	"encoding/json"
	"sync"

	pub "github.com/peleduri/gop/schema"
)

var (
	findingsOnce sync.Once
	findingsC    *compiled
	findingsErr  error

	summaryOnce sync.Once
	summaryC    *compiled
	summaryErr  error
)

// ValidateSummary checks a serialized gop.summary/v1 document against its
// published JSON Schema (schema/gop.summary.v1.schema.json). It returns the
// problems found; the error is only for a broken embedded schema.
func ValidateSummary(data []byte) ([]Problem, error) {
	summaryOnce.Do(func() { summaryC, summaryErr = compile(pub.SummaryV1) })
	if summaryErr != nil {
		return nil, summaryErr
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return []Problem{{Pointer: "", Message: "not valid JSON: " + err.Error()}}, nil
	}
	ps := summaryC.validate(summaryC.root, doc, "")
	sortProblems(ps)
	return ps, nil
}

// ValidateFindings checks a serialized gop.findings/v1 document (gop report
// --format json) against schema/gop.findings.v1.schema.json.
func ValidateFindings(data []byte) ([]Problem, error) {
	findingsOnce.Do(func() { findingsC, findingsErr = compile(pub.FindingsV1) })
	if findingsErr != nil {
		return nil, findingsErr
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return []Problem{{Pointer: "", Message: "not valid JSON: " + err.Error()}}, nil
	}
	ps := findingsC.validate(findingsC.root, doc, "")
	sortProblems(ps)
	return ps, nil
}
