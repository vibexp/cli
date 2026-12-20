//go:build e2e

package e2e

import "testing"

// TestProjectCreate creates a uniquely-slugged project, finds it in
// `project list`, and deletes it afterwards (projects have no CLI delete verb,
// so cleanup goes through the raw passthrough).
func TestProjectCreate(t *testing.T) {
	t.Parallel()

	slug := ns() + "-project"
	t.Cleanup(func() {
		_, _, _, _ = execBinary(authEnv(), "", "api", "DELETE", "/api/v1/"+teamID+"/projects/"+slug)
	})

	args := []string{"project", "create", slug, "--team", teamID, "--name", ns() + " project",
		"--description", "created by the cli e2e suite", "--format", "json"}
	stdout, stderr, code := run(t, authEnv(), args...)
	requireCode(t, 0, code, stdout, stderr, args...)
	var created struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
	}
	parseJSON(t, stdout, &created)
	if created.ID == "" || created.Slug != slug {
		t.Fatalf("project create returned id=%q slug=%q, want an id and slug %q", created.ID, created.Slug, slug)
	}

	args = []string{"project", "list", "--all", "--limit", "100", "--team", teamID, "--format", "json"}
	stdout, stderr, code = run(t, authEnv(), args...)
	requireCode(t, 0, code, stdout, stderr, args...)
	var listed []map[string]any
	parseJSON(t, stdout, &listed)
	found := false
	for _, p := range listed {
		if id, _ := p["id"].(string); id == created.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("project list does not contain the new project %s", created.ID)
	}

	// The same slug again is a conflict: exit 1.
	args = []string{"project", "create", slug, "--team", teamID, "--name", ns() + " project"}
	stdout, stderr, code = run(t, authEnv(), args...)
	requireCode(t, 1, code, stdout, stderr, args...)
}
