package report

import "html/template"

// tagline is the brand headline (BRAND.md, brand/tokens.json).
const tagline = "Which AI agents and people can make code run where."

// markSVG is brand/logo/gop-mark-color.svg inline, with its colors moved to
// the report's style block (the CSP allows no other style element), so it
// follows the light and dark tokens.
const markSVG = `<svg class="mark" viewBox="4 4 24 24" aria-hidden="true" focusable="false"><path class="mk-l" d="M9 23H16V19.6M16 12.4V9H23" fill="none" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"/><circle class="mk-s" cx="9" cy="23" r="3.4"/><circle class="mk-l" cx="16" cy="16" r="2.6" fill="none" stroke-width="2.2"/><rect class="mk-f" x="19.6" y="5.6" width="6.8" height="6.8" rx="1.6"/></svg>`

// evIcon is the glyph shown before every evidence label, so evidence never
// depends on color alone (BRAND.md, Evidence badges): a check for what was
// read live, a loop arrow for an audit log entry, a question mark for what
// was not visible, three bars for a supplied file, an approximately-equal
// sign for a fact inferred from other observed facts.
func evIcon(class string) string {
	switch class {
	case "live":
		return "✓"
	case "audit":
		return "↺"
	case "inferred":
		return "≈"
	case "supplied":
		return "≡"
	}
	return "?"
}

