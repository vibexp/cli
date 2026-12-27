package authcmd

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	vibexp "github.com/vibexp/api-client-go"

	"github.com/vibexp/cli/internal/clictx"
	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/cred"
)

const orgTestKey = "vxk_org_test_key_123456"

// orgFixture runs `auth` subcommands on context "dev" against a server whose
// /auth/me answers with the given organizations.
type orgFixture struct {
	config *config.Store
	creds  *cred.Store
	rt     config.Runtime
	envKey string
}

func newOrgFixture(t *testing.T, organizations string) *orgFixture {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User","organizations":` + organizations + `}`))
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	f := &orgFixture{
		config: &config.Store{Path: filepath.Join(dir, "config.yaml")},
		creds:  &cred.Store{Path: filepath.Join(dir, "credentials.json")},
		rt:     config.Runtime{ContextName: "dev", BaseURL: srv.URL, Timeout: 5 * time.Second},
	}
	if err := f.config.Save(&config.File{Contexts: []config.Context{{Name: "dev", BaseURL: srv.URL}}}); err != nil {
		t.Fatal(err)
	}
	if err := f.creds.Save("dev", cred.Entry{Type: cred.TypeAPIKey, APIKey: orgTestKey}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *orgFixture) run(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := New(func() (*cred.Store, error) { return f.creds, nil },
		func() (*config.Store, error) { return f.config, nil },
		func(k string) string {
			if k == cred.EnvAPIKey {
				return f.envKey
			}
			return ""
		})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	if err := cmd.ExecuteContext(clictx.WithRuntime(context.Background(), &f.rt)); err != nil {
		t.Fatalf("auth %v: %v", args, err)
	}
	return out.String()
}

func (f *orgFixture) savedContext(t *testing.T, name string) *config.Context {
	t.Helper()
	file, err := f.config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return file.Find(name)
}

func (f *orgFixture) saved(t *testing.T) string {
	t.Helper()
	return f.savedContext(t, "dev").Organization
}

func organizationsJSON(names ...string) string {
	items := make([]string, len(names))
	for i, n := range names {
		items[i] = `{"id":"7c0a1f0e-52f3-4c39-9a5e-6f2b1f5a1c11","name":"` + n + `","slug":"s","role":"member","permissions":[]}`
	}
	return "[" + strings.Join(items, ",") + "]"
}

// A context from an older CLI has no organization: status fills it in without a
// new login and without touching the credential.
func TestOrganizationFollowsTheCredential(t *testing.T) {
	f := newOrgFixture(t, organizationsJSON("Acme"))

	if out := f.run(t, "", "status"); !strings.Contains(out, "Organization: Acme") {
		t.Errorf("status = %q", out)
	}
	if c := f.savedContext(t, "dev"); c.Organization != "Acme" || c.OrganizationID != "7c0a1f0e-52f3-4c39-9a5e-6f2b1f5a1c11" {
		t.Errorf("after status: %+v", c)
	}
	if e, _ := f.creds.Get("dev"); e == nil || e.APIKey != orgTestKey {
		t.Errorf("status changed the credential: %+v", e)
	}

	f.run(t, "", "logout")
	if c := f.savedContext(t, "dev"); c.Organization != "" || c.OrganizationID != "" {
		t.Errorf("after logout: %+v", c)
	}

	if out := f.run(t, orgTestKey+"\n", "login", "--with-api-key"); !strings.Contains(out, "Organization: Acme") {
		t.Errorf("login = %q", out)
	}
	if c := f.savedContext(t, "dev"); c.Organization != "Acme" || c.OrganizationID != "7c0a1f0e-52f3-4c39-9a5e-6f2b1f5a1c11" {
		t.Errorf("after login: %+v", c)
	}
}

// Logging in to a second organization on the same server creates a second
// context (preserving the first organization's credentials and setting the new
// context's default team from organizations[].default_team_id) and switches
// current_context to it. Re-logging into an organization that already has a
// context reuses and switches to that context.
func TestLoginSecondOrganizationCreatesAndReusesContext(t *testing.T) {
	const (
		acmeID   = "11111111-1111-4111-8111-111111111111"
		betaID   = "22222222-2222-4222-8222-222222222222"
		betaTeam = "33333333-3333-4333-8333-333333333333"
		acmeKey  = "vxk_acme_key_123456"
		betaKey  = "vxk_beta_key_654321"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer "+betaKey {
			_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User","organizations":[{"id":"` + betaID + `","name":"Beta","slug":"beta","role":"member","permissions":[],"default_team_id":"` + betaTeam + `"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User","organizations":[{"id":"` + acmeID + `","name":"Acme","slug":"acme","role":"member","permissions":[]}]}`))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cfg := &config.Store{Path: filepath.Join(dir, "config.yaml")}
	creds := &cred.Store{Path: filepath.Join(dir, "credentials.json")}
	if err := cfg.Save(&config.File{
		CurrentContext: "dev",
		Contexts: []config.Context{{
			Name:           "dev",
			BaseURL:        srv.URL,
			Organization:   "Acme",
			OrganizationID: acmeID,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := creds.Save("dev", cred.Entry{Type: cred.TypeAPIKey, APIKey: acmeKey}); err != nil {
		t.Fatal(err)
	}

	runLogin := func(ctxName, key string, getenv config.Getenv) string {
		t.Helper()
		cmd := New(func() (*cred.Store, error) { return creds, nil },
			func() (*config.Store, error) { return cfg, nil }, getenv)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetIn(strings.NewReader(key + "\n"))
		cmd.SetArgs([]string{"login", "--with-api-key"})
		rt := config.Runtime{ContextName: ctxName, BaseURL: srv.URL, Timeout: 5 * time.Second}
		if err := cmd.ExecuteContext(clictx.WithRuntime(context.Background(), &rt)); err != nil {
			t.Fatalf("login: %v", err)
		}
		return out.String()
	}

	// 1. Logging into Beta from Acme's context creates dev-beta and switches to it.
	out := runLogin("dev", betaKey, func(string) string { return "" })
	if !strings.Contains(out, `Created and switched to context "dev-beta"`) {
		t.Errorf("output = %q", out)
	}
	file, err := cfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.CurrentContext != "dev-beta" {
		t.Errorf("CurrentContext = %q, want dev-beta", file.CurrentContext)
	}
	betaCtx := file.Find("dev-beta")
	if betaCtx == nil || betaCtx.Organization != "Beta" || betaCtx.OrganizationID != betaID || betaCtx.DefaultTeam != betaTeam {
		t.Errorf("dev-beta = %+v", betaCtx)
	}
	if e, _ := creds.Get("dev"); e == nil || e.APIKey != acmeKey {
		t.Errorf("dev credential was clobbered: %+v", e)
	}
	if e, _ := creds.Get("dev-beta"); e == nil || e.APIKey != betaKey {
		t.Errorf("dev-beta credential missing: %+v", e)
	}

	// 2. Logging back into Acme while active on dev-beta reuses dev instead of creating a third context.
	out = runLogin("dev-beta", acmeKey, func(string) string { return "" })
	if !strings.Contains(out, `Switched to context "dev"`) {
		t.Errorf("output = %q", out)
	}
	file, err = cfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.CurrentContext != "dev" || len(file.Contexts) != 2 {
		t.Errorf("expected reuse of dev (2 contexts), got current=%q len=%d", file.CurrentContext, len(file.Contexts))
	}

	// 3. When VIBEXP_CONTEXT pins the context, login stays on that context.
	out = runLogin("dev", betaKey, func(k string) string {
		if k == config.EnvContext {
			return "dev"
		}
		return ""
	})
	if strings.Contains(out, "Created") || strings.Contains(out, "Switched") {
		t.Errorf("pinned context should not switch: %q", out)
	}
	file, err = cfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := file.Find("dev").OrganizationID; got != betaID {
		t.Errorf("pinned dev OrganizationID = %q, want %q", got, betaID)
	}
}

func TestUniqueContextNameCollisionSuffix(t *testing.T) {
	file := &config.File{
		Contexts: []config.Context{
			{Name: "dev"},
			{Name: "dev-beta"},
		},
	}
	if got := uniqueContextName(file, "dev", organizationInfo{Slug: "beta", Name: "Beta"}); got != "dev-beta-2" {
		t.Errorf("uniqueContextName = %q, want dev-beta-2", got)
	}
}

func TestBoundOrganizationIgnoresNilUUIDs(t *testing.T) {
	user := &vibexp.CurrentUser{
		Organizations: []vibexp.CurrentUserOrganization{
			{Name: "Acme", Slug: "acme"},
		},
	}
	got := boundOrganization(user)
	if got.ID != "" || got.DefaultTeamID != "" || got.Name != "Acme" {
		t.Errorf("boundOrganization(nil UUIDs) = %+v, want empty IDs and Name=Acme", got)
	}
}

func TestLoginWithExplicitContextFlagOverwritesInPlace(t *testing.T) {
	const (
		acmeID = "11111111-1111-4111-8111-111111111111"
		betaID = "22222222-2222-4222-8222-222222222222"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User","organizations":[{"id":"` + betaID + `","name":"Beta","slug":"beta","role":"member","permissions":[]}]}`))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cfg := &config.Store{Path: filepath.Join(dir, "config.yaml")}
	creds := &cred.Store{Path: filepath.Join(dir, "credentials.json")}
	if err := cfg.Save(&config.File{
		CurrentContext: "dev",
		Contexts: []config.Context{{
			Name: "dev", BaseURL: srv.URL, Organization: "Acme", OrganizationID: acmeID,
		}},
	}); err != nil {
		t.Fatal(err)
	}

	root := &cobra.Command{Use: "vibexp"}
	root.PersistentFlags().String("context", "", "")
	root.AddCommand(New(func() (*cred.Store, error) { return creds, nil },
		func() (*config.Store, error) { return cfg, nil }, func(string) string { return "" }))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(orgTestKey + "\n"))
	root.SetArgs([]string{"--context", "dev", "auth", "login", "--with-api-key"})
	rt := config.Runtime{ContextName: "dev", BaseURL: srv.URL, Timeout: 5 * time.Second}
	if err := root.ExecuteContext(clictx.WithRuntime(context.Background(), &rt)); err != nil {
		t.Fatalf("login --context dev: %v", err)
	}
	file, err := cfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Contexts) != 1 || file.Find("dev").OrganizationID != betaID {
		t.Errorf("expected in-place update on dev, got %+v", file.Contexts)
	}
}

