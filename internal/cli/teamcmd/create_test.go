package teamcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	orgID     = "7c0a1f0e-52f3-4c39-9a5e-6f2b1f5a1c11"
	ownerID   = "3f1d9c2e-5b7a-4c1d-9e2f-0a1b2c3d4e5f"
	createdID = "9c8d7e6f-5a4b-4c3d-8e2f-1a0b9c8d7e6f"
	created   = `{"id":"` + createdID + `","organization_id":"` + orgID + `","owner_id":"` + ownerID + `",` +
		`"name":"Platform","slug":"platform","description":"Core platform group","is_personal":false,` +
		`"role":"owner","permissions":["team.update","member.add"],"created_at":"2026-12-20T00:00:00Z","updated_at":"2026-12-20T00:00:00Z"}`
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
	query        url.Values
	body         map[string]any
}

// fakeServer answers every request with status and body, recording each.
func fakeServer(t *testing.T, status int, resp string, seen *[]request) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := request{method: r.Method, path: r.URL.Path, query: r.URL.Query()}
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
	t.Cleanup(srv.Close)
	return srv
}

// runTeam executes `team <args>` against srv with the given runtime and
// returns stdout, the exit code and the error.
func runTeam(t *testing.T, srv *httptest.Server, rt config.Runtime, args ...string) (string, int, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials.json")
	resolve := func() (*cred.Store, error) { return &cred.Store{Path: path}, nil }
	cmd := New(resolve, fakeEnv)
	var out bytes.Buffer
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	rt.BaseURL = srv.URL
	err := cmd.ExecuteContext(clictx.WithRuntime(context.Background(), &rt))
	return out.String(), exitcode.FromError(err), err
}

func bodyJSON(t *testing.T, body map[string]any) string {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreatePostsTeamWithTheGivenFields(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"all flags", []string{"--name", "Platform", "--description", "Core platform group",
			"--organization", orgID, "--owner", ownerID},
			`{"description":"Core platform group","name":"Platform","organization_id":"` + orgID + `","owner_id":"` + ownerID + `"}`},
		// A member of one organization may leave organization_id out.
		{"name only", []string{"--name", "Platform"}, `{"name":"Platform"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen []request
			srv := fakeServer(t, http.StatusCreated, created, &seen)
			// createTeam is not team-scoped: a context team is ignored.
			out, code, err := runTeam(t, srv, config.Runtime{Team: teamID, Format: "json"}, append([]string{"create"}, tc.args...)...)
			if code != 0 {
				t.Fatalf("exit = %d, err = %v", code, err)
			}
			if len(seen) != 1 || seen[0].method != http.MethodPost || seen[0].path != "/api/v1/teams" {
				t.Fatalf("requests = %+v, want one POST /api/v1/teams", seen)
			}
			if got := bodyJSON(t, seen[0].body); got != tc.want {
				t.Errorf("body = %s, want %s", got, tc.want)
			}
			if strings.TrimSpace(out) != created {
				t.Errorf("json output = %q, want the raw Team payload", out)
			}
		})
	}
}

func TestCreateWithoutTeamContextSucceeds(t *testing.T) {
	var seen []request
	srv := fakeServer(t, http.StatusCreated, created, &seen)
	if _, code, err := runTeam(t, srv, config.Runtime{}, "create", "--name", "Platform"); code != 0 {
		t.Fatalf("exit = %d, err = %v; create must not require --team", code, err)
	}
}

func TestCreateTableShowsTeamDetail(t *testing.T) {
	var seen []request
	srv := fakeServer(t, http.StatusCreated, created, &seen)
	out, code, err := runTeam(t, srv, config.Runtime{Format: "table"}, "create", "--name", "Platform")
	if code != 0 {
		t.Fatalf("exit = %d, err = %v", code, err)
	}
	for _, want := range []string{"SLUG", "NAME", "ID", "ORG", "PERMISSIONS", "platform", createdID, orgID, "team.update,member.add"} {
		if !strings.Contains(out, want) {
			t.Errorf("table output missing %q: %q", want, out)
		}
	}
}

func TestCreateUsageErrorsSendNoRequest(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"missing name", nil, "--name"},
		{"blank name", []string{"--name", " "}, "--name"},
		{"positional arg", []string{"Platform"}, "no arguments"},
		{"bad organization", []string{"--name", "P", "--organization", "acme"}, "--organization"},
		{"bad owner", []string{"--name", "P", "--owner", "jane"}, "--owner"},
		// Both bad: --organization is always reported first.
		{"both bad", []string{"--name", "P", "--organization", "acme", "--owner", "jane"}, "--organization"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen []request
			srv := fakeServer(t, http.StatusCreated, created, &seen)
			_, code, err := runTeam(t, srv, config.Runtime{}, append([]string{"create"}, tc.args...)...)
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
		{"forbidden names the org-admin requirement", http.StatusForbidden,
			`{"title":"Forbidden","status":403,"code":"FORBIDDEN","detail":"insufficient permissions","request_id":"req-403-fabricated"}`,
			exitcode.AuthErr, []string{"only organization owners and admins can create teams", "org.team.create", "insufficient permissions", "req-403-fabricated"}},
		{"bad request surfaces the server detail", http.StatusBadRequest,
			`{"title":"Bad Request","status":400,"detail":"organization_id is required for a member of several organizations","request_id":"req-400-fabricated"}`,
			exitcode.RuntimeErr, []string{"organization_id is required", "req-400-fabricated"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen []request
			srv := fakeServer(t, tc.status, tc.body, &seen)
			out, code, err := runTeam(t, srv, config.Runtime{Format: "json"}, "create", "--name", "Platform")
			if code != tc.code {
				t.Fatalf("exit = %d, want %d (err = %v)", code, tc.code, err)
			}
			assertErrContains(t, err, tc.want...)
			if strings.Contains(err.Error(), createForbidden) != (tc.status == http.StatusForbidden) {
				t.Errorf("org-admin hint must appear only on a 403: %v", err)
			}
			if out != "" {
				t.Errorf("stdout = %q, want nothing on an error", out)
			}
		})
	}
}

// assertErrContains fails unless err's message contains every want.
func assertErrContains(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want an error containing %q", wants)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to contain %q", err, want)
		}
	}
}
