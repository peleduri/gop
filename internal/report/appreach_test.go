package report

import (
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

// TestAppReachRows: a personally owned App reading all code is flagged and
// listed first; an org whose Apps were not listed reads unknown, never zero.
func TestAppReachRows(t *testing.T) {
	g := &graph.Graph{Schema: graph.SchemaVersion, Enterprise: "acme", Nodes: []graph.Node{
		{ID: "org:acme-app", Kind: graph.KindOrg, Name: "acme-app", Evidence: graph.Live, Attrs: map[string]string{graph.AttrAppInstallations: "2"}},
		{ID: "org:acme-legacy", Kind: graph.KindOrg, Name: "acme-legacy", Evidence: graph.Live, Attrs: map[string]string{graph.AttrAppInstallations: "unknown"},
			AttrEvidence: map[string]graph.Evidence{graph.AttrAppInstallations: graph.NotVisible}},
		{ID: "identity:acme-ci[bot]", Kind: graph.KindIdentity, Name: "acme-ci[bot]", Evidence: graph.Live,
			Attrs: map[string]string{graph.AttrAppSlug: "acme-ci", graph.AttrAppOwnerClass: graph.AppOwnerInHouse}},
		{ID: "identity:alice-helper[bot]", Kind: graph.KindIdentity, Name: "alice-helper[bot]", Evidence: graph.Live,
			Attrs: map[string]string{graph.AttrAppSlug: "alice-helper", graph.AttrAppOwnerClass: graph.AppOwnerPersonal}},
	}, Edges: []graph.Edge{
		{From: "identity:acme-ci[bot]", To: "org:acme-app", Kind: graph.CanRead, Evidence: graph.Live,
			Attrs: map[string]string{graph.AttrVia: graph.ViaAppInstall, "permission": "read", graph.AttrAppRepos: "all"}},
		{From: "identity:alice-helper[bot]", To: "org:acme-app", Kind: graph.CanRead, Evidence: graph.Live,
			Attrs: map[string]string{graph.AttrVia: graph.ViaAppInstall, "permission": "write", graph.AttrAppRepos: "all"}},
	}}
	rows := appReachRows(graph.NewIndex(g))
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	app, legacy := rows[0], rows[1]
	if !app.Personal || app.ReadAll != "2 (1 in-house, 1 personally owned)" || app.WriteAll != "1 (1 personally owned)" ||
		!strings.HasPrefix(app.Apps, "alice-helper (personally owned, write)") {
		t.Errorf("acme-app row = %+v", app)
	}
	if legacy.Visible || legacy.ReadAll != "" {
		t.Errorf("acme-legacy row = %+v", legacy)
	}
	line := appReachLine(rows)
	if !strings.Contains(line, "personally owned App") || !strings.Contains(line, "unknown, not none") {
		t.Errorf("line = %q", line)
	}
}
