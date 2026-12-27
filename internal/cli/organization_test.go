package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/cred"
)

// orgServer answers /auth/me with the given organizations JSON fragment.
func orgServer(t *testing.T, organizations string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User"` + organizations + `}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

const oneOrg = `,"organizations":[{"id":"7c0a1f0e-52f3-4c39-9a5e-6f2b1f5a1c11","name":"Acme","slug":"acme","role":"member","permissions":[]}]`

func savedOrganization(t *testing.T, cfg *config.Store) string {
	t.Helper()
	f, err := cfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	return f.Find("dev").Organization
}

func TestContextRemembersOrganization(t *testing.T) {
	cfg, cs := apiFixture(t, orgServer(t, oneOrg).URL, "")
	must := func(stdin string, args ...string) string {
		t.Helper()
		out, errOut, code := runAuth(t, cfg, cs, nil, stdin, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, %q", args, code, errOut)
		}
		return out + errOut
	}

	// A context from an older CLI: status fills the organization in, without a
	// new login and without touching the credential.
	before, _ := cs.Get("dev")
	if out := must("", "auth", "status"); !strings.Contains(out, "Organization: Acme") {
		t.Errorf("status = %q", out)
	}
	if after, _ := cs.Get("dev"); after.APIKey != before.APIKey {
		t.Error("status changed the credential")
	}
	if out := must("", "config", "get-contexts"); !strings.Contains(out, "ORGANIZATION") || !strings.Contains(out, "Acme") {
		t.Errorf("get-contexts = %q", out)
	}
	must("", "config", "set-context", "dev", "--team", "backend")
	if got := savedOrganization(t, cfg); got != "Acme" {
		t.Errorf("set-context --team changed the organization to %q", got)
	}

	must("", "auth", "logout")
	if got := savedOrganization(t, cfg); got != "" {
		t.Errorf("after logout organization = %q", got)
	}
	if out := must(goodKey+"\n", "auth", "login", "--with-api-key"); !strings.Contains(out, "Organization: Acme") {
		t.Errorf("login = %q", out)
	}
	if got := savedOrganization(t, cfg); got != "Acme" {
		t.Errorf("after login organization = %q", got)
	}
	must("", "config", "set-context", "dev", "--base-url", "https://other.example.com")
	if got := savedOrganization(t, cfg); got != "" {
		t.Errorf("after moving the context to another server organization = %q", got)
	}
}

// A key or a server taken from the environment is not the context's own, so
// what it reports must not be recorded on the context.
func TestStatusWithEnvironmentOverrideLeavesContextAlone(t *testing.T) {
	srv := orgServer(t, oneOrg)
	for name, tt := range map[string]struct{ key, value, contextURL string }{
		"key":    {cred.EnvAPIKey, goodKey, srv.URL},
		"server": {"VIBEXP_BASE_URL", srv.URL, "https://own.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, cs := apiFixture(t, tt.contextURL, "")
			getenv := func(k string) string {
				if k == tt.key {
					return tt.value
				}
				return ""
			}
			if out, errOut, code := runAuth(t, cfg, cs, getenv, "", "auth", "status"); code != 0 || !strings.Contains(out, "Acme") {
				t.Fatalf("exit %d, %q %q", code, out, errOut)
			}
			if got := savedOrganization(t, cfg); got != "" {
				t.Errorf("organization = %q, want it unset", got)
			}
		})
	}
}

func TestTwoOrganizationsTwoContextsAndScopedTeamList(t *testing.T) {
	const (
		acmeID   = "11111111-1111-4111-8111-111111111111"
		betaID   = "22222222-2222-4222-8222-222222222222"
		betaTeam = "33333333-3333-4333-8333-333333333333"
		betaKey  = "vxk_beta_e2e_key_999999"
	)
	var seenTeamOrgIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/me":
			if r.Header.Get("Authorization") == "Bearer "+betaKey {
				_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User","organizations":[{"id":"` + betaID + `","name":"Beta","slug":"beta","role":"member","permissions":[],"default_team_id":"` + betaTeam + `"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User","organizations":[{"id":"` + acmeID + `","name":"Acme","slug":"acme","role":"member","permissions":[]}]}`))
		case "/api/v1/teams":
			seenTeamOrgIDs = append(seenTeamOrgIDs, r.URL.Query().Get("organization_id"))
			_, _ = w.Write([]byte(`{"teams":[],"page":1,"page_size":20,"total_count":0}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	cfg, cs := apiFixture(t, srv.URL, "")
	must := func(stdin string, args ...string) string {
		t.Helper()
		out, errOut, code := runAuth(t, cfg, cs, nil, stdin, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, %q", args, code, errOut)
		}
		return out + errOut
	}

	// Establish Acme on the initial context "dev".
	must("", "auth", "status")
	// Login with Beta's key creates and switches to "dev-beta".
	must(betaKey+"\n", "auth", "login", "--with-api-key")
	// team list on dev-beta passes Beta's organization_id.
	must("", "team", "list", "--format", "json")
	// Switch back to dev and list teams: passes Acme's organization_id.
	must("", "config", "use-context", "dev")
	must("", "team", "list", "--format", "json")

	if len(seenTeamOrgIDs) != 2 || seenTeamOrgIDs[0] != betaID || seenTeamOrgIDs[1] != acmeID {
		t.Errorf("team list organization_ids = %v, want [%s %s]", seenTeamOrgIDs, betaID, acmeID)
	}
}
