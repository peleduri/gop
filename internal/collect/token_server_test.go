package collect

import (
	"encoding/json"
	"net/http"
	"strings"
)

// workflowPerms serves GET /orgs/{org}/actions/permissions/workflow and
// GET /repos/{o}/{r}/actions/permissions/workflow. Like GitHub, a repo can
// only be more restrictive than its org: the repo value is the repo's
// actions_workflow_permissions, else its org's, and read when the org's is
// read; can_approve_pull_request_reviews is the org's
// actions_can_approve_pull_request_reviews (absent: true), and for a repo
// that and the repo's own. Orgs the token does not own, repos with
// actions_workflow_permissions_forbidden and forbidWorkflowPerms answer 403.
func (f *fakeGitHub) workflowPerms(w http.ResponseWriter, p string) {
	forbidden := func() { writeJSON(w, 403, map[string]string{"message": "Must have admin rights to Repository."}) }
	if f.forbidWorkflowPerms || f.forbidOrgWorkflowPerms[strings.TrimSuffix(strings.TrimPrefix(p, "/orgs/"), "/actions/permissions/workflow")] {
		forbidden()
		return
	}
	rest := strings.TrimSuffix(p, "/actions/permissions/workflow")
	owner, repo := strings.TrimPrefix(rest, "/orgs/"), ""
	if r, ok := strings.CutPrefix(rest, "/repos/"); ok {
		owner, repo, _ = strings.Cut(r, "/")
	}
	for _, o := range f.fx.Orgs {
		if o.Login != owner {
			continue
		}
		if !o.Owner {
			forbidden()
			return
		}
		perm := o.WorkflowPerms
		orgApprove := o.CanApprove == nil || *o.CanApprove
		canApprove := orgApprove
		if repo != "" {
			found := false
			for _, raw := range o.Repos {
				var m struct {
					Name      string `json:"name"`
					Perms     string `json:"actions_workflow_permissions"`
					Forbidden bool   `json:"actions_workflow_permissions_forbidden"`
					Approve   bool   `json:"actions_can_approve_pull_request_reviews"`
				}
				_ = json.Unmarshal(raw, &m)
				if m.Name != repo {
					continue
				}
				if m.Forbidden {
					forbidden()
					return
				}
				found = true
				canApprove = orgApprove && m.Approve
				if m.Perms != "" && o.WorkflowPerms != "read" {
					perm = m.Perms
				}
			}
			if !found {
				break
			}
		}
		if perm == "" {
			break
		}
		writeJSON(w, 200, map[string]any{"default_workflow_permissions": perm, "can_approve_pull_request_reviews": canApprove})
		return
	}
	writeJSON(w, 404, map[string]string{"message": "Not Found"})
}
