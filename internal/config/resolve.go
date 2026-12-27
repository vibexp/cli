package config

import (
	"time"

	"github.com/vibexp/cli/internal/cred"
)

// Environment variable names honored during resolution.
const (
	EnvContext = "VIBEXP_CONTEXT"
	EnvBaseURL = "VIBEXP_BASE_URL"
	EnvTeam    = "VIBEXP_TEAM"
	EnvProject = "VIBEXP_PROJECT"
	EnvFormat  = "VIBEXP_FORMAT"
)

// Overrides carries values sourced from command-line flags. Empty strings mean
// "not set" and fall through to the next precedence level.
type Overrides struct {
	Context string
	BaseURL string
	Team    string
	Project string
	Format  string
	Timeout time.Duration
}

// Runtime is the fully-resolved effective configuration handed to commands.
type Runtime struct {
	// ContextName is the name of the active context (may be empty if none).
	ContextName    string
	BaseURL        string
	OrganizationID string
	Team           string
	Project        string
	Timeout        time.Duration
	// Format is the resolved output format (flag > env; empty = auto). JQ and
	// IsTTY are populated by the CLI layer (flag-only / terminal detection).
	Format string
	JQ     string
	IsTTY  bool
	// Slugs looks up the UUID behind a team or project slug, which REST paths
	// require. The root installs it (api.NewSlugResolver) when it builds the
	// runtime, so api.Team/api.Project resolve lazily whatever order a command
	// builds its client and path in: only a command that is team- or
	// project-scoped pays for the lookup. When nil, a UUID still passes through
	// but a slug fails closed (exit 1).
	Slugs SlugResolver
}

// SlugResolver maps a team or project slug to its UUID.
type SlugResolver interface {
	TeamID(slug string) (string, error)
	ProjectID(teamID, slug string) (string, error)
}

// Getenv is the signature of an environment lookup (os.Getenv), injectable for
// tests.
type Getenv func(string) string

// firstNonEmpty returns the first non-empty argument.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// Resolve computes the effective Runtime using precedence flag > env > active
// context, per field. The active context is chosen by the same precedence
// (flag --context > VIBEXP_CONTEXT > CurrentContext).
func (f *File) Resolve(o Overrides, env Getenv) Runtime {
	if env == nil {
		env = func(string) string { return "" }
	}

	ctxName := firstNonEmpty(o.Context, env(EnvContext), f.CurrentContext)

	var active Context
	if c := f.Find(ctxName); c != nil {
		active = *c
	}

	baseURL := firstNonEmpty(o.BaseURL, env(EnvBaseURL), active.BaseURL)
	orgID := ""
	if baseURL == active.BaseURL && env(cred.EnvAPIKey) == "" {
		orgID = active.OrganizationID
	}

	return Runtime{
		ContextName:    ctxName,
		BaseURL:        baseURL,
		OrganizationID: orgID,
		Team:           firstNonEmpty(o.Team, env(EnvTeam), active.DefaultTeam),
		Project:        firstNonEmpty(o.Project, env(EnvProject), active.DefaultProject),
		Format:         firstNonEmpty(o.Format, env(EnvFormat)),
		Timeout:        o.Timeout,
	}
}
