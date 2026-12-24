package teamcmd

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/vibexp/cli/internal/api"
	"github.com/vibexp/cli/internal/cli/resource"
	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/exitcode"
	"github.com/vibexp/cli/internal/output"
)

// itemSpec renders a single team object — the create confirmation.
var itemSpec = output.TableSpec{
	Rows: ".",
	Columns: []output.Column{
		{Header: "SLUG", Path: ".slug"},
		{Header: "NAME", Path: ".name"},
		{Header: "ID", Path: ".id"},
		{Header: "ORG", Path: ".organization_id"},
		{Header: "PERMISSIONS", Path: ".permissions | join(\",\")"},
	},
}

// createForbidden is what a 403 from createTeam means since platform v0.22.0:
// team creation is an organization permission, not a team one.
const createForbidden = "only organization owners and admins can create teams (needs org.team.create)"

func newCreate(resolve resource.CredResolver, getenv config.Getenv) *cobra.Command {
	var name, description, organization, owner string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a team in your organization (requires platform v0.22.0+)",
		Long: "Create a team. Only organization owners and admins can create teams.\n" +
			"\n" +
			"--organization may be left out when you belong to exactly one organization;\n" +
			"otherwise the server rejects the request, and the organization id is shown\n" +
			"in the web UI. --owner makes another member of the organization the team's\n" +
			"owner (default: you). Unlike other commands, create never reads --team.",
		Example: "  vibexp team create --name \"Platform\" --description \"Core platform group\"\n" +
			"  vibexp team create --name Platform --organization <org-uuid> --jq .id",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return exitcode.Usage("team name is required: pass --name")
			}
			for _, f := range [...]struct{ flag, v string }{{"--organization", organization}, {"--owner", owner}} {
				if f.v != "" && !api.IsUUID(f.v) {
					return exitcode.Usage("%s must be a UUID, got %q", f.flag, f.v)
				}
			}
			ctx, rt, client, err := resource.RuntimeAndClient(cmd, resolve, getenv)
			if err != nil {
				return err
			}
			payload := map[string]any{"name": name}
			for key, v := range map[string]string{"description": description, "organization_id": organization, "owner_id": owner} {
				if v != "" {
					payload[key] = v
				}
			}
			return explainForbidden(resource.SendItem(ctx, cmd, rt, getenv, client, http.MethodPost, "/api/v1/teams", payload, &itemSpec))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "team name (required)")
	cmd.Flags().StringVar(&description, "description", "", "optional description")
	cmd.Flags().StringVar(&organization, "organization", "", "organization UUID (optional for a member of one organization)")
	cmd.Flags().StringVar(&owner, "owner", "", "user UUID of the organization member who will own the team (default: you)")
	return cmd
}

// explainForbidden prefixes a 403 with the organization-admin requirement,
// keeping the server's detail, its request_id and exit code 4.
func explainForbidden(err error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden {
		return exitcode.New(exitcode.AuthErr, fmt.Errorf("%s: %w", createForbidden, err))
	}
	return err
}

// noArgs rejects positional arguments as a usage error (exit 2) — cobra's own
// arity errors exit 1. The name is a flag, not an argument.
func noArgs(_ *cobra.Command, args []string) error {
	if len(args) != 0 {
		return exitcode.Usage("team create takes no arguments: vibexp team create --name <name>")
	}
	return nil
}
