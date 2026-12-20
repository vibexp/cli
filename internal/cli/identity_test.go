package cli

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/cred"
	"github.com/vibexp/cli/internal/exitcode"
)

// identityServer emulates /auth/me, /teams, and /{team}/projects. It records
// the last teams-list query so pagination mapping can be asserted.
func identityServer(t *testing.T, gotQuery *url.Values) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/auth/me", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User","created_at":"2026-01-01T00:00:00Z","is_instance_admin":false,"onboarding_completed":true}`))
	})
	mux.HandleFunc("/api/v1/teams", func(w http.ResponseWriter, r *http.Request) {
		if gotQuery != nil {
			*gotQuery = r.URL.Query()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"teams":[
			{"slug":"acme","name":"Acme","member_count":4,"role":"owner","permissions":["read","write"]},
			{"slug":"beta","name":"Beta","member_count":1,"role":"viewer","permissions":["read"]}
		],"page":1,"per_page":50,"total_count":2,"total_pages":1}`))
	})
	mux.HandleFunc("/api/v1/"+testTeamID+"/projects", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"projects":[
			{"slug":"proj-a","name":"Project A","description":"first","updated_at":"2026-02-01T00:00:00Z"}
		],"page":1,"per_page":50,"total_count":1,"total_pages":1}`))
	})
	return httptest.NewServer(mux)
}

func TestWhoamiJSONByteIdentical(t *testing.T) {
	srv := identityServer(t, nil)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	out, _, code := runAuth(t, cfg, cs, nil, "", "--format", "json", "whoami")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(out, `"email":"dev@example.com"`) || !strings.Contains(out, `"id":"u-1"`) {
		t.Errorf("whoami json missing identity: %q", out)
	}
}

func TestWhoamiDefaultTSV(t *testing.T) {
	srv := identityServer(t, nil)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	// Non-TTY default → TSV of the single identity row (no header, no color).
	out, _, code := runAuth(t, cfg, cs, nil, "", "whoami")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("piped output must have no color: %q", out)
	}
	if !strings.Contains(out, "u-1") || !strings.Contains(out, "Dev User") || !strings.Contains(out, "dev@example.com") {
		t.Errorf("whoami TSV missing fields: %q", out)
	}
}

func TestTeamListColumnsUsePermissions(t *testing.T) {
	srv := identityServer(t, nil)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	// Force table to check headers + the permissions summary column.
	out, _, code := runAuth(t, cfg, cs, nil, "", "--format", "table", "team", "list")
	if code != 0 {
		t.Fatalf("exit = %d, out=%q", code, out)
	}
	for _, want := range []string{"SLUG", "NAME", "MEMBERS", "PERMISSIONS", "acme", "read,write", "beta"} {
		if !strings.Contains(out, want) {
			t.Errorf("team list missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ROLE") {
		t.Error("team list must summarize permissions, not role")
	}
}

func TestTeamListPaginationFlagsMapToQuery(t *testing.T) {
	var q url.Values
	srv := identityServer(t, &q)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	if _, _, code := runAuth(t, cfg, cs, nil, "", "team", "list", "--limit", "5", "--page", "2"); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	// listTeams reads page_size and ignores limit.
	if q.Get("page_size") != "5" || q.Get("page") != "2" || q.Has("limit") {
		t.Errorf("pagination not mapped to query: %v", q)
	}

	// listTeams takes no offset, so --offset is not a flag: exit 2, nothing sent.
	q = nil
	if _, _, code := runAuth(t, cfg, cs, nil, "", "team", "list", "--offset", "10"); code != exitcode.UsageErr {
		t.Errorf("--offset exit = %d, want 2", code)
	}
	if q != nil {
		t.Errorf("--offset still sent a request: %v", q)
	}
}

func TestProjectListResolvesTeamFromContext(t *testing.T) {
	srv := identityServer(t, nil)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, testTeamID) // default team on context

	out, _, code := runAuth(t, cfg, cs, nil, "", "project", "list")
	if code != 0 {
		t.Fatalf("exit = %d, out=%q", code, out)
	}
	if !strings.Contains(out, "proj-a") {
		t.Errorf("project list missing project: %q", out)
	}
}

func TestProjectListTeamViaFlag(t *testing.T) {
	srv := identityServer(t, nil)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "") // no context default

	out, _, code := runAuth(t, cfg, cs, nil, "", "--team", testTeamID, "project", "list")
	if code != 0 {
		t.Fatalf("exit = %d, out=%q", code, out)
	}
	if !strings.Contains(out, "proj-a") {
		t.Errorf("project list --team missing project: %q", out)
	}
}

func TestProjectListNoTeamIsUsageError(t *testing.T) {
	srv := identityServer(t, nil)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "") // no team anywhere

	_, errOut, code := runAuth(t, cfg, cs, nil, "", "project", "list")
	if code != exitcode.UsageErr {
		t.Fatalf("no-team exit = %d, want 2", code)
	}
	for _, want := range []string{"--team", "VIBEXP_TEAM", "set-context"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("error should name %q: %q", want, errOut)
		}
	}
}

func TestNoBaseURLIsUsageErrorNamingEnv(t *testing.T) {
	cases := map[string][]string{
		"whoami":     {"whoami"},
		"api":        {"api", "GET", "/api/v1/things"},
		"auth login": {"auth", "login", "--with-api-key"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, cs := apiFixture(t, "", "") // context "dev" with no base URL
			_, errOut, code := runAuth(t, cfg, cs, nil, "vxk_api_test_key_123456\n", args...)
			if code != exitcode.UsageErr {
				t.Fatalf("no-base-URL exit = %d, want 2: %q", code, errOut)
			}
			for _, want := range []string{"VIBEXP_BASE_URL", "set-context dev "} {
				if !strings.Contains(errOut, want) {
					t.Errorf("error should name %q: %q", want, errOut)
				}
			}
		})
	}
}

func TestNoContextNoBaseURLNamesEnv(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Store{Path: filepath.Join(dir, "config.yaml")} // no config file at all
	cs := &cred.Store{Path: filepath.Join(dir, "credentials.json")}
	getenv := func(k string) string {
		if k == "VIBEXP_API_KEY" {
			return "vxk_api_test_key_123456"
		}
		return ""
	}
	_, errOut, code := runAuth(t, cfg, cs, getenv, "", "whoami")
	if code != exitcode.UsageErr {
		t.Fatalf("no-context exit = %d, want 2: %q", code, errOut)
	}
	for _, want := range []string{"VIBEXP_BASE_URL", "set-context <name> "} {
		if !strings.Contains(errOut, want) {
			t.Errorf("error should name %q: %q", want, errOut)
		}
	}
}

func TestProjectCreateTeamSlugResolvesToUUIDPath(t *testing.T) {
	var cap slugCapture
	srv := slugServer(t, &cap)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	out, errOut, code := runAuth(t, cfg, cs, nil, "", "--team", "acme", "--jq", ".id", "project", "create", "web-app", "--name", "Web App")
	if code != 0 {
		t.Fatalf("project create --team <slug> exit = %d, stderr=%q", code, errOut)
	}
	if got := strings.Trim(strings.TrimSpace(out), `"`); got != webAppProjID {
		t.Errorf("--jq .id = %q, want %q", out, webAppProjID)
	}
	want := []string{"/api/v1/teams", "/api/v1/" + acmeTeamID + "/projects"}
	if strings.Join(cap.paths, " ") != strings.Join(want, " ") {
		t.Errorf("paths = %v, want %v", cap.paths, want)
	}
}

func TestProjectCreateMissingSlugIsUsageError(t *testing.T) {
	srv := identityServer(t, nil)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, testTeamID)

	if _, errOut, code := runAuth(t, cfg, cs, nil, "", "project", "create", "--name", "My App"); code != exitcode.UsageErr {
		t.Fatalf("missing slug exit = %d, want 2 (stderr=%q)", code, errOut)
	}
}
