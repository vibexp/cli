package projectcmd

import (
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/vibexp/cli/internal/cli/resource"
	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/exitcode"
)

func newCreate(resolve resource.CredResolver, getenv config.Getenv) *cobra.Command {
	var name, description, gitURL, homepage string
	cmd := &cobra.Command{
		Use:   "create <slug>",
		Short: "Create a project in the resolved team",
		Long: "Create a project with the given slug in the team resolved from --team,\n" +
			"VIBEXP_TEAM, or the active context; a project on the context is ignored.\n" +
			"The slug is lowercase letters and digits in hyphen-separated groups\n" +
			"(e.g. my-app) and must be unique in the team. --name is required.\n" +
			"\n" +
			"Only team owners and admins can create projects. Give --git-url as\n" +
			"https://host/owner/repo without a trailing .git: git URLs are compared as\n" +
			"exact strings, so another form of the same URL creates a second project\n" +
			"for the same repository.",
		Example: "  vibexp project create my-app --team acme --name \"My App\" \\\n" +
			"    --git-url https://github.com/acme/my-app\n" +
			"  vibexp project create my-app --name \"My App\" --jq .id",
		Args: slugArg,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, rt, client, err := resource.RuntimeAndClient(cmd, resolve, getenv)
			if err != nil {
				return err
			}
			if strings.TrimSpace(name) == "" {
				return exitcode.Usage("project name is required: pass --name")
			}
			path, err := collectionPath(rt)
			if err != nil {
				return err
			}
			payload := map[string]any{"slug": args[0], "name": name}
			for key, v := range map[string]string{"description": description, "git_url": gitURL, "homepage": homepage} {
				if v != "" {
					payload[key] = v
				}
			}
			return resource.SendItem(ctx, cmd, rt, getenv, client, http.MethodPost, path, payload, &itemSpec)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "human-readable name (required)")
	cmd.Flags().StringVar(&description, "description", "", "optional description")
	cmd.Flags().StringVar(&gitURL, "git-url", "", "repository URL, as https://host/owner/repo (no .git)")
	cmd.Flags().StringVar(&homepage, "homepage", "", "homepage URL")
	return cmd
}

// slugArg requires exactly one non-blank slug, failing as a usage error
// (exit 2) — cobra's own arity errors exit 1.
func slugArg(_ *cobra.Command, args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return exitcode.Usage("expected one project slug: vibexp project create <slug> --name <name>")
	}
	return nil
}
