package cli

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/cred"
	"github.com/vibexp/cli/internal/exitcode"
)

// Fabricated ids behind the "acme" team and "web-app" project slugs.
const (
	acmeTeamID   = "5d6e7f80-9a1b-4c2d-8e3f-405162738495"
	webAppProjID = "7a8b9c0d-1e2f-4a3b-9c4d-5e6f7a8b9c0d"
)

// slugCapture records the requests the slug server saw.
type slugCapture struct {
	paths         []string
	memoriesQuery string
}

// slugServer serves the team list, one project by slug, and the team's
// prompts/memories under the team UUID only — a slug in a path 404s.
func slugServer(t *testing.T, cap *slugCapture) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		cap.paths = append(cap.paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/teams":
			_, _ = w.Write([]byte(`{"teams":[{"id":"` + acmeTeamID + `","slug":"acme","name":"Acme"}],"total_count":1,"page":1,"page_size":100}`))
		case "/api/v1/" + acmeTeamID + "/projects/web-app":
			_, _ = w.Write([]byte(`{"id":"` + webAppProjID + `","slug":"web-app"}`))
		case "/api/v1/" + acmeTeamID + "/prompts/greet":
			_, _ = w.Write([]byte(`{"id":"pr-1","slug":"greet","title":"Greet","body":"hi"}`))
		case "/api/v1/" + acmeTeamID + "/projects":
			_, _ = w.Write([]byte(`{"id":"` + webAppProjID + `","slug":"web-app","name":"Web App"}`))
		case "/api/v1/" + acmeTeamID + "/scoped":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/v1/" + acmeTeamID + "/memories":
			cap.memoriesQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"memories":[],"page":1,"per_page":50,"total_count":0,"total_pages":1}`))
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"not found"}`))
		}
	})
	return httptest.NewServer(mux)
}

func TestTeamSlugResolvesToUUIDPath(t *testing.T) {
	var cap slugCapture
	srv := slugServer(t, &cap)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	out, errOut, code := runAuth(t, cfg, cs, nil, "", "--format", "json", "--team", "acme", "prompt", "get", "greet")
	if code != 0 {
		t.Fatalf("prompt get --team <slug> exit = %d, stderr=%q", code, errOut)
	}
	if !strings.Contains(out, `"slug":"greet"`) {
		t.Errorf("prompt not rendered: %q", out)
	}
	want := []string{"/api/v1/teams", "/api/v1/" + acmeTeamID + "/prompts/greet"}
	if strings.Join(cap.paths, " ") != strings.Join(want, " ") {
		t.Errorf("requests = %v, want %v (one lookup, then the UUID path)", cap.paths, want)
	}
}

func TestAPITeamPlaceholderResolvesSlug(t *testing.T) {
	var cap slugCapture
	srv := slugServer(t, &cap)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	if _, errOut, code := runAuth(t, cfg, cs, nil, "", "--team", "acme", "api", "GET", "/api/v1/{team}/scoped"); code != 0 {
		t.Fatalf("api {team} with a slug exit = %d, stderr=%q", code, errOut)
	}
	want := []string{"/api/v1/teams", "/api/v1/" + acmeTeamID + "/scoped"}
	if strings.Join(cap.paths, " ") != strings.Join(want, " ") {
		t.Errorf("requests = %v, want %v", cap.paths, want)
	}
}

func TestProjectSlugResolvesForListFilter(t *testing.T) {
	var cap slugCapture
	srv := slugServer(t, &cap)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "acme") // slug as the context default

	_, errOut, code := runAuth(t, cfg, cs, nil, "", "--format", "json", "--project", "web-app", "memory", "list")
	if code != 0 {
		t.Fatalf("memory list --project <slug> exit = %d, stderr=%q", code, errOut)
	}
	if !strings.Contains(cap.memoriesQuery, "project_id="+webAppProjID) {
		t.Errorf("project filter should carry the UUID: %q", cap.memoriesQuery)
	}
}

func TestUnknownTeamSlugIsUsageError(t *testing.T) {
	var cap slugCapture
	srv := slugServer(t, &cap)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	_, errOut, code := runAuth(t, cfg, cs, nil, "", "--team", "nope", "prompt", "get", "greet")
	if code != exitcode.UsageErr {
		t.Fatalf("unknown slug exit = %d, want 2", code)
	}
	if !strings.Contains(errOut, `"nope"`) || !strings.Contains(errOut, "vibexp team list") {
		t.Errorf("error should name the slug and suggest team list: %q", errOut)
	}
}

func TestUnscopedCommandSkipsTeamLookup(t *testing.T) {
	var cap slugCapture
	srv := slugServer(t, &cap)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "stale-slug") // a default that matches no team

	if _, errOut, code := runAuth(t, cfg, cs, nil, "", "team", "list"); code != 0 {
		t.Fatalf("team list exit = %d, stderr=%q", code, errOut)
	}
	if len(cap.paths) != 1 || !strings.HasPrefix(cap.paths[0], "/api/v1/teams") {
		t.Errorf("team list should make only its own request, got %v", cap.paths)
	}
}

// guardServer resolves the "acme"/"web-app" slugs and answers any other path
// under the team UUID with an empty, list-shaped body. A path that still
// carries a slug 404s.
func guardServer(t *testing.T, paths *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(guardHandler(paths))
}

