package collect

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/peleduri/gop/internal/graph"
)

// A workflow whose GITHUB_TOKEN has contents: write can push to its own repo,
// so whoever controls the workflow controls the repo: workflow -CAN_PUSH-> repo
// with via=token_write. The permission comes from the file, or, when a job
// declares no permissions, from the repo's default workflow permissions.

const (
	srcRepoWorkflowPerms = "rest:GET /repos/{owner}/{repo}/actions/permissions/workflow"
	srcOrgWorkflowPerms  = "rest:GET /orgs/{org}/actions/permissions/workflow"
)

// Workflow attribute keys.
const (
	attrTokenWrite  = "token_write"  // true | false | unknown (not_visible)
	attrTokenScopes = "token_scopes" // other write scopes, comma list (display only)
	attrJobs        = "jobs"         // job ids on a via=token_write edge
	factWorkflowDef = "default_workflow_permissions"
)

// tokenDefault is a workflow whose token permission depends on the default.
type tokenDefault struct {
	wid  string
	node *graph.Node
	jobs []string
}

// orgActionsWorkflow caches GET /orgs/{org}/actions/permissions/workflow,
// read at most once per org for both settings it answers.
type orgActionsWorkflow struct {
	perm       string // read | write | "" when not visible
	rawPerm    string // the answer's default_workflow_permissions
	canApprove *bool  // nil when not visible
	err        error  // the request's error
}

// permErr is why perm is not visible.
func (ow *orgActionsWorkflow) permErr() error {
	if ow.err != nil {
		return ow.err
	}
	return fmt.Errorf("unexpected default_workflow_permissions %q", ow.rawPerm)
}

// approveErr is why canApprove is not visible.
func (ow *orgActionsWorkflow) approveErr() error {
	if ow.err != nil {
		return ow.err
	}
	return errors.New("the answer has no can_approve_pull_request_reviews")
}

// orgActionsSettings reads the org's Actions workflow settings once. The
// repo settings can only be more restrictive than the org's, so an org
// default of read, or an org that does not allow Actions to approve pull
// requests, proves the same for every repo of the org without a per-repo
// read. A refused read is cached too: the repo is read instead.
func (k *collector) orgActionsSettings(ctx context.Context, o *orgState) (*orgActionsWorkflow, error) {
	if o.actionsWorkflow != nil {
		return o.actionsWorkflow, nil
	}
	var ob struct {
		Default    string `json:"default_workflow_permissions"`
		CanApprove *bool  `json:"can_approve_pull_request_reviews"`
	}
	ow := &orgActionsWorkflow{}
	ow.err = k.cl(o.login).GetJSON(ctx, "/orgs/"+url.PathEscape(o.login)+"/actions/permissions/workflow", &ob)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if ow.err == nil {
		ow.rawPerm = ob.Default
		if ob.Default == "read" || ob.Default == "write" {
			ow.perm = ob.Default
		}
		ow.canApprove = ob.CanApprove
	}
	o.actionsWorkflow = ow
	return ow, nil
}

// addTokenFacts records the workflow's token attrs and edge when the file
// decides them, and returns pending with the workflow appended when the
// repo or org default does.
func (k *collector) addTokenFacts(wid string, wn, repo *graph.Node, f *WorkflowFacts, pending []tokenDefault) []tokenDefault {
	if len(f.TokenScopes) > 0 {
		setAttr(wn, attrTokenScopes, strings.Join(f.TokenScopes, ","), graph.Live)
	}
	switch f.TokenContentsWrite {
	case TokenWrite:
		setAttr(wn, attrTokenWrite, "true", graph.Live)
		k.tokenEdge(wid, repo.ID, graph.Live, srcWorkflow, f.TokenWriteJobs)
	case TokenDefault:
		return append(pending, tokenDefault{wid: wid, node: wn, jobs: f.TokenDefaultJobs})
	default:
		setAttr(wn, attrTokenWrite, "false", graph.Live)
	}
	return pending
}

func (k *collector) tokenEdge(wid, repoID string, ev graph.Evidence, src string, jobs []string) {
	k.edge(wid, repoID, graph.CanPush, ev, src, map[string]string{
		graph.AttrVia:  graph.ViaTokenWrite,
		attrPermission: "contents: write",
		attrJobs:       strings.Join(jobs, ","),
	})
}

// resolveTokenDefaults reads the default workflow permissions once for a repo
// with pending workflows and settles each of them.
func (k *collector) resolveTokenDefaults(ctx context.Context, o *orgState, repo *graph.Node, pending []tokenDefault) error {
	if len(pending) == 0 {
		return nil
	}
	perm, src, reason, err := k.collectWorkflowDefaults(ctx, o, repo)
	if err != nil {
		return err
	}
	for _, p := range pending {
		switch perm {
		case "write":
			setAttr(p.node, attrTokenWrite, "true", graph.Live)
			k.tokenEdge(p.wid, repo.ID, graph.Live, src, p.jobs)
		case "read":
			setAttr(p.node, attrTokenWrite, "false", graph.Live)
		default:
			setAttr(p.node, attrTokenWrite, "unknown", graph.NotVisible)
			k.tokenEdge(p.wid, repo.ID, graph.NotVisible, srcRepoWorkflowPerms, p.jobs)
		}
	}
	if perm == "" {
		k.cover(repo.ID, factWorkflowDef, reason, "admin on "+strings.TrimPrefix(repo.ID, "repo:")+" (or org owner)")
	}
	return nil
}

// collectWorkflowDefaults returns the repo's default GITHUB_TOKEN permission
// (read or write) and its source, or "" with a reason when it is not visible.
// The org setting is read first, once per org: the repo can only be more
// restrictive than its org, so an org value of read proves read for every
// repo and the repo is not asked. Otherwise (org write, or the org setting
// is refused) the repo setting is read; when that is refused too, an org
// value of write leaves the repo unknown.
func (k *collector) collectWorkflowDefaults(ctx context.Context, o *orgState, repo *graph.Node) (perm, src, reason string, err error) {
	od, err := k.orgActionsSettings(ctx, o)
	if err != nil {
		return "", "", "", err
	}
	if od.perm == "read" {
		return "read", srcOrgWorkflowPerms, "", nil
	}
	full := strings.TrimPrefix(repo.ID, "repo:")
	owner, name, _ := strings.Cut(full, "/")
	var body struct {
		Default string `json:"default_workflow_permissions"`
	}
	rerr := k.cl(owner).GetJSON(ctx, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/actions/permissions/workflow", &body)
	if rerr == nil && (body.Default == "read" || body.Default == "write") {
		return body.Default, srcRepoWorkflowPerms, "", nil
	}
	if ctx.Err() != nil {
		return "", "", "", ctx.Err()
	}
	if rerr == nil {
		rerr = fmt.Errorf("unexpected default_workflow_permissions %q", body.Default)
	}
	if od.perm == "write" {
		return "", "", "could not read the repo's default workflow permissions (" + rerr.Error() + "); the org default is write, which the repo may restrict", nil
	}
	return "", "", "could not read the default workflow permissions: repo: " + rerr.Error() + "; org: " + od.permErr().Error(), nil
}
