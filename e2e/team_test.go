//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// TestTeamCreate exercises `team create` (platform v0.22.0+) as the key's
// user. Team creation is an organization permission, so the expected outcome
// depends on that user's organization role: an owner or admin creates a team
// and finds it in `team list` with its organization; a plain member (the
// bootstrap user of the local stack) gets the narrated 403 and exit 4.
func TestTeamCreate(t *testing.T) {
	t.Parallel()

	args := []string{"api", "GET", "/api/v1/organizations", "--jq", "[.organizations[].role] | join(\",\")"}
	stdout, stderr, code := run(t, authEnv(), args...)
	requireCode(t, 0, code, stdout, stderr, args...)
	roles := strings.Trim(strings.TrimSpace(stdout), `"`)

	if strings.Contains(roles, "owner") || strings.Contains(roles, "admin") {
		createTeamAsOrgAdmin(t)
		return
	}
	args = []string{"team", "create", "--name", ns() + " team"}
	stdout, stderr, code = run(t, authEnv(), args...)
	requireCode(t, 4, code, stdout, stderr, args...)
	if !strings.Contains(stderr, "only organization owners and admins can create teams") {
		t.Errorf("stderr = %q, want the organization-admin requirement named", stderr)
	}
}

// createTeamAsOrgAdmin creates a uniquely-named team, finds it in `team list`,
// and deletes it afterwards (teams have no CLI delete verb, so cleanup goes
// through the raw passthrough).
func createTeamAsOrgAdmin(t *testing.T) {
	t.Helper()
	args := []string{"team", "create", "--name", ns() + " team",
		"--description", "created by the cli e2e suite", "--format", "json"}
	stdout, stderr, code := run(t, authEnv(), args...)
	requireCode(t, 0, code, stdout, stderr, args...)
	var created struct {
		ID             string `json:"id"`
		Slug           string `json:"slug"`
		OrganizationID string `json:"organization_id"`
	}
	parseJSON(t, stdout, &created)
	if created.ID == "" || created.Slug == "" || created.OrganizationID == "" {
		t.Fatalf("team create returned id=%q slug=%q organization_id=%q, want all three", created.ID, created.Slug, created.OrganizationID)
	}
	t.Cleanup(func() {
		_, _, _, _ = execBinary(authEnv(), "", "api", "DELETE", "/api/v1/teams/"+created.ID)
	})

	args = []string{"team", "list", "--all", "--limit", "100", "--format", "json"}
	stdout, stderr, code = run(t, authEnv(), args...)
	requireCode(t, 0, code, stdout, stderr, args...)
	var listed []map[string]any
	parseJSON(t, stdout, &listed)
	org := ""
	for _, tm := range listed {
		if id, _ := tm["id"].(string); id == created.ID {
			org, _ = tm["organization_id"].(string)
		}
	}
	if org != created.OrganizationID {
		t.Errorf("team list organization_id for %s = %q, want %q", created.ID, org, created.OrganizationID)
	}
}

// TestTeamMemberAddRejectsOwnerRole: owner is not an addable role, a usage
// error before any request.
func TestTeamMemberAddRejectsOwnerRole(t *testing.T) {
	t.Parallel()
	args := []string{"team", "member", "add", "00000000-0000-4000-8000-000000000000", "--role", "owner", "--team", teamID}
	stdout, stderr, code := run(t, authEnv(), args...)
	requireCode(t, 2, code, stdout, stderr, args...)
}
