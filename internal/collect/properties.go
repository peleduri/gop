package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/peleduri/gop/internal/graph"
)

// This file reads the repository custom property that names a repo's owning
// team (Config.OwnerProperty): one paginated org-level read, GET
// /orgs/{org}/properties/values, about one request per 100 repos, instead
// of one request per repo. A token that cannot read it gets one coverage
// entry per org.

// ownerPropertyFix is the access that makes custom property values readable.
const ownerPropertyFix = "read access to the org's repository custom properties (fine-grained token or GitHub App: " +
	"Custom properties organization permission, read; classic token: read:org)"

// apiPropertyValues is one repository of GET /orgs/{org}/properties/values.
type apiPropertyValues struct {
	RepositoryName string `json:"repository_name"`
	Properties     []struct {
		Name  string          `json:"property_name"`
		Value json.RawMessage `json:"value"`
	} `json:"properties"`
}

// propertyValue returns a custom property value as one string: a string
// value as is, the first entry of a multi-select value, "" for null.
func propertyValue(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, v := range list {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
	}
	return ""
}

// collectOwnerProperty reads Config.OwnerProperty for every repo of o into
// owner_custom_property. Repos without a value get none.
func (k *collector) collectOwnerProperty(ctx context.Context, o *orgState) error {
	if k.cfg.OwnerProperty == "" || len(o.repos) == 0 {
		return nil
	}
	byName := make(map[string]*graph.Node, len(o.repos))
	for _, n := range o.repos {
		byName[strings.ToLower(strings.TrimPrefix(n.ID, "repo:"+o.login+"/"))] = n
	}
	set := 0
	err := k.cl(o.login).GetPages(ctx, "/orgs/"+url.PathEscape(o.login)+"/properties/values?per_page=100", func(page []byte) error {
		var batch []apiPropertyValues
		if err := json.Unmarshal(page, &batch); err != nil {
			return fmt.Errorf("decoding custom property values: %w", err)
		}
		for _, r := range batch {
			n := byName[strings.ToLower(r.RepositoryName)]
			if n == nil {
				continue
			}
			for _, p := range r.Properties {
				if !strings.EqualFold(p.Name, k.cfg.OwnerProperty) {
					continue
				}
				if v := propertyValue(p.Value); v != "" {
					setAttr(n, graph.AttrOwnerCustomProperty, v, graph.Live)
					set++
				}
			}
		}
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k.cover(o.node.ID, graph.FactOwnerProperty,
			"could not read repository custom property values (owner property "+k.cfg.OwnerProperty+"): "+err.Error(),
			k.fixFor(err, ownerPropertyFix))
		return nil
	}
	k.logf("collect: org %s: owner property %s set on %d of %d repos", o.login, k.cfg.OwnerProperty, set, len(o.repos))
	return nil
}

// ownerPropertyCheck is gop doctor's probe of the custom property values of
// one readable org: one GET with per_page=1.
func (d *doctor) ownerPropertyCheck(ctx context.Context, c *Client, login string) error {
	if d.cfg.OwnerProperty == "" {
		return nil
	}
	var page []apiPropertyValues
	_, err := c.GetJSONHeader(ctx, "/orgs/"+url.PathEscape(login)+"/properties/values?per_page=1", &page)
	switch {
	case err == nil:
		d.r.check("owner property "+login, StatusPass, "repository custom property values are readable (--owner-property "+d.cfg.OwnerProperty+")", "")
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		d.r.check("owner property "+login, StatusWarn,
			"could not read repository custom property values: "+statusText(err)+"; owners come only from CODEOWNERS or a mapping file",
			"grant "+ownerPropertyFix)
		d.r.notVisible("org " + login + ": owning teams from the repository custom property " + d.cfg.OwnerProperty)
		d.r.Predicted = append(d.r.Predicted, PredictedCoverage{Scope: "org:" + login, Fact: graph.FactOwnerProperty, NeedsFix: ownerPropertyFix})
	}
	return nil
}
