// Package projectcmd implements `vibexp project` (`project list` and
// `project create`). Projects are team-scoped: every verb resolves a team
// (flag > env > context; missing → exit 2) and none of them reads a project.
package projectcmd

import (
	"github.com/spf13/cobra"

	"github.com/vibexp/cli/internal/api"
	"github.com/vibexp/cli/internal/cli/resource"
	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/output"
)

// itemSpec renders a single project object — the create confirmation.
var itemSpec = output.TableSpec{
	Rows: ".",
	Columns: []output.Column{
		{Header: "SLUG", Path: ".slug"},
		{Header: "NAME", Path: ".name"},
		{Header: "ID", Path: ".id"},
		{Header: "DESCRIPTION", Path: ".description"},
		{Header: "GIT_URL", Path: ".git_url"},
		{Header: "HOMEPAGE", Path: ".homepage"},
		{Header: "UPDATED", Path: ".updated_at"},
	},
}

// New builds the `project` command group.
func New(resolve resource.CredResolver, getenv config.Getenv) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "List and create projects in a team",
	}
	cmd.AddCommand(
		resource.NewListCommand(resolve, getenv, "List projects in the resolved team", resource.ListConfig{
			PathFor: collectionPath,
			Spec: output.TableSpec{
				Rows: resource.ListRows("projects"),
				Columns: []output.Column{
					{Header: "SLUG", Path: ".slug"},
					{Header: "NAME", Path: ".name"},
					{Header: "DESCRIPTION", Path: ".description"},
					{Header: "UPDATED", Path: ".updated_at"},
				},
			},
		}),
		newCreate(resolve, getenv),
	)
	return cmd
}

// collectionPath is /api/v1/{team}/projects for the resolved team.
func collectionPath(rt *config.Runtime) (string, error) {
	team, err := api.Team(rt) // flag > env > context; missing → exit 2
	if err != nil {
		return "", err
	}
	return "/api/v1/" + team + "/projects", nil
}