// guardHandler is guardServer's handler.
func guardHandler(paths *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/teams":
			_, _ = w.Write([]byte(`{"teams":[{"id":"` + acmeTeamID + `","slug":"acme","name":"Acme"}],"total_count":1,"page":1,"page_size":100}`))
		case r.URL.Path == "/api/v1/"+acmeTeamID+"/projects/web-app":
			_, _ = w.Write([]byte(`{"id":"` + webAppProjID + `","slug":"web-app"}`))
		case r.URL.Path == "/api/v1/teams/"+acmeTeamID+"/members":
			_, _ = w.Write([]byte(`{"members":[]}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/"+acmeTeamID+"/"):
			_, _ = w.Write([]byte(`{"page":1,"per_page":50,"total_count":0,"total_pages":1}`))
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"not found"}`))
		}
	}
}

// TestTeamScopedCommandsResolveSlugs guards every team-scoped command against
// sending a slug where REST takes a UUID, whatever order the command builds
// its client and path in.
func TestTeamScopedCommandsResolveSlugs(t *testing.T) {
	const ownerID = "0f1e2d3c-4b5a-4968-8776-655443322110"
	for _, args := range [][]string{
		{"prompt", "get", "greet"},
		{"prompt", "list"},
		{"memory", "list"},
		{"memory", "list", "--project", "web-app"},
		{"memory", "get", ownerID},
		{"blueprint", "get", "bp", "--project", "web-app"},
		{"artifact", "get", "art", "--project", "web-app"},
		{"prompt", "lock", "greet", "--comment", "in use"},
		{"blueprint", "lock", "bp", "--comment", "in use", "--project", "web-app"},
		{"artifact", "unlock", "art", "--project", "web-app"},
		{"feed", "list"},
		{"search", "hello"},
		{"search", "hello", "--project", "web-app"},
		{"attachment", "list", "--owner-id", ownerID},
		{"relations", "list", "memory", ownerID},
		{"metadata", "keys", "--type", "memories"},
		{"status", "list", "--type", "artifact"},
		{"metadata", "keys", "--type", "memories", "--project", "web-app"},
		{"project", "list"},
		{"api", "GET", "/api/v1/{team}/scoped"},
	} {
		name := strings.Join(args, " ")
		t.Run(name, func(t *testing.T) {
			var paths []string
			srv := guardServer(t, &paths)
			defer srv.Close()
			cfg, cs := apiFixture(t, srv.URL, "")

			argv := append([]string{"--format", "json", "--team", "acme"}, args...)
			if _, errOut, code := runAuth(t, cfg, cs, nil, "", argv...); code != 0 {
				t.Fatalf("exit = %d, stderr=%q, requests=%v", code, errOut, paths)
			}
			if len(paths) < 2 || paths[0] != "/api/v1/teams" {
				t.Fatalf("requests = %v, want one team lookup then the command's own", paths)
			}
			for _, p := range paths[1:] {
				if !strings.HasPrefix(p, "/api/v1/"+acmeTeamID+"/") {
					t.Errorf("request path %q is not under the team UUID (requests %v)", p, paths)
				}
			}
		})
	}
}

// TestTeamMemberAddResolvesSlug covers the one team-scoped command whose path
// is /api/v1/teams/{id}/… rather than /api/v1/{team}/….
func TestTeamMemberAddResolvesSlug(t *testing.T) {
	const userID = "0f1e2d3c-4b5a-4968-8776-655443322110"
	var paths []string
	srv := guardServer(t, &paths)
	defer srv.Close()
	cfg, cs := apiFixture(t, srv.URL, "")

	argv := []string{"--format", "json", "--team", "acme", "team", "member", "add", userID, "--role", "member"}
	if _, errOut, code := runAuth(t, cfg, cs, nil, "", argv...); code != 0 {
		t.Fatalf("exit = %d, stderr=%q, requests=%v", code, errOut, paths)
	}
	want := []string{"/api/v1/teams", "/api/v1/teams/" + acmeTeamID + "/members"}
	if strings.Join(paths, " ") != strings.Join(want, " ") {
		t.Errorf("requests = %v, want %v", paths, want)
	}
}

func TestOAuthSlugLookupDiscoversOnce(t *testing.T) {
	var paths []string
	wellKnown := map[string]int{}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		wellKnown[r.URL.Path]++
		base := "http://" + r.Host
		_, _ = w.Write([]byte(`{"issuer":"` + base + `","authorization_endpoint":"` + base + `/authorize","token_endpoint":"` + base + `/token"}`))
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource", func(w http.ResponseWriter, r *http.Request) {
		wellKnown[r.URL.Path]++
		w.WriteHeader(http.StatusNotFound)
	})
	mux.Handle("/", guardHandler(&paths))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	cfg := &config.Store{Path: filepath.Join(dir, "config.yaml")}
	_ = cfg.Save(&config.File{CurrentContext: "dev", Contexts: []config.Context{{Name: "dev", BaseURL: srv.URL}}})
	cs := &cred.Store{Path: filepath.Join(dir, "credentials.json")}
	_ = cs.Save("dev", cred.Entry{
		Type: cred.TypeOAuth, ClientID: "client-1", AccessToken: "valid-access",
		RefreshToken: "refresh", ExpiresAt: time.Now().Add(time.Hour),
	})

	if _, errOut, code := runAuth(t, cfg, cs, nil, "", "--format", "json", "--team", "acme", "prompt", "get", "greet"); code != 0 {
		t.Fatalf("exit = %d, stderr=%q, requests=%v", code, errOut, paths)
	}
	for _, p := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource"} {
		if wellKnown[p] != 1 {
			t.Errorf("%s fetched %d times, want once for the lookup's client and the command's", p, wellKnown[p])
		}
	}
}