// pageTmpl is the whole report: one inline style, the embedded data and one
// inline script, all pinned by the CSP; no external resources. Every
// content section is server-rendered, so the report reads the same with
// JavaScript off; the script only adds filtering and per-org views.
// html/template escapes every value.
var pageTmpl = template.Must(template.New("report").Funcs(template.FuncMap{"icon": evIcon, "nkind": nodeKind, "nshort": nodeShort, "ntitle": nodeTitle, "settingTitles": settingTitles, "ticks": ticks, "nshape": nodeShape, "inc": func(i int) int { return i + 1 }, "nameOnlyLine": agentNameOnlyLine}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="` + csp + `">
<meta name="referrer" content="no-referrer">
<meta name="color-scheme" content="light dark">
<title>{{if .Demo}}[demo data] {{end}}gop report{{if .Enterprise}}: {{.Enterprise}}{{end}}</title>
<style>` + styleCSS + `</style>
</head>
<body>
<a class="skip" href="#main">Skip to the report</a>
<header class="top"><div class="wrap">
<div class="brand">` + markSVG + `<div>
<p class="wm">gop <span>report</span></p>
<h1>{{if .Demo}}[demo data] {{end}}` + tagline + `</h1>
<p class="meta">{{if .Enterprise}}Enterprise <strong>{{.Enterprise}}</strong>{{end}}{{if .CollectedAt}}<span class="sep" aria-hidden="true">·</span>collected <time>{{.CollectedAt}}</time>{{end}}</p>
</div></div>
{{if .Demo}}<p class="demo"><span aria-hidden="true">ⓘ</span> Synthetic demo graph</p>{{end}}{{if .Partial}}<p class="partial" role="note"><span aria-hidden="true">?</span> {{.Partial}}</p>{{end}}
</div></header>
<div class="shell">
<nav class="rail" aria-label="Report sections"><div class="rail-in">
<div class="rg"><a class="rg-t" href="#verdict">Overview</a><ul><li><a href="#verdict">Verdict and funnel</a></li>{{if .Banner}}<li><a href="#changes">What changed</a></li>{{end}}<li><a href="#fixes">Top fixes</a></li><li><a href="#top-risks">Top risks</a></li></ul></div>
<div class="rg"><a class="rg-t" href="#issues">Issues{{if .IssueSum.Total}} <span class="rc">{{.IssueSum.Total}}</span>{{end}}</a></div>
{{if or .AgentAll .AgentPaths}}<div class="rg"><a class="rg-t" href="#{{if .AgentAll}}ai-agents{{else}}agent-paths{{end}}">Agent paths</a><ul>{{if .AgentAll}}<li><a href="#ai-agents">AI agents in CI</a></li>{{end}}{{if .AgentPaths}}<li><a href="#agent-paths">Step through a path</a></li>{{end}}</ul></div>
{{end}}{{if .BotMerge}}<div class="rg"><a class="rg-t" href="#ai-self-merge">Non-human actors</a><ul><li><a href="#ai-self-merge">AI self-merge</a></li></ul></div>
{{end}}<div class="rg"><a class="rg-t" href="#{{if .Pinned}}pinned{{else}}top-paths{{end}}">Supply chain</a><ul>{{if .Pinned}}<li><a href="#pinned">Pinned, still reachable</a></li>{{end}}<li><a href="#top-paths">Top paths</a></li></ul></div>
{{if or .Orgs .AppReach .RepoHardening .Ownership}}<div class="rg"><a class="rg-t" href="#{{if .Orgs}}org-settings{{else if .AppReach}}app-reach{{else if .RepoHardening}}repo-hardening{{else}}org-ownership{{end}}">Org settings</a><ul>{{if .Orgs}}<li><a href="#org-settings">Settings per org</a></li>{{end}}{{if .AppReach}}<li><a href="#app-reach">App reach</a></li>{{end}}{{if .RepoHardening}}<li><a href="#repo-hardening">Repo hardening</a></li>{{end}}{{if .Ownership}}<li><a href="#org-ownership">Org ownership</a></li>{{end}}</ul></div>
{{end}}<div class="rg"><a class="rg-t" href="#coverage">Coverage</a><ul><li><a href="#coverage">Not visible</a></li></ul></div>
<div class="rg"><a class="rg-t" href="#gop-explore-h">Explore</a></div>
</div></nav>
<main id="main">
<div id="gop-static">
<section id="verdict" class="hero v-{{.Verdict}}" aria-labelledby="verdict-h">
<h2 id="verdict-h" class="vh">Verdict</h2>
<div class="hero-top"><p class="verdict"><span class="dot" aria-hidden="true"></span>{{.VerdictLabel}}</p>{{if .PickWho}}<p class="meta">Widest confirmed reach: <strong>{{.PickWho}}</strong></p>{{end}}</div>
<p class="nonhuman"><span class="tag">AI agents and bots</span> {{.NonHumanLine}} {{if .AgentAll}}<a href="#ai-agents">AI agents</a>{{end}}{{if .BotMerge}} <a href="#ai-self-merge">AI self-merge</a>{{end}}</p>
<p class="big">{{.Headline}}</p>
<div class="fun" role="group" aria-labelledby="fun-h">
<div class="fun-main"><h3 id="fun-h" class="fun-t">AI agents in CI, from exposure to what to fix</h3>
{{with .Funnel}}{{if .Stages}}<p class="fun-line">{{.Line}}</p>
<ol class="fun-st">{{range .Stages}}<li class="fs t-{{.Tone}}" data-fs="{{.N}}" data-count="{{.Count}}"><a href="#ai-agents" data-fs="{{.N}}"><span class="fs-n">{{.Count}}</span><span class="fs-b"><span class="fs-l">{{if eq .Tone "danger"}}<span aria-hidden="true">▲</span> {{else if eq .Tone "ok"}}<span aria-hidden="true">✓</span> {{end}}{{.Label}}</span><span class="fs-tr" aria-hidden="true"><span class="fs-f {{.Width}}"></span></span>{{if .Drop}}<span class="fs-d{{if .DropPossible}} poss{{end}}">{{if .DropPossible}}<span aria-hidden="true">?</span> {{end}}{{.Drop}}</span>{{end}}</span></a></li>
{{end}}</ol>{{else}}<p class="fun-empty">{{.Empty}}</p>{{end}}{{end}}</div>
<ul class="fun-stats" aria-label="Other headline figures">{{range .Stats}}<li class="stw t-{{.Tone}}">{{if .Href}}<a href="{{.Href}}">{{else}}<div>{{end}}<span class="k-label">{{.Label}}</span><span class="stw-v">{{range .Parts}}<span class="sp {{.Kind}}">{{if or (eq .Kind "poss") (eq .Kind "unk")}}<span aria-hidden="true">?</span> {{end}}<strong>{{.Value}}</strong>{{if .Unit}} {{.Unit}}{{end}}</span>{{end}}</span><span class="k-sub">{{.Sub}}</span>{{if .Href}}</a>{{else}}</div>{{end}}</li>{{end}}</ul>
</div>
{{if .FixLine}}<p class="start"><span class="tag">Start here</span> {{.FixLine}} <a href="#fixes">All fixes</a></p>{{end}}
{{- if .PinLine}}
<p class="pinline"><span class="tag warn">Heads up</span> {{.PinLine}} <a href="#pinned">See which</a></p>{{end}}
{{if .KPIs}}<ul class="kpis" aria-label="Key figures{{if .PickWho}}; reach figures are for {{.PickWho}}, the widest confirmed reach{{end}}">{{range .KPIs}}<li class="kpi t-{{.Tone}}"><a href="{{.Href}}"><span class="k-label">{{.Label}}</span><span class="k-val">{{.Value}} <span class="k-unit">{{.Unit}}</span></span><span class="k-sub">{{.Sub}}</span>{{if .Possible}}<span class="k-poss"><span aria-hidden="true">?</span> {{.Possible}}</span>{{end}}</a></li>{{end}}</ul>{{end}}
<p class="legend">Confirmed means every hop was read live, <span class="badge inferred"><span aria-hidden="true">≈</span> inferred</span> from other observed facts by a documented rule, or read from a recent audit log entry{{if .HasCloud}}, or (a cloud hop) from a <span class="badge supplied"><span aria-hidden="true">≡</span> supplied file</span>: a cloud trust policy you supplied, not read from the cloud{{end}}. Possible means at least one hop is <span class="badge nv"><span aria-hidden="true">?</span> not visible</span> to the token: unknown, not absent. The two are separate figures and never added up.</p>
</section>
{{with .Banner}}<section id="changes" class="card banner" aria-labelledby="changes-h">
<h2 id="changes-h">What changed</h2>
<p class="meta">Previous snapshot {{.Since}} → this snapshot {{.Until}}</p>
<p class="big">{{.Summary}}</p>
{{if .Score.Text}}<p>Top principal: <a href="{{.Score.Href}}">{{.Score.Text}}</a></p>
{{end}}<div class="groups">
{{range .Groups}}<div class="group" id="changes-{{.ID}}" data-count="{{.Count}}">
<h3>{{.Title}} <span class="count">{{.Count}}</span></h3>
{{if and .Note .Count}}<p class="note">{{.Note}}</p>
{{end}}{{if .Items}}<ul>{{range .Items}}<li>{{if eq .Ev "confirmed"}}<span class="badge live"><span aria-hidden="true">✓</span> confirmed</span> {{else if eq .Ev "possible"}}<span class="badge nv"><span aria-hidden="true">?</span> possible</span> {{end}}{{if .Href}}<a href="{{.Href}}"><code>{{.Text}}</code></a>{{else}}<code>{{.Text}}</code>{{end}}</li>
{{end}}{{if .More}}<li class="note">and {{.More}} more: gop diff lists every change</li>
{{end}}</ul>{{end}}
</div>
{{end}}</div>
<p class="note">Each link opens the filtered paths or the org view (needs JavaScript). <code>gop diff</code> on the two graphs lists every change, including edges.</p>
</section>
{{end}}
{{template "issues" .}}
<section aria-labelledby="fixes">
<h2 id="fixes">Top fixes</h2>
{{if .Fixes}}<p class="lede">Choke points first: each fix removes the most confirmed reach left after the fixes above it.</p>
<ol class="fixes">{{range .Fixes}}<li class="card fix">
<span class="fix-n" aria-hidden="true">{{.N}}</span>
<div class="fix-body"><p class="fix-title">{{.Description}}</p>
{{if .Why}}<p class="fix-why">{{.Why}}</p>{{end}}
{{if .Caveat}}<p class="fix-caveat"><span class="badge nv"><span aria-hidden="true">?</span> caveat</span> {{.Caveat}}</p>{{end}}
<p class="fix-id"><code>{{.FixID}}</code></p></div>
<div class="fix-impact"><p class="fix-pct"><strong>{{if .Pct}}{{.Pct}}{{else}}{{.Removed}}{{end}}</strong> {{if .Pct}}of confirmed reach{{else}}confirmed pairs{{end}}</p>
<div class="track" aria-hidden="true"><span class="seg prev {{.PrevWidth}}"></span><span class="seg cur {{.Width}}"></span></div>
<p class="fix-cum">{{.Removed}} confirmed {{if eq .Removed 1}}pair{{else}}pairs{{end}} · <strong>{{.CumulativePct}}</strong> cumulative</p></div>
</li>
{{end}}</ol>
<p class="note">Greedy pick by confirmed (principal, repo) pairs removed; the bar shows the earlier fixes in a lighter shade. Fixes that only touch not visible edges are never suggested.</p>
{{else}}<p class="note">No candidate fix removes confirmed reach.</p>{{end}}
</section>
<section aria-labelledby="top-risks">
<h2 id="top-risks">Top risks</h2>
{{if .Risks}}<div class="card flush scroll"><table class="risks stack">
<caption class="vh">Top risks: confirmed reach per principal</caption>
<thead><tr><th scope="col" class="n">#</th><th scope="col">Principal</th><th scope="col">Impact</th><th scope="col" class="n">Confirmed repos</th><th scope="col" class="n">Orgs</th><th scope="col">Reaches (confirmed)</th><th scope="col">Possible</th><th scope="col" class="n">Score</th></tr></thead>
<tbody>{{range .Risks}}<tr><td class="n rank">{{.Rank}}</td><td class="who">{{if .Group}}<span class="grp">{{.Group}}</span> <code>{{.MembersText}}</code>{{else}}<code>{{.Principal}}</code>{{end}}{{if .MemberRows}}<details class="mem"><summary>Each member's own reach</summary><ul>{{range .MemberRows}}<li><code>{{.Principal}}</code>: {{.Repos}} {{if eq .Repos 1}}repo{{else}}repos{{end}} across {{.Orgs}} {{if eq .Orgs 1}}org{{else}}orgs{{end}}{{if .Owned}}; owns {{.Owned}} {{if eq .Owned 1}}org{{else}}orgs{{end}}{{end}}; score {{.Score}}</li>{{end}}</ul></details>{{end}}{{if .Advisory}}<span class="adv"><span aria-hidden="true">!</span> {{.Advisory}}</span>{{end}}{{if .Poutine}}<span class="adv inj"><span aria-hidden="true">!</span> {{.Poutine}} injectable {{if eq .Poutine 1}}workflow{{else}}workflows{{end}} (poutine)</span>{{end}}{{if .Agent}}<a class="adv inj" href="#ai-agents"><span aria-hidden="true">!</span> starts {{.Agent}} exposed AI {{if eq .Agent 1}}agent{{else}}agents{{end}}</a>{{end}}{{if .BotMerge}}<a class="adv inj" href="#ai-self-merge"><span aria-hidden="true">!</span> lands code on {{.BotMerge}} {{if eq .BotMerge 1}}repo{{else}}repos{{end}} without human review [bot_self_merge]</a>{{end}}</td><td class="sevc"><span class="sev s-{{.Sev}}" title="Severity of the confirmed impact (cloud, secrets, runners, repos), as in gop sarif; an advisory states its own severity">{{if eq .Sev "unknown"}}<span aria-hidden="true">?</span> possible only{{else}}{{.Sev}} impact{{end}}</span></td><td class="n strong" data-l="Confirmed repos">{{if .ReposRange}}{{.ReposRange}}{{else}}{{.Repos}}{{end}}</td><td class="n" data-l="Orgs">{{if .OrgsRange}}{{.OrgsRange}}{{else}}{{.Orgs}}{{end}}</td><td class="reach">{{if .Bar}}<div class="impact"><span class="ibar" aria-hidden="true">{{range .Bar}}<span class="c-{{.Kind}} {{.Width}}"></span>{{end}}</span><span class="itext">{{range .Bar}}<span class="it"><span class="sw c-{{.Kind}}" aria-hidden="true"></span>{{.N}} {{.Label}}</span>{{end}}</span></div>{{else if .Repos}}<span class="muted">repo CI only</span>{{else}}<span class="muted">no confirmed reach</span>{{end}}</td><td class="poss" data-l="Possible">{{if or .PossibleRepos .PossibleOther}}<span aria-hidden="true">?</span> {{.PossibleRepos}} {{if eq .PossibleRepos 1}}repo{{else}}repos{{end}}{{if .PossibleOther}} + {{.PossibleOther}} impact{{end}}{{else}}none{{end}}</td><td class="n" data-l="Score">{{.Score}}</td></tr>
{{end}}</tbody></table></div>
<p class="note">Impact is the severity of confirmed reach, as in <code>gop sarif</code>, and is separate from an advisory's own severity: critical for cloud OIDC trust or a cloud role, high for secrets or self-hosted runners, medium for CI in repos. Score counts confirmed reach only; possible reach depends on at least one fact gop could not see.{{if .Ranged}} A row grouped by cause (several accounts whose reach comes mostly through the same grant) shows the range of its members' confirmed repos and orgs; its other columns are its first member's.{{end}}</p>
{{else}}<p class="note">The graph has no principals.</p>{{end}}
</section>{{if .AgentAll}}
<section aria-labelledby="ai-agents">
<h2 id="ai-agents">AI agents in CI</h2>
<p class="lede">{{.AgentLine}} An agent reads the text of whoever starts it and acts with its job's token, secrets and tools, so a prompt injection uses all of them.</p>
{{if .AgentModelLine}}<p class="note">{{.AgentModelLine}}</p>
{{end}}<p id="fun-filter" class="fun-filter" role="status" hidden><span></span> <button type="button">Show every agent workflow</button></p>
{{if .Agents}}<p class="note">Ranked: agents people without push access can start and agents with approvals off first, then by what the agent job holds.</p>
<div class="card flush scroll"><table class="stack agrank">
<caption class="vh">AI agent workflows, ranked</caption>
<thead><tr><th scope="col" class="n">#</th><th scope="col">Workflow</th><th scope="col">Agent</th><th scope="col">Who can start it</th><th scope="col">Approvals off</th><th scope="col">Model</th><th scope="col">What it holds</th><th scope="col">What it reaches</th></tr></thead>
<tbody>{{range $i, $r := .Agents}}<tr class="agf t-{{$r.Tone}}" data-fs="{{$r.Stage}}"><td class="n rank">{{inc $i}}</td><td><code>{{$r.Workflow}}</code></td><td data-l="Agent">{{$r.Kind}}</td><td data-l="Who can start it">{{$r.Exposure}}{{if $r.Who}}: {{if $r.Possible}}<span class="badge nv"><span aria-hidden="true">?</span> possible</span> {{end}}{{$r.Who}}{{end}}</td><td data-l="Approvals off">{{if $r.Tools}}<span aria-hidden="true">▲</span> <code>{{$r.Tools}}</code>{{else}}<span class="muted">no</span>{{end}}</td><td data-l="Model">{{template "agmodel" $r}}</td><td data-l="Holds">{{$r.Holds}}</td><td data-l="Reaches">{{$r.Reach}}</td></tr>
{{end}}</tbody></table></div>
{{end}}{{range .Agents}}{{if .Detail}}<div class="card agent agf t-{{.Tone}}" data-fs="{{.Stage}}">
<p class="ag-h"><code>{{.Workflow}}</code> <span class="ag-k">{{.Kind}}</span>{{if .Exposed}} <span class="adv">exposed: ranks first</span>{{end}}</p>
<dl class="ag">
<dt>Who can start it</dt><dd>{{.Exposure}}{{if .Who}}: {{if .Possible}}<span class="badge nv"><span aria-hidden="true">?</span> possible</span> {{end}}{{.Who}}{{end}}{{if .Triggers}} on <code>{{.Triggers}}</code>{{end}}</dd>
<dt>What it holds</dt><dd>{{.Holds}}</dd>
<dt>What it reaches</dt><dd>{{.Reach}}</dd>
{{if .Model}}<dt>Model</dt><dd>{{template "agmodel" .}} <span class="muted">(inferred)</span></dd>{{end}}
{{if or .Prompt .Reads}}<dt>Prompt injection</dt><dd>{{if .Prompt}}<code>{{.Prompt}}</code> in the prompt{{if .Reads}}; {{end}}{{end}}{{if .Reads}}reads {{.Reads}}{{end}}</dd>{{end}}
{{if .Tools}}<dt>Approvals off</dt><dd><code>{{.Tools}}</code></dd>{{end}}{{if .Memory}}<dt>Memory across runs</dt><dd>{{if .MemoryPossible}}possible: {{end}}{{.Memory}}</dd>{{end}}
</dl>
{{if .Fixes}}<ol class="ag-fix">{{range .Fixes}}<li>{{.}}</li>{{end}}</ol>{{end}}
</div>
{{end}}{{end}}{{if .AgentGroups}}<h3 id="ai-agents-other">Other agent workflows</h3>
<p class="note">{{.AgentsMoreLine}}</p>
<div class="card flush scroll"><table class="stack aggrp">
<caption class="vh">Other AI agent workflows, grouped by agent and who can start them</caption>
<thead><tr><th scope="col">Agent</th><th scope="col">Who can start it</th><th scope="col" class="n">Workflows</th><th scope="col">Most it holds</th></tr></thead>
<tbody>{{range .AgentGroups}}<tr class="t-{{.Tone}}"><td>{{.Kind}}</td><td data-l="Who can start it">{{.Exposure}}</td><td class="n" data-l="Workflows">{{.Count}}</td><td data-l="Most it holds">{{.Worst}}</td></tr>
{{end}}</tbody></table></div>
{{end}}{{if .AgentNameOnly}}<p class="note">{{nameOnlyLine .AgentNameOnly}}</p>
{{end}}<details class="card agall" id="agents-all"><summary>Every agent workflow ({{len .AgentAll}})</summary>
<div class="scroll"><table class="stack agrank">
<caption class="vh">Every AI agent workflow, ranked</caption>
<thead><tr><th scope="col">Workflow</th><th scope="col">Agent</th><th scope="col">Who can start it</th><th scope="col">Approvals off</th><th scope="col">Model</th><th scope="col">What it holds</th></tr></thead>
<tbody>{{range .AgentAll}}<tr class="agf t-{{.Tone}}" data-fs="{{.Stage}}"><td><code>{{.Workflow}}</code></td><td data-l="Agent">{{if .NameOnly}}name only{{else}}{{.Kind}}{{end}}</td><td data-l="Who can start it">{{.Exposure}}</td><td data-l="Approvals off">{{if .Tools}}<span aria-hidden="true">▲</span> <code>{{.Tools}}</code>{{else}}<span class="muted">no</span>{{end}}</td><td data-l="Model">{{if .NameOnly}}<span class="muted">not checked</span>{{else}}{{template "agmodel" .}}{{end}}</td><td data-l="Holds">{{if .NameOnly}}<span class="muted">not checked</span>{{else}}{{.Holds}}{{end}}</td></tr>
{{end}}</tbody></table></div></details>
<p class="note">Agents are found by known actions and CLIs (docs/agents-in-ci.md). A name-only match is counted but never ranked. An action whose actor check gop does not know counts as possible, never as closed.</p>
</section>{{end}}{{if .AgentPaths}}
<section aria-labelledby="agent-paths">
<h2 id="agent-paths">Agent paths</h2>
<p class="lede">{{.AgentPathsLine}} Follow the code from who can start each agent to what it reaches. Step through the hops, and tick a fix to see where it cuts the path.</p>
<ul class="ap-key" aria-label="How to read the diagram"><li><svg width="34" height="10" aria-hidden="true"><path class="k-path" d="M1 5H33" stroke-width="2.5"/></svg><span aria-hidden="true">✓</span> path, hop read</li><li><svg width="34" height="10" aria-hidden="true"><path class="k-poss" d="M1 5H33" stroke-width="2" stroke-dasharray="10 3"/></svg><span aria-hidden="true">≈</span> inferred hop</li><li><svg width="34" height="10" aria-hidden="true"><path class="k-red" d="M1 5H33" stroke-width="3"/></svg><span aria-hidden="true">▲</span> attacker-controlled</li><li><svg width="34" height="10" aria-hidden="true"><path class="k-cut" d="M1 5H12M22 5H33M13 1L21 9M21 1L13 9" stroke-width="2"/></svg><span aria-hidden="true">✕</span> cut by a fix</li><li><svg width="34" height="10" aria-hidden="true"><path class="k-nv" d="M1 5H33" stroke-width="2" stroke-dasharray="2 4"/></svg><span aria-hidden="true">?</span> not held or not visible</li></ul>
{{range .AgentPaths}}<div class="card ap t-{{.Tone}}" id="{{.ID}}" data-ap>
<p class="ag-h"><code>{{.Workflow}}</code> <span class="ag-k">{{.Agent}}</span>{{if .Mode}} <span class="adv"><span aria-hidden="true">▲</span> dangerous mode: {{.Mode}}</span>{{end}}</p>
<p class="ap-banner{{if eq .Tone "crit"}} crit{{end}}" data-ap-banner role="status">{{.Banner}}</p>
<div class="ap-canvas"><svg class="ap-svg" viewBox="0 0 1210 500" role="group" aria-label="Agent path diagram for {{.Workflow}}" aria-describedby="{{.ID}}-hops">
{{range .Zones}}<g class="ap-zone{{if .Danger}} danger{{end}}"><rect x="{{.X}}" y="{{.Y}}" width="{{.W}}" height="{{.H}}" rx="14"/><text class="t" x="{{.X}}" y="{{.Y}}" dx="14" dy="24">{{.Title}}</text><text class="s" x="{{.X}}" y="{{.Y}}" dx="14" dy="42">{{.Sub}}</text></g>
{{end}}{{range .Edges}}<g class="ap-edge ev-{{.Ev}}" data-to="{{.To}}"><path d="{{.D}}"/><text class="x" x="{{.MX}}" y="{{.MY}}">✕</text></g>
{{end}}{{range .Hops}}<g class="ap-node{{if not .Present}} off{{end}}{{if .Danger}} danger{{end}}{{if .Red}} red{{end}}" transform="translate({{.X}},{{.Y}})"{{if .Present}} data-n="{{.N}}" tabindex="0" role="button" aria-label="Hop {{.N}}: {{.Kind}}: {{.Title}}"{{end}}>{{if .Danger}}<rect class="ring" x="-5" y="-5" width="170" height="60" rx="12"/><text class="dml" x="0" y="-11">▲ dangerous mode</text>{{end}}<rect class="box" width="160" height="50" rx="9"/><g class="ap-ic c-{{.Tone}}" transform="translate(8 17) scale(.667)">{{nshape .Shape}}</g><text class="t" x="30" y="21">{{.Short}}</text><text class="s" x="30" y="38">{{.ShortSub}}</text></g>
{{end}}{{with index .Present 0}}<circle class="ap-dot" r="7" cx="{{.CX}}" cy="{{.CY}}" data-ap-dot/>{{end}}
</svg></div>
<div class="ap-card" data-ap-card aria-live="polite">{{with index .Present 0}}<p class="ap-k{{if or .Danger .Red}} crit{{end}}" data-k>Hop 1 · {{.Kind}}</p><p class="ap-h" data-h>{{.Title}}</p><p class="ap-d" data-d>{{.Detail}}</p><p class="ap-m{{if or .Danger .Red}} crit{{end}}" data-m>{{.Risk}}</p><span class="badge {{.Ev}}" data-ev><span aria-hidden="true">{{icon .Ev}}</span> {{.EvLabel}}</span>{{end}}</div>
<div class="ap-ctl" data-ap-ctl hidden><button type="button" data-act="restart" aria-label="Restart">↺</button><button type="button" data-act="prev" aria-label="Previous hop">‹</button><button type="button" class="ap-play" data-act="play" aria-pressed="false">Play</button><button type="button" data-act="next" aria-label="Next hop">›</button><span class="ap-count" data-count>1 / {{len .Present}}</span></div>
<ol class="ap-steps" id="{{.ID}}-hops" aria-label="Hops">{{range .Present}}<li class="{{if .Red}}red{{end}}{{if .Danger}} danger{{end}}" data-n="{{.N}}" data-kind="{{.Kind}}" data-title="{{.Title}}" data-detail="{{.Detail}}" data-risk="{{.Risk}}" data-ev="{{.Ev}}" data-evl="{{.EvLabel}}" data-cx="{{.CX}}" data-cy="{{.CY}}"><button type="button"><span class="ap-n">{{.N}}</span><span class="ap-l">{{.Kind}}</span><span class="ap-v">{{.Title}}</span></button><span class="vh"> {{.Detail}} {{.Risk}}. Evidence: {{.EvLabel}}.</span></li>
{{end}}</ol>
{{if .Fixes}}<fieldset class="ap-fix"><legend>What if we fix it?</legend>{{range .Fixes}}<label><input type="checkbox" data-cuts="{{.CutsAttr}}" data-chain="{{.Chain}}" disabled> <span><strong>{{.Label}}</strong> <span class="muted">{{.Detail}}</span>{{if .Command}} <code>{{.Command}}</code>{{end}}</span></label>
{{end}}</fieldset>{{end}}
<p class="note">Evidence on this path: {{.EvCount}}. Boxes with a dotted grey outline are hops this agent does not have.</p>
</div>
{{end}}</section>{{end}}{{if .BotMerge}}
<section aria-labelledby="ai-self-merge">
<h2 id="ai-self-merge">AI approve + self-merge</h2>
<p class="lede">{{.BotMergeLine}}</p>
{{range .BotMerge}}<div class="card agent t-{{if .Possible}}high{{else}}crit{{end}}">
<p class="ag-h"><code>{{.Repo}}</code> {{if .Possible}}<span class="badge nv"><span aria-hidden="true">?</span> possible: a deciding fact is not visible</span>{{else}}<span class="badge live"><span aria-hidden="true">✓</span> confirmed</span>{{end}}</p>
<p>{{ticks .Note}}</p>
<dl class="ag">
{{if .Who}}<dt>Who can use it</dt><dd>{{if .WhoPossible}}<span class="badge nv"><span aria-hidden="true">?</span> possible</span> {{end}}<code>{{.Who}}</code></dd>
{{end}}{{if .Reason}}<dt>Why no human review</dt><dd><code>{{.Reason}}</code></dd>
{{end}}{{if .App}}<dt>Merging App</dt><dd>{{.App}}</dd>
{{end}}{{if .Approve}}<dt>Actions can approve PRs</dt><dd>{{.Approve}}</dd>
{{end}}{{if .Script}}<dt>Merge rules</dt><dd>in <code>{{.Script}}</code> (read from the default branch, not run)</dd>
{{end}}{{if .Stale}}<dt>Stale approvals</dt><dd><span class="badge nv"><span aria-hidden="true">?</span> suspected, heuristic</span> {{.Stale}}</dd>
{{end}}{{if .KeyHolders}}<dt>Merge key</dt><dd>held by the AI step in <code>{{.KeyHolders}}</code></dd>
{{end}}{{if .Policy}}<dt>Self-editable policy</dt><dd><code>{{.Policy}}</code>: no CODEOWNERS owner, so a pull request can change the rules its AI review follows</dd>
{{else if .PolicyUnknown}}<dt>Self-editable policy</dt><dd><span class="badge nv"><span aria-hidden="true">?</span> not visible</span> CODEOWNERS could not be read</dd>
{{end}}</dl>
{{if .Fixes}}<ol class="ag-fix">{{range .Fixes}}<li>{{ticks .}}</li>{{end}}</ol>{{end}}
</div>
{{end}}<p class="note">A bot merge is found from the workflow files (and the repo scripts they run, read and never executed), joined with the default branch's rules. A deciding fact gop could not see (the bypass list, which App a token is for, the required reviews, whether GITHUB_TOKEN may approve) makes it possible, never confirmed. Stale approvals are a text match: confirm by hand. See docs/agents-in-ci.md.</p>
</section>{{end}}{{with .Ownership}}
<section aria-labelledby="org-ownership">
<h2 id="org-ownership">Org ownership</h2>
<p class="lede">{{.Line}}</p>
<div class="card"><ul class="ownh" aria-label="Accounts by number of orgs owned">{{range .Buckets}}<li class="t-{{.Tone}}"><span class="ol">{{.Label}}</span><span class="track" aria-hidden="true"><span class="seg cur {{.Width}}"></span></span><span class="on">{{.Accounts}} <span class="vh">{{if eq .Accounts 1}}account{{else}}accounts{{end}}</span></span></li>
{{end}}</ul></div>
<p class="note">{{.Note}}</p>
</section>{{end}}
<section aria-labelledby="coverage">
<h2 id="coverage">What gop could not see</h2>
{{if .Cov.Total}}<p class="lede">These facts are unknown, not absent: reach through them shows as possible, never as confirmed or as safe. The access below would let gop see them.</p>
<p class="note">{{.Cov.Line}}</p>
<ul class="gaps">{{range .CovGroups}}<li class="card gap"><p class="gap-t"><span class="gi" aria-hidden="true">?</span>{{.Title}}</p><p class="gap-s">{{.Facts}} {{if eq .Facts 1}}fact{{else}}facts{{end}} not visible{{if .Targets}}: {{range $i, $t := .Targets}}{{if $i}}, {{end}}<code>{{$t}}</code>{{end}}{{if .More}} and {{.More}} more{{end}}{{end}}</p></li>
{{end}}</ul>
{{if .LockLine}}<p class="note">{{.LockLine}}</p>
{{end}}<div class="card flush scroll"><table class="stack cov">
<caption class="vh">Coverage: facts the token could not see</caption>
<thead><tr><th scope="col">Where</th><th scope="col">Not visible</th><th scope="col" class="n">Facts</th><th scope="col">Why</th><th scope="col">Access that fixes it</th></tr></thead>
<tbody>{{range .Cov.Rows}}<tr><td><code>{{.Where}}</code></td><td>{{.Facts}}</td><td class="n" data-l="Facts">{{.N}}</td><td data-l="Why">{{.Reason}}</td><td data-l="Fix">{{.NeedsFix}}</td></tr>
{{end}}</tbody></table></div>
{{if .Cov.MoreLine}}<p class="note">{{.Cov.MoreLine}}</p>
{{end}}{{else}}{{if .LockLine}}<p class="note">{{.LockLine}}</p>
{{end}}<p class="card ok-note"><span aria-hidden="true">✓</span> Every fact gop looked for was visible to the token.</p>{{end}}
</section>
{{if .Pinned}}<section aria-labelledby="pinned">
<h2 id="pinned">Pinned, still reachable</h2>
<p class="lede">A SHA pin blocks a path only when everything the pinned action runs is pinned too. These pinned actions run a nested branch or tag ref:</p>
{{range .Pinned}}<div class="card pinned">
<p><code>{{.Action}}</code> (used by {{.Consumers}} {{if eq .Consumers 1}}workflow{{else}}workflows{{end}}) runs <code>{{.Via}}</code>{{if .ViaNote}} ({{.ViaNote}}){{end}}. <code>{{.Principal}}</code> can change it {{if .Path.Confirmed}}<span class="badge live"><span aria-hidden="true">✓</span> confirmed</span>{{else}}<span class="badge nv"><span aria-hidden="true">?</span> possible: a hop is not visible</span>{{end}}</p>
{{- if .Path.PushNote}}
<p class="ctx"><span aria-hidden="true">ⓘ</span> Context, not part of the score: {{.Path.PushNote}}</p>{{end}}
{{template "chain" .Path}}
</div>
{{end}}{{if .PinnedMoreLine}}<p class="note">{{.PinnedMoreLine}}</p>{{end}}</section>
{{end}}
<section aria-labelledby="top-paths">
<h2 id="top-paths">Top paths</h2>
{{if .Paths}}<p class="lede">How each top principal gets there, one hop at a time. Open a path to see every hop and its evidence; hover or focus a hop for the API it was read from (reversed: the evidence edge points the other way).</p>{{end}}
{{if .Paths}}<div class="card plist">{{end}}{{range .Paths}}<div class="pgroup"><h3><code>{{.Principal}}</code>{{if .Group}} <span class="src">one of {{.Group}}</span>{{end}} <span class="hopn">{{len .Paths}} {{if eq (len .Paths) 1}}path{{else}}paths{{end}}</span></h3>
{{range .Paths}}<details class="pathc{{if not .Confirmed}} is-poss{{end}}">
<summary>{{if .Confirmed}}<span class="badge live"><span aria-hidden="true">✓</span> confirmed</span>{{else}}<span class="badge nv"><span aria-hidden="true">?</span> possible: a hop is not visible</span>{{end}} <span class="to">to <code>{{.To}}</code></span> <span class="hopn">{{len .Hops}} {{if eq (len .Hops) 1}}hop{{else}}hops{{end}}</span></summary>
{{- if .Note}}
<p class="note">{{.Note}}</p>{{end}}
{{- if .Hardening}}
<p class="ctx"><span aria-hidden="true">ⓘ</span> Context, not part of the score: {{.Hardening}}</p>{{end}}
{{- if .PushNote}}
<p class="ctx"><span aria-hidden="true">ⓘ</span> Context, not part of the score: {{.PushNote}}</p>{{end}}
{{template "chain" .}}
</details>
{{end}}</div>
{{else}}<p class="note">No paths to show: no principal in this graph reaches a repo, secret, runner or cloud role.</p>{{end}}{{if .Paths}}</div>{{end}}
</section>
{{if .Orgs}}<section aria-labelledby="org-settings">
<h2 id="org-settings">Org settings</h2>
<p class="lede keys"><span class="g g-good"><span aria-hidden="true">✓</span> strong</span> <span class="g g-weak"><span aria-hidden="true">!</span> weak</span> <span class="g g-unk"><span aria-hidden="true">?</span> unknown: follow it for why</span></p>
<div class="card flush scroll"><table class="grid">
<caption class="vh">Org settings; a setting gop could not see reads unknown, linked to why</caption>
<thead><tr><th scope="col">Org</th>{{range settingTitles}}<th scope="col">{{.}}</th>{{end}}</tr></thead>
<tbody>{{range .Orgs}}<tr><th scope="row"><code>{{.Org}}</code></th>{{range .Cells}}{{if .NV}}<td class="g-unk tipcell"><a class="badge nv" href="#{{.Ref}}"><span aria-hidden="true">?</span> {{.Value}}</a><span class="tip">{{.Reason}}</span></td>{{else}}<td{{if .Tone}} class="g-{{.Tone}}"{{end}}>{{if eq .Tone "good"}}<span aria-hidden="true">✓</span> {{else if eq .Tone "weak"}}<span aria-hidden="true">!</span> {{end}}{{.Value}}</td>{{end}}{{end}}</tr>
{{end}}</tbody></table></div>
{{if .OrgWhy}}<h3 id="why-unknown">Why unknown</h3>
<ul class="card whys">{{range .OrgWhy}}<li id="{{.Anchor}}"><code>{{.Org}}</code><ul>{{range .Items}}<li><strong>{{.Settings}}</strong>: {{.Reason}}{{if .Fix}}. Access that fixes it: {{.Fix}}{{end}}</li>{{end}}</ul></li>
{{end}}</ul>{{end}}
</section>{{end}}
{{if .AppReach}}<section aria-labelledby="app-reach">
<h2 id="app-reach">App reach</h2>
<p class="lede">{{.AppReachLine}}</p>
<div class="card flush scroll"><table class="grid">
<caption class="vh">GitHub Apps per org that can read or write all code, by owner; an org whose Apps gop could not list reads unknown</caption>
<thead><tr><th scope="col">Org</th><th scope="col">Apps that can read all code</th><th scope="col">Of them can write</th><th scope="col">Apps on selected repos</th><th scope="col">Suspended</th><th scope="col">Apps reading all code</th></tr></thead>
<tbody>{{range .AppReach}}<tr><th scope="row"><code>{{.Org}}</code></th>{{if .Visible}}<td{{if .Personal}} class="g-weak"{{end}}>{{if .Personal}}<span aria-hidden="true">!</span> {{end}}{{.ReadAll}}</td><td>{{.WriteAll}}</td><td>{{.Selected}}</td><td class="n">{{.Suspended}}</td><td>{{.Apps}}</td>{{else}}<td class="g-unk" colspan="5"><a class="badge nv" href="#coverage"><span aria-hidden="true">?</span> unknown</a> installed Apps not visible to this token</td>{{end}}</tr>
{{end}}</tbody></table></div>
</section>
{{end}}{{if .RepoHardening}}<section aria-labelledby="repo-hardening">
<h2 id="repo-hardening">Repo hardening</h2>
<p class="lede">Context, not part of the score: default-branch protection, CODEOWNERS and secret scanning never change evidence, counts or scores. Each cell is repos where the fact holds / repos with the fact; repos gop could not read are counted as unknown, never as off.</p>
<p class="lede keys"><span class="g g-good"><span aria-hidden="true">✓</span> every repo</span> <span class="g g-weak"><span aria-hidden="true">!</span> some repos lack it</span> <span class="g g-unk"><span aria-hidden="true">?</span> some repos unknown</span></p>
<div class="card flush scroll"><table class="grid">
<caption class="vh">Repo hardening per org; unknown repos are counted separately</caption>
<thead><tr><th scope="col">Org</th><th scope="col">Repos</th><th scope="col">Protected default branch</th><th scope="col">Required reviews</th><th scope="col">CODEOWNERS covers workflows</th><th scope="col">Secret scanning</th><th scope="col">Push protection</th></tr></thead>
<tbody>{{range .RepoHardening}}<tr><th scope="row"><code>{{.Org}}</code></th><td>{{.Repos}}</td>{{range .Cells}}<td{{if .Tone}} class="g-{{.Tone}}"{{end}}>{{if eq .Tone "good"}}<span aria-hidden="true">✓</span> {{else if eq .Tone "weak"}}<span aria-hidden="true">!</span> {{else if eq .Tone "unk"}}<span aria-hidden="true">?</span> {{end}}{{.Value}}</td>{{end}}</tr>
{{end}}</tbody></table></div>
{{if .HardenRepos}}<h3 id="repo-hardening-top">Repos on the top paths</h3>
<ul class="card whys">{{range .HardenRepos}}<li><code>{{.Repo}}</code>: {{.State}}</li>
{{end}}</ul>{{if .HardenReposMoreLine}}<p class="note">{{.HardenReposMoreLine}}</p>{{end}}{{end}}
{{if .HardenFixes}}<h3 id="repo-hardening-fixes">Hardening suggestions</h3>
<p class="lede">Advisory: these settings are not counted as removing confirmed reach.</p>
<ul class="card whys">{{range .HardenFixes}}<li>{{.Description}} ({{.Reason}})</li>
{{end}}</ul>{{end}}
</section>{{end}}
</div>

<section id="gop-explore" hidden>
<h2 id="gop-explore-h" tabindex="-1">Explore paths</h2>
<p class="lede">Filter every embedded path. The view is saved in the address, so a link to it opens the same filters.</p>
<form id="gop-filters" class="filters">
<label>Evidence <select name="ev"><option value="">confirmed and possible</option><option value="confirmed">confirmed</option><option value="possible">possible</option></select></label>
<label>Ends at <select name="kind"><option value="">any</option><option value="oidc">oidc</option><option value="secret">secret</option><option value="runner">runner</option><option value="repo">repo</option><option value="cloud">cloud</option></select></label>
<label>Action ref <select name="ref"><option value="">any</option><option value="branch">branch</option><option value="tag">tag</option><option value="sha">sha</option></select></label>
<label>Principal <input name="q" type="search" placeholder="members:acme-app"></label>
<label>Through node <input name="via" type="search" placeholder="action:acme-actions/deploy@main"></label>
{{if .OrgNames}}<fieldset><legend>Orgs</legend>{{range .OrgNames}}<label><input type="checkbox" name="org" value="{{.}}"> {{.}}</label>{{end}}</fieldset>{{end}}
<button type="button" id="gop-reset">Reset</button>
</form>
{{if .Truncated}}<p class="note">{{.Truncated}}</p>{{end}}
<p id="gop-count" class="note" role="status" aria-live="polite"></p>
<div class="tabs" role="tablist" aria-label="Path views"><button type="button" role="tab" id="gop-tab-list" aria-controls="gop-list-panel" aria-selected="true">List</button><button type="button" role="tab" id="gop-tab-graph" aria-controls="gop-graph-panel" aria-selected="false" tabindex="-1">Graph</button></div>
<div id="gop-list-panel" role="tabpanel" aria-labelledby="gop-tab-list"><div id="gop-paths"></div></div>
<div id="gop-graph-panel" role="tabpanel" aria-labelledby="gop-tab-graph" hidden>
<p class="note">The filtered paths as one diagram, principals on the left, impact on the right, each hop drawn in control direction. Node shapes follow the kind: people are round (a ringed circle is attacker-controlled), code is angular, and targets (secrets, OIDC, cloud roles, runners) are square, shield or stadium shaped. Lines: solid is live, long dashes are inferred, dashed is audit, dash-dot is a supplied file, dotted with a question mark is not visible (unknown, not absent), thin dotted marked "stale" is an audit fact too old to confirm (possible only), and a thin grey line is an evidence class this report does not know, named in the hop's details. Select a node (click, or Tab to it and press Enter) to keep only the paths through it; select it again to clear. Hover or focus shows each hop's source.</p>
<fieldset id="gop-pins" class="pins" hidden><legend>Simulate a pin</legend><div id="gop-pin-options"></div></fieldset>
<p id="gop-graph-status" class="note" role="status" aria-live="polite"></p>
<div id="gop-graph" class="graph"></div>
<div id="gop-graph-detail" class="detail"></div>
<details class="path"><summary>Paths in this graph, as text</summary><ol id="gop-graph-text"></ol></details>
</div>
<h3>Fixes for the selected orgs</h3>
<div id="gop-fixes"></div>
{{if .OrgNames}}<h3>Org views</h3>
<p class="orglinks">{{range .OrgNames}}<a href="#/org/{{.}}">{{.}}</a> {{end}}</p>{{end}}
</section>

<section id="gop-orgview" hidden></section>
<aside id="is-drawer" class="drawer" role="dialog" aria-modal="false" aria-labelledby="is-drawer-t" hidden><div class="dr-h"><p id="is-drawer-t" class="dr-t" tabindex="-1">Issue</p><button type="button" id="is-close">Close</button></div><div id="is-drawer-body" class="dr-b"></div></aside>
</main>
</div>
<footer><div class="wrap">Generated by gop {{.Version}}. ` + footer + `</div></footer>
{{if .DataJSON}}<script type="application/json" id="gop-data">{{.DataJSON}}</script>
<script>` + scriptJS + `</script>{{end}}
</body>
</html>
{{define "agmodel"}}{{if .Model}}{{if .ModelPossible}}<span class="badge nv"><span aria-hidden="true">?</span> possible</span> {{end}}{{.Model}}{{else}}<span class="muted">not read</span>{{end}}{{end}}
{{define "chip"}}<span class="chip"><small>{{nkind .}}</small><code{{with ntitle .}} title="{{.}}"{{end}}>{{nshort .}}</code></span>{{end}}
{{- define "issues"}}<section id="issues" aria-labelledby="issues-h">
<h2 id="issues-h">Issues</h2>
{{if .Issues}}<p class="lede">{{.IssuesLine}}</p>
<ul class="is-sum" aria-label="Issues by severity and evidence"><li class="t-crit"><span class="k-label">Critical</span><strong>{{.IssueSum.Critical}}</strong></li><li class="t-high"><span class="k-label">High</span><strong>{{.IssueSum.High}}</strong></li><li class="t-med"><span class="k-label">Medium</span><strong>{{.IssueSum.Medium}}</strong></li><li class="t-ev"><span class="k-label">Evidence</span><span class="is-evs"><span class="sp"><span aria-hidden="true">✓</span> <strong>{{.IssueSum.Confirmed}}</strong> confirmed</span><span class="sp poss"><span aria-hidden="true">?</span> <strong>{{.IssueSum.Possible}}</strong> possible</span></span></li></ul>
<form id="is-filters" class="filters is-filters" hidden>
<label>Severity <select name="sev"><option value="">any</option><option value="critical">critical</option><option value="high">high</option><option value="medium">medium</option></select></label>
<label>Risk factor <select name="f"><option value="">any</option>{{range .IssueFactors}}<option value="{{.Key}}">{{.Label}}</option>{{end}}</select></label>
<label>Evidence <select name="ev"><option value="">confirmed and possible</option><option value="confirmed">confirmed</option><option value="possible">possible</option></select></label>{{if .IssueOwners}}
<label>Owner <select name="o"><option value="">any</option>{{range .IssueOwners}}<option value="{{.}}">{{.}}</option>{{end}}<option value="-">no known owner</option></select></label>{{end}}
<button type="button" id="is-reset">Reset</button>
</form>
<p id="is-count" class="note" role="status" aria-live="polite"></p>
<ol class="issues card flush" aria-label="Issues, most severe first">{{range .Issues}}<li class="is-row" data-sev="{{.Sev}}" data-f="{{.FactorKeys}}" data-ev="{{if .Confirmed}}confirmed{{else}}possible{{end}}" data-k="{{.Kind}}"{{if $.IssueOwners}} data-o="{{if .Owner}}{{.Owner}}{{else}}-{{end}}"{{end}}>
<details class="is-d{{if not .Confirmed}} is-p{{end}}" id="{{.ID}}"><summary class="is-s"><span class="is-sev"><span class="sev s-{{.Sev}}">{{.Sev}}</span></span><span class="is-main"><span class="is-t">{{.Title}}</span><span class="is-chips">{{range .Factors}}<span class="rf">{{.Label}}</span>{{end}}</span></span><span class="is-ev">{{if .Confirmed}}<span class="badge live"><span aria-hidden="true">✓</span> confirmed</span>{{else}}<span class="badge nv"><span aria-hidden="true">?</span> possible</span>{{end}}</span><span class="is-w"><code>{{.Where}}</code><span class="src">{{.WhereKind}} in {{.Org}}{{if .Used}}, used by {{.Used}}{{end}}{{if .Owner}}, owner {{.Owner}}{{end}}</span></span></summary>
<div class="is-b" data-is-body>
<h3 class="is-bt">{{.Title}}</h3>
<p class="is-why">{{ticks .Why}}</p>
{{if .Steps}}<h4>Path, hop by hop</h4>
<ol class="is-hops">{{range .Steps}}<li class="ev-{{.Ev}}{{if or .Red .Danger}} red{{end}}"><svg class="is-ic ap-ic c-{{.Tone}}" viewBox="0 0 24 24" aria-hidden="true">{{nshape .Shape}}</svg><span class="is-hb"><span class="is-hk">{{.Kind}}</span><span class="is-ht">{{.Title}}</span><span class="badge {{.Ev}}"><span aria-hidden="true">{{icon .Ev}}</span> {{.EvLabel}}</span></span></li>{{end}}</ol>
{{if .PathLink}}<p class="note"><a href="{{.PathLink}}">Step through this path and its fixes in Agent paths</a></p>{{end}}{{end}}
{{- with .Path}}<h4>Path, hop by hop</h4>
{{template "chain" .}}{{end}}
{{if .Facts}}<dl class="ag">{{range .Facts}}<dt>{{index . 0}}</dt><dd>{{ticks (index . 1)}}</dd>{{end}}</dl>{{end}}
{{if .Fixes}}<h4>Fix</h4>
<ol class="ag-fix">{{range .Fixes}}<li>{{ticks .}}</li>{{end}}</ol>{{end}}
{{if .Commands}}<h4>Model the fix</h4>
<ul class="is-cmds">{{range .Commands}}<li><code class="cmd">{{.}}</code></li>{{end}}</ul>{{end}}
</div></details></li>
{{end}}</ol>
<p id="is-none" class="note" hidden>No issue matches the filters.</p>
{{if .IssuesMoreLine}}<p class="note">{{.IssuesMoreLine}}</p>{{end}}<p class="note">Each issue joins facts gop already reports: an AI agent outsiders can start while it holds write, secrets or OIDC; a bot merge with no human review; an action with a known advisory that reaches secrets, self-hosted runners, OIDC or a cloud role; a SHA-pinned action that still runs a mutable ref. An issue is confirmed only when its deciding facts were read; one not visible fact makes it possible.</p>
{{else}}<p class="card ok-note"><span aria-hidden="true">✓</span> No issue: no AI agent outsiders can start with write, secrets or OIDC, no bot merge without human review, no advisory action reaching secrets or runners, and no pinned action running a mutable ref.</p>{{end}}
</section>
{{end}}
{{- define "chain"}}{{if .Hops}}<ol class="chain">{{with index .Hops 0}}<li>{{template "chip" .From}}</li>{{end}}
{{range .Hops}}<li><span class="hop" tabindex="0"><span class="hk">{{.Kind}}</span><span class="badge {{.Class}}"><span aria-hidden="true">{{icon .Class}}</span> {{.Evidence}}</span><span class="tip">{{if .SourceAPI}}source {{.SourceAPI}}{{else}}no source API recorded{{end}}{{if .Reverse}} (reversed){{end}}</span></span>{{template "chip" .To}}{{if .Reason}}<em>undecided: {{.Reason}}</em>{{end}}</li>
{{end}}</ol>{{end}}{{end}}`))
