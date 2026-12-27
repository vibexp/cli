package teamcmd

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/exitcode"
)

// The behaviour of the built commands is covered end to end in internal/cli;
// these tests live here because Go measures coverage per package, so a command
// exercised only from internal/cli reports zero for the package that owns it.

func sub(t *testing.T, cmd *cobra.Command, use string) *cobra.Command {
	t.Helper()
	for _, c := range cmd.Commands() {
		if c.Use == use {
			return c
		}
	}
	t.Fatalf("no %q subcommand; got %v", use, cmd.Commands())
	return nil
}

func TestNewExposesListAndAudit(t *testing.T) {
	cmd := New(nil, nil)
	if cmd.Use != "team" {
		t.Errorf("Use = %q, want team", cmd.Use)
	}
	for _, use := range []string{"list", "audit"} {
		c := sub(t, cmd, use)
		if c.Short == "" {
			t.Errorf("%q has no Short", use)
		}
		// Both are paginated list views.
		if c.Flags().Lookup("limit") == nil || c.Flags().Lookup("page") == nil {
			t.Errorf("%q does not bind the pagination flags", use)
		}
	}
	// listTeams takes no offset; the audit endpoint does.
	if sub(t, cmd, "list").Flags().Lookup("offset") != nil {
		t.Error("team list must not bind --offset")
	}
	if sub(t, cmd, "audit").Flags().Lookup("offset") == nil {
		t.Error("team audit must keep --offset")
	}
	// The audit trail needs platform v0.12.0+; the help must say so, since an
	// older deployment answers with a 404 that reads like a CLI bug.
	if short := sub(t, cmd, "audit").Short; !strings.Contains(short, "v0.12.0") {
		t.Errorf("audit Short should name the platform requirement: %q", short)
	}
}

func TestNewExposesCreateAndMemberAdd(t *testing.T) {
	cmd := New(nil, nil)
	create := sub(t, cmd, "create")
	add := sub(t, sub(t, cmd, "member"), "add <user-id>...")
	for name, c := range map[string]*cobra.Command{"create": create, "member add": add} {
		// Both need platform v0.22.0+; older deployments answer 403/404.
		if !strings.Contains(c.Short, "v0.22.0") {
			t.Errorf("%s Short should name the platform requirement: %q", name, c.Short)
		}
	}
	for _, f := range []string{"name", "description", "organization", "owner"} {
		if create.Flags().Lookup(f) == nil {
			t.Errorf("team create does not bind --%s", f)
		}
	}
	if add.Flags().Lookup("role") == nil {
		t.Error("team member add does not bind --role")
	}
}

func TestListShowsOrgColumnLast(t *testing.T) {
	var seen []request
	srv := fakeServer(t, http.StatusOK, `{"teams":[{"id":"`+teamID+`","organization_id":"`+orgID+`","slug":"platform",`+
		`"name":"Platform","member_count":3,"permissions":["member.add"]}],"page":1,"page_size":20,"total_count":1}`, &seen)
	out, code, err := runTeam(t, srv, config.Runtime{Format: "table"}, "list")
	if code != 0 {
		t.Fatalf("exit = %d, err = %v", code, err)
	}
	header := strings.Fields(strings.SplitN(out, "\n", 2)[0])
	if len(header) == 0 || header[len(header)-1] != "ORG" {
		t.Errorf("header = %v, want ORG as the last column", header)
	}
	if !strings.Contains(out, orgID) {
		t.Errorf("table output missing the organization id: %q", out)
	}
	if len(seen) != 1 || seen[0].query.Get("organization_id") != "" {
		t.Errorf("without context org, query = %v, want no organization_id", seen[0].query)
	}
}

func TestListScopesToContextOrganization(t *testing.T) {
	var seen []request
	srv := fakeServer(t, http.StatusOK, `{"teams":[{"id":"`+teamID+`","organization_id":"`+orgID+`","slug":"platform",`+
		`"name":"Platform","member_count":3,"permissions":["member.add"]}],"page":1,"page_size":20,"total_count":1}`, &seen)
	_, code, err := runTeam(t, srv, config.Runtime{Format: "json", OrganizationID: orgID}, "list", "--page", "2", "--limit", "10")
	if code != 0 {
		t.Fatalf("exit = %d, err = %v", code, err)
	}
	if len(seen) != 1 {
		t.Fatalf("requests = %d, want 1", len(seen))
	}
	if got := seen[0].query.Get("organization_id"); got != orgID {
		t.Errorf("organization_id = %q, want %q", got, orgID)
	}
	if got := seen[0].query.Get("page"); got != "2" {
		t.Errorf("page = %q, want 2", got)
	}
	if got := seen[0].query.Get("page_size"); got != "10" {
		t.Errorf("page_size = %q, want 10", got)
	}
}

func TestAuditPathIsTeamScoped(t *testing.T) {
	const team = "1b2c3d4e-5f6a-4b7c-8d9e-0f1a2b3c4d5e" // fabricated
	got, err := auditPath(&config.Runtime{Team: team})
	if err != nil {
		t.Fatalf("auditPath: %v", err)
	}
	if want := "/api/v1/" + team + "/settings/audit"; got != want {
		t.Errorf("auditPath = %q, want %q", got, want)
	}
}

func TestAuditPathWithoutTeamIsUsageError(t *testing.T) {
	_, err := auditPath(&config.Runtime{})
	if err == nil {
		t.Fatal("a missing team must be an error")
	}
	// Propagated unchanged from api.Team, which is what makes it exit 2.
	var coded *exitcode.CodedError
	if !errors.As(err, &coded) || coded.Code != exitcode.UsageErr {
		t.Fatalf("want a usage-coded error, got %#v", err)
	}
	for _, want := range []string{"--team", "VIBEXP_TEAM"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should name %q: %v", want, err)
		}
	}
}
