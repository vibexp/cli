package authcmd

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func (f *orgFixture) saved(t *testing.T) string {
	t.Helper()
	file, err := f.config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return file.Find("dev").Organization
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
	if got := f.saved(t); got != "Acme" {
		t.Errorf("after status: %q", got)
	}
	if e, _ := f.creds.Get("dev"); e == nil || e.APIKey != orgTestKey {
		t.Errorf("status changed the credential: %+v", e)
	}

	f.run(t, "", "logout")
	if got := f.saved(t); got != "" {
		t.Errorf("after logout: %q", got)
	}

	if out := f.run(t, orgTestKey+"\n", "login", "--with-api-key"); !strings.Contains(out, "Organization: Acme") {
		t.Errorf("login = %q", out)
	}
	if got := f.saved(t); got != "Acme" {
		t.Errorf("after login: %q", got)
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
