package authcmd

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	vibexp "github.com/vibexp/api-client-go"

	"github.com/vibexp/cli/internal/config"
)

// ConfigResolver returns the effective config store.
type ConfigResolver func() (*config.Store, error)

// organizationInfo holds the organization identity returned by /api/v1/auth/me
// for a bound credential (#129, #130).
type organizationInfo struct {
	ID            string
	Name          string
	Slug          string
	DefaultTeamID string
}

// cleanOrgName collapses control characters so the name stays on one line in
// tab-separated output.
func cleanOrgName(name string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name))
}

// organizationLabel names the organization the credential is bound to. The
// server lists only that one for a bound credential; an external sign-in token
// that is not bound can list several, and a platform before organizations
// (v0.21.0) lists none.
func organizationLabel(user *vibexp.CurrentUser) string {
	names := make([]string, 0, len(user.Organizations))
	for _, o := range user.Organizations {
		names = append(names, cleanOrgName(o.Name))
	}
	return strings.Join(names, ", ")
}

// boundOrganization extracts the single organization a credential belongs to,
// including its per-organization default_team_id (#130, replacing the
// deprecated users.default_team_id). For unbound multi-org tokens only Name is
// populated; for platforms before organizations the zero value is returned.
func boundOrganization(user *vibexp.CurrentUser) organizationInfo {
	if user == nil || len(user.Organizations) == 0 {
		return organizationInfo{}
	}
	if len(user.Organizations) > 1 {
		return organizationInfo{Name: organizationLabel(user)}
	}
	o := user.Organizations[0]
	info := organizationInfo{
		ID:   o.Id.String(),
		Name: cleanOrgName(o.Name),
		Slug: strings.TrimSpace(o.Slug),
	}
	if o.DefaultTeamId != nil {
		info.DefaultTeamID = o.DefaultTeamId.String()
	}
	return info
}

// rememberOrganization records org's display name and ID on the context for
// `vibexp config get-contexts` and org-scoped team listings. A context that is
// not in the config file is left alone, and so is one whose own base URL is not
// the given baseURL; logout, which asked no server, passes none.
func rememberOrganization(cmd *cobra.Command, resolve ConfigResolver, contextName, baseURL string, org organizationInfo) {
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
		if c == nil || (baseURL != "" && c.BaseURL != baseURL) {
			return nil
		}
		if c.Organization == org.Name && c.OrganizationID == org.ID {
			return nil
		}
		c.Organization = org.Name
		c.OrganizationID = org.ID
		return store.Save(file)
	}()
	if err != nil {
		cmd.PrintErrf("Warning: could not save the organization on context %q: %v\n", contextName, err)
	}
}

// contextExplicitlySet reports whether the caller pinned the target context
// via --context or VIBEXP_CONTEXT.
func contextExplicitlySet(cmd *cobra.Command, getenv config.Getenv) bool {
	if getenv != nil && getenv(config.EnvContext) != "" {
		return true
	}
	if f := cmd.Flag("context"); f != nil && f.Changed {
		return true
	}
	if root := cmd.Root(); root != nil {
		if f := root.PersistentFlags().Lookup("context"); f != nil && f.Changed {
			return true
		}
	}
	return false
}

// isDifferentOrganization reports whether c already records an organization
// that differs from org.
func isDifferentOrganization(c *config.Context, org organizationInfo) bool {
	if org.ID != "" && c.OrganizationID != "" {
		return c.OrganizationID != org.ID
	}
	if org.Name != "" && c.Organization != "" {
		return c.Organization != org.Name
	}
	return false
}

// sameOrganization reports whether c belongs to the same server and
// organization as (baseURL, org).
func sameOrganization(c config.Context, baseURL string, org organizationInfo) bool {
	if c.BaseURL != baseURL {
		return false
	}
	if org.ID != "" && c.OrganizationID != "" {
		return c.OrganizationID == org.ID
	}
	return org.Name != "" && c.Organization == org.Name
}

