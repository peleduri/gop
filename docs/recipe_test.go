package docs

import (
	"os"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// recipeBlock returns the first ```yaml block of docs/large-enterprises.md.
func recipeBlock(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("large-enterprises.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(src), "```yaml\n")
	if !ok {
		t.Fatal("docs/large-enterprises.md has no yaml block")
	}
	block, _, ok := strings.Cut(rest, "```")
	if !ok {
		t.Fatal("docs/large-enterprises.md: unterminated yaml block")
	}
	return block
}

// TestLargeEnterpriseRecipe keeps the recipe in docs/large-enterprises.md
// equal to action/testdata/large-enterprise.yml, which CI lints with
// actionlint, and checks every input the recipe passes exists in
// action/action.yml.
func TestLargeEnterpriseRecipe(t *testing.T) {
	doc := recipeBlock(t)
	fixture, err := os.ReadFile("../action/testdata/large-enterprise.yml")
	if err != nil {
		t.Fatal(err)
	}
	// The fixture uses the local Action and opens with a comment block.
	body := string(fixture)
	if i := strings.Index(body, "\nname: "); i >= 0 {
		body = body[i+1:]
	}
	body = strings.Replace(body, "      - uses: ./action\n", "      - uses: peleduri/gop/action@<full-commit-sha> # vX.Y.Z\n", 1)
	if body != doc {
		t.Error("the recipe in docs/large-enterprises.md differs from action/testdata/large-enterprise.yml")
	}

	var action struct {
		Inputs map[string]any `yaml:"inputs"`
	}
	src, err := os.ReadFile("../action/action.yml")
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(src, &action); err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				Uses string         `yaml:"uses"`
				With map[string]any `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(doc), &wf); err != nil {
		t.Fatal(err)
	}
	var used []string
	for _, j := range wf.Jobs {
		for _, s := range j.Steps {
			if !strings.HasPrefix(s.Uses, "peleduri/gop/action@") {
				continue
			}
			for k := range s.With {
				used = append(used, k)
			}
		}
	}
	if len(used) == 0 {
		t.Fatal("the recipe does not use the Action")
	}
	sort.Strings(used)
	for _, k := range used {
		if _, ok := action.Inputs[k]; !ok {
			t.Errorf("the recipe passes %q, which action/action.yml does not define", k)
		}
	}
}
