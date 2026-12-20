package projectcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vibexp/cli/internal/clictx"
	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/cred"
	"github.com/vibexp/cli/internal/exitcode"
)

// All data below is fabricated.
const (
	teamID    = "0f5e0a1c-7d2b-4c3e-9a41-5b6c7d8e9f01"
	projectID = "3a9b8c7d-6e5f-4a3b-8c2d-1e0f9a8b7c61"
	createdID = "9c8d7e6f-5a4b-4c3d-8e2f-1a0b9c8d7e6f"
	created   = `{"id":"` + createdID + `","slug":"my-app","name":"My App","description":"Customer web app",` +
		`"git_url":"https://github.com/acme/my-app","homepage":"https://my-app.example.com","updated_at":"2026-12-20T00:00:00Z"}`
)

func fakeEnv(key string) string {
	if key == cred.EnvAPIKey {
		return "vxk_fabricated"
	}
	return ""
}

// request is what the fake server saw.
type request struct {
	method, path string
	body         map[string]any
}

// projectServer answers every request with status and body, recording each.
func projectServer(t *testing.T, status int, resp string, seen *[]request) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := request{method: r.Method, path: r.URL.Path}
		_ = json.NewDecoder(r.Body).Decode(&req.body)
		*seen = append(*seen, req)
		if status >= 400 {
			w.Header().Set("Content-Type", "application/problem+json")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}))
}

// runCreate executes `project create` against srv with the given runtime
// overrides and returns stdout, the exit code and the error.
func runCreate(t *testing.T, srv *httptest.Server, rt config.Runtime, args ...string) (string, int, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials.json")
	resolve := func() (*cred.Store, error) { return &cred.Store{Path: path}, nil }
	cmd := New(resolve, fakeEnv)
	var out bytes.Buffer
	cmd.SetArgs(append([]string{"create"}, args...))
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	rt.BaseURL = srv.URL
	err := cmd.ExecuteContext(clictx.WithRuntime(context.Background(), &rt))
	return out.String(), exitcode.FromError(err), err
}

var fullArgs = []string{"my-app", "--name", "My App", "--description", "Customer web app",
	"--git-url", "https://github.com/acme/my-app", "--homepage", "https://my-app.example.com"}

func TestCreateSendsOnePOSTWithExactlyTheGivenFields(t *testing.T) {
	var seen []request
	srv := projectServer(t, http.StatusCreated, created, &seen)
	defer srv.Close()

	// A project on the context must be ignored: neither in the path nor the body.
	out, code, err := runCreate(t, srv, config.Runtime{Team: teamID, Project: projectID, Format: "json"}, fullArgs...)
	if code != 0 {
		t.Fatalf("exit = %d, err = %v", code, err)
	}
	if len(seen) != 1 {
		t.Fatalf("requests = %d, want exactly 1", len(seen))
	}
	if got := seen[0]; got.method != http.MethodPost || got.path != "/api/v1/"+teamID+"/projects" {
		t.Errorf("request = %s %s, want POST /api/v1/%s/projects", got.method, got.path, teamID)
	}
	want := map[string]any{
		"slug": "my-app", "name": "My App", "description": "Customer web app",
		"git_url": "https://github.com/acme/my-app", "homepage": "https://my-app.example.com",
	}
	gotBody, _ := json.Marshal(seen[0].body)
	wantBody, _ := json.Marshal(want)
	if string(gotBody) != string(wantBody) {
		t.Errorf("body = %s, want %s", gotBody, wantBody)
	}
	// --format json is the raw API response.
	if strings.TrimSpace(out) != created {
		t.Errorf("json output = %q, want the raw response %q", out, created)
	}
}

func TestCreateOmitsOptionalFieldsNotGiven(t *testing.T) {
	var seen []request
	srv := projectServer(t, http.StatusCreated, created, &seen)
	defer srv.Close()

	if _, code, err := runCreate(t, srv, config.Runtime{Team: teamID, Format: "json"}, "my-app", "--name", "My App"); code != 0 {
		t.Fatalf("exit = %d, err = %v", code, err)
	}
	if len(seen) != 1 {
		t.Fatalf("requests = %d, want 1", len(seen))
	}
	got, _ := json.Marshal(seen[0].body)
	if string(got) != `{"name":"My App","slug":"my-app"}` {
		t.Errorf("body = %s, want only slug and name", got)
	}
}