// uniqueContextName picks a context name for a newly discovered organization,
// preferring `<base>-<slug>` and appending `-2`, `-3`, … on collision.
func uniqueContextName(file *config.File, baseName string, org organizationInfo) string {
	suffix := sanitizeContextPart(org.Slug)
	if suffix == "" {
		suffix = sanitizeContextPart(org.Name)
	}
	if suffix == "" {
		suffix = "org"
	}
	candidate := baseName + "-" + suffix
	if file.Find(candidate) == nil {
		return candidate
	}
	for i := 2; ; i++ {
		next := fmt.Sprintf("%s-%d", candidate, i)
		if file.Find(next) == nil {
			return next
		}
	}
}

func sanitizeContextPart(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// resolveLoginContext chooses which context should receive the new login's
// credentials (#130). When the active context already belongs to a different
// organization (and the caller did not explicitly target it with --context),
// login creates a second context (or reuses an existing context for that
// organization) and switches current_context to it so the first organization's
// credentials stay intact.
func resolveLoginContext(
	cmd *cobra.Command, resolve ConfigResolver, getenv config.Getenv, rt *config.Runtime, user *vibexp.CurrentUser,
) (targetContext string, switched, created bool) {
	org := boundOrganization(user)
	if contextExplicitlySet(cmd, getenv) || (org.ID == "" && org.Name == "") {
		return rt.ContextName, false, false
	}
	store, err := resolve()
	if err != nil {
		return rt.ContextName, false, false
	}
	file, err := store.Load()
	if err != nil {
		return rt.ContextName, false, false
	}
	active := file.Find(rt.ContextName)
	if active == nil || active.BaseURL != rt.BaseURL || !isDifferentOrganization(active, org) {
		return rt.ContextName, false, false
	}

	// Reuse an existing context for the same server and organization if one exists.
	for i := range file.Contexts {
		if sameOrganization(file.Contexts[i], rt.BaseURL, org) {
			existing := &file.Contexts[i]
			existing.Organization = org.Name
			if org.ID != "" {
				existing.OrganizationID = org.ID
			}
			if existing.DefaultTeam == "" && org.DefaultTeamID != "" {
				existing.DefaultTeam = org.DefaultTeamID
			}
			file.CurrentContext = existing.Name
			if err := store.Save(file); err != nil {
				cmd.PrintErrf("Warning: could not switch to context %q: %v\n", existing.Name, err)
				return rt.ContextName, false, false
			}
			return existing.Name, true, false
		}
	}

	// Create a new context for the second organization and switch to it.
	newName := uniqueContextName(file, rt.ContextName, org)
	file.Upsert(config.Context{
		Name:           newName,
		BaseURL:        rt.BaseURL,
		DefaultTeam:    org.DefaultTeamID,
		Organization:   org.Name,
		OrganizationID: org.ID,
	})
	file.CurrentContext = newName
	if err := store.Save(file); err != nil {
		cmd.PrintErrf("Warning: could not create context %q: %v\n", newName, err)
		return rt.ContextName, false, false
	}
	return newName, true, true
}

// reportLogin records the credential's organization on the target context and
// confirms the login on stderr.
func reportLogin(
	cmd *cobra.Command, resolve ConfigResolver, rt *config.Runtime,
	targetContext string, switched, created bool, user *vibexp.CurrentUser, method string,
) {
	org := boundOrganization(user)
	rememberOrganization(cmd, resolve, targetContext, rt.BaseURL, org)
	switch {
	case created:
		cmd.PrintErrf("Created and switched to context %q for organization %q.\n", targetContext, org.Name)
	case switched:
		cmd.PrintErrf("Switched to context %q for organization %q.\n", targetContext, org.Name)
	}
	cmd.PrintErrf("Logged in to context %q as %s <%s>%s.\n", targetContext, user.Name, string(user.Email), method)
	if org.Name != "" {
		cmd.PrintErrf("Organization: %s\n", org.Name)
	}
}
