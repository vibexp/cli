package authcmd

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	vibexp "github.com/vibexp/api-client-go"

	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/exitcode"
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
		Name: cleanOrgName(o.Name),
		Slug: strings.TrimSpace(o.Slug),
	}
	if o.Id != uuid.Nil {
		info.ID = o.Id.String()
	}
	if o.DefaultTeamId != nil && *o.DefaultTeamId != uuid.Nil {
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

// loginPlan holds the in-memory context decision made before credentials are
// written, so credentials are persisted before config.yaml is updated and a
// config-save failure never falls back to overwriting another organization's
// credential (#130).
type loginPlan struct {
	targetContext string
	switched      bool
	created       bool
	org           organizationInfo
	store         *config.Store
	file          *config.File
}

// planLoginContext chooses which context should receive the new login's
// credentials without writing config.yaml yet. When the active context already
// belongs to a different organization (and the caller did not pin it via
// --context or VIBEXP_CONTEXT), it prepares a second context (or reuses an
// existing context for that organization) in memory.
func planLoginContext(
	cmd *cobra.Command, resolve ConfigResolver, getenv config.Getenv, rt *config.Runtime, user *vibexp.CurrentUser,
) loginPlan {
	org := boundOrganization(user)
	plan := loginPlan{targetContext: rt.ContextName, org: org}
	if contextExplicitlySet(cmd, getenv) || (org.ID == "" && org.Name == "") {
		return plan
	}
	store, err := resolve()
	if err != nil {
		return plan
	}
	file, err := store.Load()
	if err != nil {
		return plan
	}
	active := file.Find(rt.ContextName)
	if active == nil || active.BaseURL != rt.BaseURL || !isDifferentOrganization(active, org) {
		return plan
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
			return loginPlan{
				targetContext: existing.Name,
				switched:      true,
				org:           org,
				store:         store,
				file:          file,
			}
		}
	}

	// Prepare a new context for the second organization and switch to it.
	newName := uniqueContextName(file, rt.ContextName, org)
	file.Upsert(config.Context{
		Name:           newName,
		BaseURL:        rt.BaseURL,
		DefaultTeam:    org.DefaultTeamID,
		Organization:   org.Name,
		OrganizationID: org.ID,
	})
	file.CurrentContext = newName
	return loginPlan{
		targetContext: newName,
		switched:      true,
		created:       true,
		org:           org,
		store:         store,
		file:          file,
	}
}

// commitAndReportLogin persists any planned context creation/switch (failing
// closed so a broken config never silently leaves an unreachable context) or
// records the organization on the existing context, then confirms on stderr.
func commitAndReportLogin(
	cmd *cobra.Command, resolve ConfigResolver, rt *config.Runtime,
	plan loginPlan, user *vibexp.CurrentUser, method string,
) error {
	if plan.switched || plan.created {
		if err := plan.store.Save(plan.file); err != nil {
			return exitcode.New(exitcode.RuntimeErr, fmt.Errorf("saving context %q: %w", plan.targetContext, err))
		}
	} else {
		rememberOrganization(cmd, resolve, plan.targetContext, rt.BaseURL, plan.org)
	}
	switch {
	case plan.created:
		cmd.PrintErrf("Created and switched to context %q for organization %q.\n", plan.targetContext, plan.org.Name)
	case plan.switched:
		cmd.PrintErrf("Switched to context %q for organization %q.\n", plan.targetContext, plan.org.Name)
	}
	cmd.PrintErrf("Logged in to context %q as %s <%s>%s.\n", plan.targetContext, user.Name, string(user.Email), method)
	if plan.org.Name != "" {
		cmd.PrintErrf("Organization: %s\n", plan.org.Name)
	}
	return nil
}