func TestCreateOutputFormats(t *testing.T) {
	var seen []request
	srv := projectServer(t, http.StatusCreated, created, &seen)
	defer srv.Close()

	// --jq .id yields the new project's id for scripts (JSON-quoted string).
	out, code, err := runCreate(t, srv, config.Runtime{Team: teamID, JQ: ".id"}, fullArgs...)
	if code != 0 {
		t.Fatalf("--jq exit = %d, err = %v", code, err)
	}
	if got := strings.Trim(strings.TrimSpace(out), `"`); got != createdID {
		t.Errorf("--jq .id = %q, want %q", out, createdID)
	}

	// Piped default is one TSV record: SLUG NAME ID DESCRIPTION GIT_URL HOMEPAGE UPDATED.
	out, code, err = runCreate(t, srv, config.Runtime{Team: teamID}, fullArgs...)
	if code != 0 {
		t.Fatalf("tsv exit = %d, err = %v", code, err)
	}
	wantFields := []string{"my-app", "My App", createdID, "Customer web app",
		"https://github.com/acme/my-app", "https://my-app.example.com", "2026-12-20T00:00:00Z"}
	if got := strings.Split(strings.TrimRight(out, "\n"), "\t"); strings.Join(got, "|") != strings.Join(wantFields, "|") {
		t.Errorf("tsv fields = %q, want %q", got, wantFields)
	}

	// Table carries the detail headers, including ID.
	out, code, err = runCreate(t, srv, config.Runtime{Team: teamID, Format: "table"}, fullArgs...)
	if code != 0 {
		t.Fatalf("table exit = %d, err = %v", code, err)
	}
	for _, want := range []string{"SLUG", "NAME", "ID", "GIT_URL", "HOMEPAGE", createdID} {
		if !strings.Contains(out, want) {
			t.Errorf("table output missing %q: %q", want, out)
		}
	}
}

func TestCreateUsageErrorsSendNoRequest(t *testing.T) {
	tests := []struct {
		name string
		rt   config.Runtime
		args []string
		want string
	}{
		{"missing name", config.Runtime{Team: teamID}, []string{"my-app"}, "--name"},
		{"blank name", config.Runtime{Team: teamID}, []string{"my-app", "--name", "  "}, "--name"},
		{"blank slug", config.Runtime{Team: teamID}, []string{" ", "--name", "My App"}, "slug"},
		{"no slug", config.Runtime{Team: teamID}, []string{"--name", "My App"}, "slug"},
		{"two slugs", config.Runtime{Team: teamID}, []string{"a", "b", "--name", "My App"}, "slug"},
		{"no team", config.Runtime{Project: projectID}, []string{"my-app", "--name", "My App"}, "--team"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen []request
			srv := projectServer(t, http.StatusCreated, created, &seen)
			defer srv.Close()
			_, code, err := runCreate(t, srv, tc.rt, tc.args...)
			if code != exitcode.UsageErr {
				t.Fatalf("exit = %d, want %d (err = %v)", code, exitcode.UsageErr, err)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to mention %q", err, tc.want)
			}
			if len(seen) != 0 {
				t.Errorf("sent %d request(s), want none", len(seen))
			}
		})
	}
}

func TestCreateAPIErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		code   int
		want   []string
	}{
		{"conflict", http.StatusConflict,
			`{"title":"Conflict","status":409,"detail":"project slug already exists in this team","request_id":"req-409-fabricated"}`,
			exitcode.RuntimeErr, []string{"project slug already exists in this team", "req-409-fabricated"}},
		{"forbidden", http.StatusForbidden,
			`{"title":"Forbidden","status":403,"detail":"only team owners and admins can create projects","request_id":"req-403-fabricated"}`,
			exitcode.AuthErr, []string{"only team owners and admins can create projects"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen []request
			srv := projectServer(t, tc.status, tc.body, &seen)
			defer srv.Close()
			out, code, err := runCreate(t, srv, config.Runtime{Team: teamID, Format: "json"}, "my-app", "--name", "My App")
			if code != tc.code {
				t.Fatalf("exit = %d, want %d (err = %v)", code, tc.code, err)
			}
			for _, want := range tc.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to contain %q", err, want)
				}
			}
			if out != "" {
				t.Errorf("stdout = %q, want nothing on an error", out)
			}
		})
	}
}
