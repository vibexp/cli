package teamcmd

import (
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/vibexp/cli/internal/api"
	"github.com/vibexp/cli/internal/cli/resource"
	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/exitcode"
	"github.com/vibexp/cli/internal/output"
)

// maxMembersPerAdd is addTeamMembers' maxItems on user_ids.
const maxMembersPerAdd = 50

// memberSpec renders the members an add returned.
var memberSpec = output.TableSpec{
	Rows: resource.ListRows("members"),
	Columns: []output.Column{
		{Header: "USER_ID", Path: ".user_id"},
		{Header: "NAME", Path: ".name"},
		{Header: "EMAIL", Path: ".email"},
		{Header: "ROLE", Path: ".role"},
		{Header: "JOINED", Path: ".joined_at"},
	},
}

func newMember(resolve resource.CredResolver, getenv config.Getenv) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "member",
		Short: "Staff a team from your organization's members",
	}
	cmd.AddCommand(newMemberAdd(resolve, getenv))
	return cmd
}

func newMemberAdd(resolve resource.CredResolver, getenv config.Getenv) *cobra.Command {
	var role string
	cmd := &cobra.Command{
		Use:   "add <user-id>...",
		Short: "Add organization members to the resolved team (requires platform v0.22.0+)",
		Long: "Add existing members of the team's organization to the team resolved from\n" +
			"--team, VIBEXP_TEAM, or the active context, all with the same --role\n" +
			"(member or admin; ownership moves only by transfer). Takes 1-50 user\n" +
			"UUIDs. People outside the organization are invited to the organization in\n" +
			"the web UI first; team invitations are deprecated.",
		Example: "  vibexp team member add <user-uuid> --role member --team platform\n" +
			"  vibexp team member add <user-uuid> <user-uuid> --role admin",
		Args: userIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if role != "member" && role != "admin" {
				return exitcode.Usage("--role must be member or admin, got %q", role)
			}
			ctx, rt, client, err := resource.RuntimeAndClient(cmd, resolve, getenv)
			if err != nil {
				return err
			}
			team, err := api.Team(rt) // flag > env > context; slug → UUID
			if err != nil {
				return err
			}
			payload := map[string]any{"user_ids": args, "role": role}
			return resource.SendItem(ctx, cmd, rt, getenv, client, http.MethodPost, "/api/v1/teams/"+team+"/members", payload, &memberSpec)
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "team role for everyone added: member or admin (required)")
	return cmd
}

// userIDArgs requires 1-50 non-blank user ids, failing as a usage error
// (exit 2) — cobra's own arity errors exit 1.
func userIDArgs(_ *cobra.Command, args []string) error {
	if len(args) == 0 || len(args) > maxMembersPerAdd {
		return exitcode.Usage("expected 1-%d user ids: vibexp team member add <user-id>... --role member|admin", maxMembersPerAdd)
	}
	for _, a := range args {
		if strings.TrimSpace(a) == "" {
			return exitcode.Usage("user ids must not be blank")
		}
	}
	return nil
}
