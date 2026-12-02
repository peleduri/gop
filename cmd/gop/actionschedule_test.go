package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// actionRun runs one of the Action's step scripts with env and returns its
// exit code, stdout and stderr.
func actionRun(t *testing.T, bash, script string, env map[string]string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(bash, script)
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return ee.ExitCode(), stdout.String(), stderr.String()
	case err != nil:
		t.Fatal(err)
	}
	return 0, stdout.String(), stderr.String()
}

func readT(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// TestActionScheduledRuns runs the Action's collect and report steps
// (action/collect.sh, action/report.sh) the way the large-enterprise recipe
// does, against gop demo --size medium with a fake cache directory: the first
// run is full, the second incremental from the restored cache with no
// report, a third stops early and keeps its partial graph, and the fourth
// resumes it. gop collect is a stand-in (action/testdata/fake-gop-collect.sh);
// gop demo and gop report are the real binary.
func TestActionScheduledRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Action's scripts are tested on Windows by the action-smoke workflow")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	if testing.Short() {
		t.Skip("builds the gop binary")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "gop")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	abs := func(p string) string {
		a, err := filepath.Abs(filepath.Join("..", "..", p))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	collectSh, reportSh, stub := abs("action/collect.sh"), abs("action/report.sh"), abs("action/testdata/fake-gop-collect.sh")
	graphPath := filepath.Join(dir, "medium.json")
	if out, err := exec.Command(bin, "demo", "--size", "medium", "--seed", "1", "--out", graphPath).CombinedOutput(); err != nil {
		t.Fatalf("gop demo: %v\n%s", err, out)
	}
	cache := filepath.Join(dir, "cache") // the directory actions/cache restores and saves
	logPath := filepath.Join(dir, "collect.log")
	const token = "synthetic-token-value-0123"
	run := func(t *testing.T, name string, extra map[string]string) (string, map[string]string, string) {
		t.Helper()
		out := filepath.Join(dir, name)
		ghOut, summary := filepath.Join(dir, name+".output"), filepath.Join(dir, name+".summary")
		env := map[string]string{"GOP_BIN": stub, "REAL_GOP": bin, "STUB_GRAPH": graphPath, "STUB_LOG": logPath,
			"GOP_ENTERPRISE": "acme", "GOP_OUT": out, "GOP_INPUT_TOKEN": token, "GOP_CACHE_DIR": cache,
			"GOP_INCREMENTAL": "true", "GOP_FULL_EVERY": "7", "GITHUB_OUTPUT": ghOut, "GITHUB_STEP_SUMMARY": summary}
		for k, v := range extra {
			env[k] = v
		}
		code, stdout, stderr := actionRun(t, bash, collectSh, env)
		if code != 0 {
			t.Fatalf("%s: collect.sh exit %d\nstdout %s\nstderr %s", name, code, stdout, stderr)
		}
		for _, l := range strings.Split(stdout+stderr, "\n") {
			if strings.Contains(l, token) && l != "::add-mask::"+token {
				t.Errorf("%s: the token is printed: %q", name, l)
			}
		}
		if _, err := os.Stat(filepath.Join(out, "graph.json")); err != nil {
			t.Errorf("%s: no graph.json: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(out, "stats.json")); err != nil {
			t.Errorf("%s: no stats.json: %v", name, err)
		}
		return out, map[string]string{"output": readT(t, ghOut), "summary": readT(t, summary), "stdout": stdout}, lastLine(readT(t, logPath))
	}

	// 1: full run, then the default html report.
	out, res, call := run(t, "run1", nil)
	if !strings.HasPrefix(call, "mode=full token=set app= inputs= ") {
		t.Errorf("run1 call %q: want a full token-mode run with the input variables unset", call)
	}
	for _, flag := range []string{"--enterprise acme", "--stats-out " + out + "/stats.json", "--cache-dir " + cache + " --resume", "--incremental --full-every 7"} {
		if !strings.Contains(call, flag) {
			t.Errorf("run1 call lacks %q: %s", flag, call)
		}
	}
	if strings.Contains(call, "--max-requests") || strings.Contains(call, "--parallel") || strings.Contains(call, "--reserve") {
		t.Errorf("run1 passes a flag whose input is empty: %s", call)
	}
	if res["output"] != "partial=false\n" {
		t.Errorf("run1 output %q", res["output"])
	}
	if st, err := os.Stat(cache); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("cache dir mode: %v %v, want 0700", st.Mode().Perm(), err)
	}
	if code, so, se := actionRun(t, bash, reportSh, map[string]string{"GOP_BIN": stub, "REAL_GOP": bin, "GOP_OUT": out}); code != 0 {
		t.Fatalf("report.sh: %d %s %s", code, so, se)
	}
	if b := readT(t, filepath.Join(out, "report.html")); !strings.Contains(b, "<html") {
		t.Error("run1: no HTML report")
	}

	// 2: the restored cache makes it incremental; report-format none renders nothing.
	out, _, call = run(t, "run2", nil)
	if !strings.HasPrefix(call, "mode=incremental ") {
		t.Errorf("run2 call %q: want incremental", call)
	}
	code, so, _ := actionRun(t, bash, reportSh, map[string]string{"GOP_BIN": stub, "REAL_GOP": bin, "GOP_OUT": out, "GOP_REPORT_FORMAT": "none"})
	if code != 0 || !strings.Contains(so, "no report rendered") {
		t.Errorf("report-format none: %d %q", code, so)
	}
	if m, _ := filepath.Glob(filepath.Join(out, "report.*")); len(m) != 0 {
		t.Errorf("report-format none rendered %v", m)
	}

	// 3: a run stopped by max-requests keeps its partial graph and passes.
	_, res, call = run(t, "run3", map[string]string{"STUB_PARTIAL": "1", "GOP_MAX_REQUESTS": "50", "GOP_RESERVE": "500"})
	if !strings.Contains(call, "--max-requests 50") || !strings.Contains(call, "--reserve 500") {
		t.Errorf("run3 call %q", call)
	}
	if res["output"] != "partial=true\n" || !strings.Contains(res["summary"], "partial graph") || !strings.Contains(res["stdout"], "::warning::") {
		t.Errorf("run3: output %q summary %q stdout %q", res["output"], res["summary"], res["stdout"])
	}

	// 4: the next run resumes the stopped one from the cache.
	_, res, call = run(t, "run4", nil)
	if !strings.HasPrefix(call, "mode=resume ") || !strings.Contains(res["stdout"], "resuming it from the cache") {
		t.Errorf("run4 call %q stdout %q: want a resumed run", call, res["stdout"])
	}

	// App mode passes --parallel and the App credentials, never the token.
	_, _, call = run(t, "app", map[string]string{"GOP_INPUT_APP_ID": "123", "GOP_INPUT_APP_KEY": "line-one\nline-two", "GOP_PARALLEL": "8"})
	if !strings.Contains(call, "token= app=set") || !strings.Contains(call, "--parallel 8") {
		t.Errorf("app call %q", call)
	}

	// md and json reports.
	for _, f := range []string{"md", "json"} {
		if code, so, se := actionRun(t, bash, reportSh, map[string]string{"GOP_BIN": stub, "REAL_GOP": bin, "GOP_OUT": out, "GOP_REPORT_FORMAT": f}); code != 0 {
			t.Errorf("report-format %s: %d %s %s", f, code, so, se)
		}
		if st, err := os.Stat(filepath.Join(out, "report."+f)); err != nil || st.Size() == 0 {
			t.Errorf("report-format %s: no report.%s: %v", f, f, err)
		}
	}
}

