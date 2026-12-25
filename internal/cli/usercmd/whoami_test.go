package usercmd

import (
	"bytes"
	"context"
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

func TestWhoamiShowsOrganization(t *testing.T) {
	for name, tt := range map[string]struct{ organizations, want string }{
		"bound credential": {`,"organizations":[{"name":"Acme"}]`, "\tdev@example.com\tAcme\n"},
		"several":          {`,"organizations":[{"name":"Acme"},{"name":"Beta"}]`, "\tdev@example.com\tAcme, Beta\n"},
		"older platform":   {"", "\tdev@example.com\t\n"},
		"null":             {`,"organizations":null`, "\tdev@example.com\t\n"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@example.com","name":"Dev User"` + tt.organizations + `}`))
			}))
			defer srv.Close()
			creds := &cred.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
			if err := creds.Save("dev", cred.Entry{Type: cred.TypeAPIKey, APIKey: "vxk_whoami_test_key"}); err != nil {
				t.Fatal(err)
			}
			cmd := NewWhoami(func() (*cred.Store, error) { return creds, nil }, func(string) string { return "" })
			var out bytes.Buffer
			cmd.SetOut(&out)
			rt := &config.Runtime{ContextName: "dev", BaseURL: srv.URL, Timeout: 5 * time.Second}
			if err := cmd.ExecuteContext(clictx.WithRuntime(context.Background(), rt)); err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(out.String(), tt.want) {
				t.Errorf("out = %q, want suffix %q", out.String(), tt.want)
			}
		})
	}
}