func TestSecondOrgLoginConfigSaveErrorPreservesFirstOrgCredential(t *testing.T) {
	const (
		acmeID  = "11111111-1111-4111-8111-111111111111"
		betaID  = "22222222-2222-4222-8222-222222222222"
		acmeKey = "vxk_acme_preserve_123456"
		betaKey = "vxk_beta_fail_654321"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User","organizations":[{"id":"` + betaID + `","name":"Beta","slug":"beta","role":"member","permissions":[]}]}`))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "ro")
	cfgPath := filepath.Join(cfgDir, "config.yaml")
	cfg := &config.Store{Path: cfgPath}
	creds := &cred.Store{Path: filepath.Join(dir, "credentials.json")}
	if err := cfg.Save(&config.File{
		CurrentContext: "dev",
		Contexts: []config.Context{{
			Name: "dev", BaseURL: srv.URL, Organization: "Acme", OrganizationID: acmeID,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := creds.Save("dev", cred.Entry{Type: cred.TypeAPIKey, APIKey: acmeKey}); err != nil {
		t.Fatal(err)
	}
	// Make config directory read-only so Save fails on temp-file creation.
	if err := os.Chmod(cfgDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfgDir, 0o700) })

	cmd := New(func() (*cred.Store, error) { return creds, nil },
		func() (*config.Store, error) { return cfg, nil }, func(string) string { return "" })
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(betaKey + "\n"))
	cmd.SetArgs([]string{"login", "--with-api-key"})
	rt := config.Runtime{ContextName: "dev", BaseURL: srv.URL, Timeout: 5 * time.Second}
	if err := cmd.ExecuteContext(clictx.WithRuntime(context.Background(), &rt)); err == nil {
		t.Fatal("expected error when saving second-org context fails")
	}
	if e, _ := creds.Get("dev"); e == nil || e.APIKey != acmeKey {
		t.Errorf("Org A credential was clobbered on config save error: %+v", e)
	}
}

func TestOrganizationLabelInStatus(t *testing.T) {
	for name, tt := range map[string]struct{ organizations, want string }{
		"several":            {organizationsJSON("Acme", "Beta"), "Acme, Beta"},
		"older platform":     {"null", ""},
		"control characters": {organizationsJSON(`A\u001b[31m\tB\nC`), "A [31m B C"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOrgFixture(t, tt.organizations)
			out := f.run(t, "", "status")
			if strings.Contains(out, "Organization:") != (tt.want != "") {
				t.Errorf("status = %q", out)
			}
			if got := f.saved(t); got != tt.want {
				t.Errorf("saved %q, want %q", got, tt.want)
			}
		})
	}
}

// A key or a server taken from the environment is not the context's own, so
// what it reports must not be recorded on the context.
func TestStatusOverrideLeavesTheContextAlone(t *testing.T) {
	t.Run("key", func(t *testing.T) {
		f := newOrgFixture(t, organizationsJSON("Acme"))
		f.envKey = orgTestKey
		f.run(t, "", "status")
		if got := f.saved(t); got != "" {
			t.Errorf("saved %q", got)
		}
	})
	t.Run("server", func(t *testing.T) {
		f := newOrgFixture(t, organizationsJSON("Acme"))
		if err := f.config.Save(&config.File{Contexts: []config.Context{{Name: "dev", BaseURL: "https://own.example.com"}}}); err != nil {
			t.Fatal(err)
		}
		f.run(t, "", "status")
		if got := f.saved(t); got != "" {
			t.Errorf("saved %q", got)
		}
	})
}

// The name is only for display, so a config that cannot be read or written
// must not turn a good login into a failure.
func TestLoginSurvivesAnUnusableConfig(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "config.yaml")
	for name, resolve := range map[string]ConfigResolver{
		"no store":   func() (*config.Store, error) { return nil, errors.New("no home directory") },
		"unreadable": func() (*config.Store, error) { return &config.Store{Path: filepath.Dir(broken)}, nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newOrgFixture(t, organizationsJSON("Acme"))
			cmd := New(func() (*cred.Store, error) { return f.creds, nil }, resolve, func(string) string { return "" })
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetIn(strings.NewReader(orgTestKey + "\n"))
			cmd.SetArgs([]string{"login", "--with-api-key"})
			if err := cmd.ExecuteContext(clictx.WithRuntime(context.Background(), &f.rt)); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "Warning: could not save the organization") || !strings.Contains(out.String(), "Logged in") {
				t.Errorf("output = %q", out.String())
			}
		})
	}
}
