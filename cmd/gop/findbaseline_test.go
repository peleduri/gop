package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeRun is one entry of the fake workflow runs list.
type fakeRun struct {
	ID       int64
	Event    string
	HeadRepo string // "" means head_repository is null (a deleted fork)
	Branch   string
}

// TestActionFindBaseline runs the Action's baseline lookup
// (action/find-baseline.sh) against a fake GitHub API, with gh replaced by
// action/testdata/fake-gh.sh. Only push, schedule and workflow_dispatch runs
// of the scanning repository on its default branch may become the baseline.
func TestActionFindBaseline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash may resolve to WSL on Windows")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	for _, tool := range []string{"curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	abs := func(p string) string {
		a, err := filepath.Abs(filepath.Join("..", "..", p))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	script, shim := abs("action/find-baseline.sh"), abs("action/testdata/fake-gh.sh")
	binDir := t.TempDir()
	if err := os.Symlink(shim, filepath.Join(binDir, "gh")); err != nil {
		t.Fatal(err)
	}

	const (
		repo     = "acme/acme-posture"
		thisRun  = "900"
		workflow = "7"
	)

	for _, tc := range []struct {
		name      string
		runs      []fakeRun
		artifacts map[int64]bool // run ID -> has an unexpired gop-posture artifact
		expired   map[int64]bool // run ID -> has only an expired one
		noRunRead bool           // this run cannot be read (no actions: read)
		wantCode  int
		wantRun   string // "" means found=false
		wantLog   string
		noLookup  []int64 // runs whose artifacts must never be listed
	}{
		{
			name: "fork pull_request run named like the default branch is skipped",
			runs: []fakeRun{
				{803, "pull_request", "bob/acme-posture", "main"},
				{802, "schedule", repo, "main"},
			},
			artifacts: map[int64]bool{803: true, 802: true},
			wantRun:   "802",
			wantLog:   "baseline from run 802",
			noLookup:  []int64{803},
		},
		{
			name: "schedule run listed before a fork run is picked",
			runs: []fakeRun{
				{805, "schedule", repo, "main"},
				{804, "pull_request", "bob/acme-posture", "main"},
			},
			artifacts: map[int64]bool{805: true, 804: true},
			wantRun:   "805",
			wantLog:   "baseline from run 805",
			noLookup:  []int64{804},
		},
		{
			name: "only a fork run means no baseline",
			runs: []fakeRun{
				{810, "pull_request", "bob/acme-posture", "main"},
				{809, "pull_request_target", "bob/acme-posture", "main"},
			},
			artifacts: map[int64]bool{810: true, 809: true},
			wantLog:   "no baseline, skipping",
			noLookup:  []int64{810, 809},
		},
		{
			name: "same-repo pull_request and workflow_run events are skipped",
			runs: []fakeRun{
				{820, "pull_request", repo, "main"},
				{819, "pull_request_target", repo, "main"},
				{818, "workflow_run", repo, "main"},
				{817, "push", repo, "main"},
			},
			artifacts: map[int64]bool{820: true, 819: true, 818: true, 817: true},
			wantRun:   "817",
			wantLog:   "baseline from run 817",
			noLookup:  []int64{820, 819, 818},
		},
		{
			name: "null head repository and other head branch are skipped",
			runs: []fakeRun{
				{830, "schedule", "", "main"},
				{829, "schedule", repo, "release"},
				{828, "workflow_dispatch", repo, "main"},
			},
			artifacts: map[int64]bool{830: true, 829: true, 828: true},
			wantRun:   "828",
			wantLog:   "baseline from run 828",
			noLookup:  []int64{830, 829},
		},
		{
			name: "this run and runs without an unexpired artifact are skipped",
			runs: []fakeRun{
				{900, "schedule", repo, "main"},
				{842, "schedule", repo, "main"},
				{841, "schedule", repo, "main"},
				{840, "schedule", "Acme/Acme-Posture", "main"},
			},
			artifacts: map[int64]bool{900: true, 840: true},
			expired:   map[int64]bool{841: true},
			wantRun:   "840",
			wantLog:   "baseline from run 840",
			noLookup:  []int64{900},
		},
		{
			name:      "unreadable run asks for actions: read",
			noRunRead: true,
			wantCode:  1,
			wantLog:   "needs 'actions: read'",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			listed := map[string]bool{}
			mux := http.NewServeMux()
			writeJSON := func(w http.ResponseWriter, v any) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(v)
			}
			mux.HandleFunc("GET /repos/acme/acme-posture/actions/runs/"+thisRun, func(w http.ResponseWriter, _ *http.Request) {
				if tc.noRunRead {
					http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
					return
				}
				writeJSON(w, map[string]any{"id": 900, "workflow_id": 7})
			})
			mux.HandleFunc("GET /repos/acme/acme-posture", func(w http.ResponseWriter, _ *http.Request) {
				writeJSON(w, map[string]any{"full_name": repo, "default_branch": "main"})
			})
			mux.HandleFunc("GET /repos/acme/acme-posture/actions/workflows/"+workflow+"/runs", func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Get("status") != "success" || q.Get("branch") != "main" {
					http.Error(w, "bad runs query", http.StatusBadRequest)
					return
				}
				out := []map[string]any{}
				for _, run := range tc.runs {
					var head any
					if run.HeadRepo != "" {
						head = map[string]any{"full_name": run.HeadRepo}
					}
					out = append(out, map[string]any{
						"id": run.ID, "event": run.Event, "head_branch": run.Branch,
						"head_repository": head, "status": "completed", "conclusion": "success",
					})
				}
				writeJSON(w, map[string]any{"total_count": len(out), "workflow_runs": out})
			})
			mux.HandleFunc("GET /repos/acme/acme-posture/actions/runs/{id}/artifacts", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("name") != "gop-posture" {
					http.Error(w, "bad artifact name", http.StatusBadRequest)
					return
				}
				id := r.PathValue("id")
				mu.Lock()
				listed[id] = true
				mu.Unlock()
				arts := []map[string]any{}
				for _, run := range tc.runs {
					if strconv.FormatInt(run.ID, 10) != id {
						continue
					}
					if tc.artifacts[run.ID] {
						arts = append(arts, map[string]any{"name": "gop-posture", "expired": false})
					}
					if tc.expired[run.ID] {
						arts = append(arts, map[string]any{"name": "gop-posture", "expired": true})
					}
				}
				writeJSON(w, map[string]any{"total_count": len(arts), "artifacts": arts})
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			outFile := filepath.Join(t.TempDir(), "github_output")
			cmd := exec.Command(bash, script)
			cmd.Env = []string{
				"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"HOME=" + t.TempDir(),
				"GOP_FAKE_GH_URL=" + srv.URL,
				"GITHUB_REPOSITORY=" + repo,
				"GITHUB_RUN_ID=" + thisRun,
				"GITHUB_OUTPUT=" + outFile,
				"GOP_BASELINE_NAME=gop-posture",
			}
			var log bytes.Buffer
			cmd.Stdout, cmd.Stderr = &log, &log
			err := cmd.Run()
			code := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != tc.wantCode || !strings.Contains(log.String(), tc.wantLog) {
				t.Fatalf("exit %d, want %d with %q; log:\n%s", code, tc.wantCode, tc.wantLog, log.String())
			}
			if tc.wantCode != 0 {
				return
			}
			got, err := os.ReadFile(outFile)
			if err != nil {
				t.Fatal(err)
			}
			want := "found=false\n"
			if tc.wantRun != "" {
				want = "found=true\nrun-id=" + tc.wantRun + "\n"
			}
			if string(got) != want {
				t.Errorf("GITHUB_OUTPUT %q, want %q", got, want)
			}
			mu.Lock()
			defer mu.Unlock()
			for _, id := range tc.noLookup {
				if listed[strconv.FormatInt(id, 10)] {
					t.Errorf("artifacts of run %d were listed; that run must be rejected before", id)
				}
			}
		})
	}
}
