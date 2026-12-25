package authcmd

import (
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	vibexp "github.com/vibexp/api-client-go"

	"github.com/vibexp/cli/internal/config"
)

// ConfigResolver returns the effective config store.
type ConfigResolver func() (*config.Store, error)

// organizationLabel names the organization the credential is bound to. The
// server lists only that one for a bound credential; an external sign-in token
// that is not bound can list several, and a platform before organizations
// (v0.21.0) lists none.
func organizationLabel(user *vibexp.CurrentUser) string {
	names := make([]string, 0, len(user.Organizations))
	for _, o := range user.Organizations {
		// The name ends up in tab-separated output, so keep it on one line.
		name := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, o.Name)
		names = append(names, strings.TrimSpace(name))
	}
	return strings.Join(names, ", ")
}

// rememberOrganization records label on the context for
// `vibexp config get-contexts`, which makes no requests. A context that is not
// in the config file is left alone, and so is one whose own base URL is not the
// given baseURL; logout, which asked no server, passes none. The label is only for display, so failing to save it is reported and
// does not fail the command.
func rememberOrganization(cmd *cobra.Command, resolve ConfigResolver, contextName, baseURL, label string) {
	err := func() error {
		store, err := resolve()
		if err != nil {
			return err
		}
		file, err := store.Load()
		if err != nil {
			return err
		}
		c := file.Find(contextName)
		if c == nil || c.Organization == label || (baseURL != "" && c.BaseURL != baseURL) {
			return nil
		}
		c.Organization = label
		return store.Save(file)
	}()
	if err != nil {
		cmd.PrintErrf("Warning: could not save the organization on context %q: %v\n", contextName, err)
	}
}

// reportLogin records the credential's organization on the context and confirms
// the login on stderr.
func reportLogin(cmd *cobra.Command, resolve ConfigResolver, rt *config.Runtime, user *vibexp.CurrentUser, method string) {
	label := organizationLabel(user)
	rememberOrganization(cmd, resolve, rt.ContextName, rt.BaseURL, label)
	cmd.PrintErrf("Logged in to context %q as %s <%s>%s.\n", rt.ContextName, user.Name, string(user.Email), method)
	if label != "" {
		cmd.PrintErrf("Organization: %s\n", label)
	}
}
