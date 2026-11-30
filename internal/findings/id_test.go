package findings

import "testing"

func TestIDStable(t *testing.T) {
	a := ID("GOP001", "acme-app/web", ".github/workflows/ci.yml", "acme-actions/deploy@main")
	if len(a) != IDLength || a != ID("GOP001", "acme-app/web", ".github/workflows/ci.yml", "acme-actions/deploy@main") {
		t.Fatalf("ID = %q, not stable", a)
	}
	for _, other := range []string{
		ID("GOP003", "acme-app/web", ".github/workflows/ci.yml", "acme-actions/deploy@main"),
		ID("GOP001", "acme-app/api", ".github/workflows/ci.yml", "acme-actions/deploy@main"),
		ID("GOP001", "acme-app/web", ".github/workflows/release.yml", "acme-actions/deploy@main"),
		ID("GOP001", "acme-app/web", ".github/workflows/ci.yml", "acme-actions/deploy@v2"),
	} {
		if other == a {
			t.Errorf("a different rule or location gives the same ID %q", a)
		}
	}
}