// TestActionCollectRejects checks the inputs collect.sh refuses before gop
// runs.
func TestActionCollectRejects(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tested on Windows by the action-smoke workflow")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "action", "collect.sh"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := filepath.Abs(filepath.Join("..", "..", "action", "report.sh"))
	if err != nil {
		t.Fatal(err)
	}
	base := func() map[string]string {
		return map[string]string{"GOP_BIN": "false", "GOP_ENTERPRISE": "acme", "GOP_OUT": t.TempDir(), "GOP_INPUT_TOKEN": "synthetic"}
	}
	for name, tc := range map[string]struct {
		set  map[string]string
		want string
	}{
		"incremental without cache": {map[string]string{"GOP_INCREMENTAL": "true"}, "incremental needs cache-dir"},
		"bad incremental":           {map[string]string{"GOP_INCREMENTAL": "yes"}, `incremental must be "true" or "false"`},
		"bad parallel":              {map[string]string{"GOP_PARALLEL": "4x"}, "parallel must be a whole number"},
		"negative max-requests":     {map[string]string{"GOP_MAX_REQUESTS": "-1"}, "max-requests must be a whole number"},
		"no credentials":            {map[string]string{"GOP_INPUT_TOKEN": ""}, "set app-id and app-private-key"},
		"half App":                  {map[string]string{"GOP_INPUT_APP_ID": "1"}, "needs both app-id and app-private-key"},
	} {
		env := base()
		for k, v := range tc.set {
			env[k] = v
		}
		code, stdout, _ := actionRun(t, bash, script, env)
		if code != 1 || !strings.Contains(stdout, tc.want) {
			t.Errorf("%s: exit %d stdout %q, want 1 and %q", name, code, stdout, tc.want)
		}
	}
	code, stdout, _ := actionRun(t, bash, report, map[string]string{"GOP_BIN": "false", "GOP_OUT": t.TempDir(), "GOP_REPORT_FORMAT": "pdf"})
	if code != 1 || !strings.Contains(stdout, "report-format must be html, md, json or none") {
		t.Errorf("report-format pdf: %d %q", code, stdout)
	}
}
