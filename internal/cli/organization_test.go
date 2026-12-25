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

func TestWhoamiShowsOrganization(t *testing.T) {
	for name, tt := range map[string]struct{ organizations, want string }{
		"bound credential":   {oneOrg, "\tdev@example.com\tAcme\n"},
		"several":            {`,"organizations":[{"name":"Acme"},{"name":"Beta"}]`, "\tdev@example.com\tAcme, Beta\n"},
		"older platform":     {"", "\tdev@example.com\t\n"},
		"lookup failed: nil": {`,"organizations":null`, "\tdev@example.com\t\n"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, cs := apiFixture(t, orgServer(t, tt.organizations).URL, "")
			out, errOut, code := runAuth(t, cfg, cs, nil, "", "whoami")
			if code != 0 || !strings.HasSuffix(out, tt.want) {
				t.Fatalf("exit %d, out %q, stderr %q; want suffix %q", code, out, errOut, tt.want)
			}
		})
	}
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

func TestOrganizationNameStaysOnOneLine(t *testing.T) {
	cfg, cs := apiFixture(t, orgServer(t, `,"organizations":[{"id":"7c0a1f0e-52f3-4c39-9a5e-6f2b1f5a1c11","name":"A\u001b[31m\tB\nC","slug":"a","role":"member","permissions":[]}]`).URL, "")
	if _, errOut, code := runAuth(t, cfg, cs, nil, "", "auth", "status"); code != 0 {
		t.Fatalf("exit %d, %q", code, errOut)
	}
	if got := savedOrganization(t, cfg); strings.ContainsAny(got, "\x1b\t\n") {
		t.Errorf("organization = %q", got)
	}
}
