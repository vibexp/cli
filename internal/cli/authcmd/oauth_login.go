package authcmd

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/cred"
	"github.com/vibexp/cli/internal/exitcode"
	"github.com/vibexp/cli/internal/logging"
	"github.com/vibexp/cli/internal/oauth"
)

// preferredScopes are the scopes the CLI would like on the authorization
// request. `mcp` is what VibeXP's embedded authorization server issues, so it
// stays preferred and is still requested against that server. On any deployment
// whose advertised scopes_supported excludes `mcp`, negotiation drops it rather
// than requesting an unknown scope. See oauth.NegotiateScopes.
var preferredScopes = []string{"mcp"}

// runBrowserLogin implements the default `auth login` (interactive OAuth 2.1).
func runBrowserLogin(cmd *cobra.Command, resolve StoreResolver, resolveConfig ConfigResolver, getenv config.Getenv, scopeOverride []string) error {
	ctx := cmd.Context()
	rt, err := requireRuntime(ctx)
	if err != nil {
		return err
	}
	contextName, err := requireContextName(rt)
	if err != nil {
		return err
	}
	baseURL, err := requireBaseURL(rt)
	if err != nil {
		return err
	}

	// Fail fast where no browser can be opened (servers, SSH sessions).
	if oauth.Headless(getenv) {
		return exitcode.Auth("no browser available for interactive login. Use: vibexp auth login --with-api-key")
	}

	hc := &http.Client{Timeout: rt.Timeout}

	meta, resource, err := discoverAuthServer(ctx, hc, baseURL)
	if err != nil {
		return err
	}

	lis, redirectURI, err := oauth.Listen()
	if err != nil {
		return exitcode.New(exitcode.RuntimeErr, err)
	}

	store, err := resolve()
	if err != nil {
		return exitcode.New(exitcode.RuntimeErr, err)
	}

	// Negotiate the requested scopes against what the server advertises so we
	// never send an unadvertised scope (which some authorization servers reject
	// with invalid_scope). An explicit override (flag > env) short-circuits this.
	// This runs before registration so the scopes can be declared at DCR.
	scopes := oauth.NegotiateScopes(preferredScopes, meta.ScopesSupported, resolveScopeOverride(scopeOverride, getenv))

	clientID, err := resolveClientID(ctx, hc, store, contextName, meta, redirectURI, scopes)
	if err != nil {
		return err
	}

	flow := &oauth.Flow{
		HTTPClient:  hc,
		Meta:        meta,
		ClientID:    clientID,
		RedirectURI: redirectURI,
		Resource:    resource,
		Scopes:      scopes,
		Listener:    lis,
		OpenBrowser: browserOpener(cmd),
		// stdout is data-only, so the retry notice goes to stderr alongside the
		// "Opening your browser…" line below.
		Notify: func(msg string) { cmd.PrintErrln(msg) },
	}
	cmd.PrintErrln("Opening your browser to sign in… (waiting for authorization)")
	token, err := flow.Run(ctx)
	if err != nil {
		return exitcode.New(exitcode.RuntimeErr, err)
	}
	logging.RegisterSecret(token.AccessToken)
	logging.RegisterSecret(token.RefreshToken)

	// Verify the tokens are accepted by the REST API. As of platform v0.8.0,
	// deployments running the embedded Authorization Server auto-derive
	// api_oauth.issuer (and pin the audience to the MCP resource), so REST
	// accepts these browser-login JWTs by default. A 401 here (with a fresh,
	// valid AS token) therefore means a non-default setup — an external IdP whose
	// issuer/audience is not wired for REST, or api_oauth disabled — so guide to
	// API keys instead of surfacing a raw 401.
	user, err := fetchIdentity(ctx, baseURL, token.AccessToken, rt.Timeout)
	if err != nil {
		var coded *exitcode.CodedError
		if errors.As(err, &coded) && coded.Code == exitcode.AuthErr {
			return exitcode.Auth("signed in, but this deployment's REST API is not wired to accept browser-login tokens (external IdP, or the embedded auth server disabled). Use: vibexp auth login --with-api-key")
		}
		return err
	}

	targetContext, switched, created := resolveLoginContext(cmd, resolveConfig, getenv, rt, user)
	if err := persistToken(store, targetContext, clientID, token); err != nil {
		return err
	}

	reportLogin(cmd, resolveConfig, rt, targetContext, switched, created, user, " (browser)")
	return nil
}

// discoverAuthServer runs RFC 8414 discovery and resolves the RFC 8707
// resource indicator, mapping a deployment without an OAuth server to the
// API-key guidance.
func discoverAuthServer(ctx context.Context, hc *http.Client, baseURL string) (*oauth.Metadata, string, error) {
	meta, err := oauth.Discover(ctx, hc, baseURL)
	if errors.Is(err, oauth.ErrNoAuthServer) {
		return nil, "", exitcode.Auth("this deployment has no OAuth server. Use: vibexp auth login --with-api-key")
	}
	if err != nil {
		return nil, "", exitcode.New(exitcode.RuntimeErr, err)
	}
	return meta, oauth.DiscoverResource(ctx, hc, baseURL), nil
}

// resolveClientID returns the client_id to authorize with, registering a new
// public client via DCR when no stored one can be reused.
func resolveClientID(ctx context.Context, hc *http.Client, store *cred.Store, contextName string, meta *oauth.Metadata, redirectURI string, scopes []string) (string, error) {
	// Reuse a previously-registered client only when its declared scopes cover
	// what we will request. An authorization server that grants per-client
	// scopes from the registration bars the client from any scope it did not
	// declare at DCR, so a client registered without the needed scopes (e.g. by
	// an older CLI that declared none) must be re-registered rather than reused.
	if clientID := reusableClientID(store, contextName, scopes); clientID != "" {
		return clientID, nil
	}
	clientID, err := oauth.Register(ctx, hc, meta.RegistrationEndpoint, redirectURI, scopes)
	if err != nil {
		return "", exitcode.New(exitcode.RuntimeErr, err)
	}
	return clientID, nil
}

// persistToken writes the browser-login token set for contextName.
func persistToken(store *cred.Store, contextName, clientID string, token *oauth.Token) error {
	if err := store.Save(contextName, cred.Entry{
		Type:         cred.TypeOAuth,
		ClientID:     clientID,
		AccessToken:  token.AccessToken,
		RefreshToken: token.RefreshToken,
		ExpiresAt:    token.Expiry,
		// What the authorization server GRANTED, not what we asked for: a
		// server may narrow the grant, and after a no-scope retry the two
		// differ. reusableClientID must reason about what the server accepted.
		Scopes: token.Scopes,
	}); err != nil {
		return exitcode.New(exitcode.RuntimeErr, err)
	}
	return nil
}

// resolveScopeOverride returns an explicit scope override, or nil when none is
// set. Precedence: --scope flag > VIBEXP_OAUTH_SCOPE env > none. The env value
// is split on whitespace and commas so both "a b" and "a,b" work.
func resolveScopeOverride(flagScopes []string, getenv config.Getenv) []string {
	if len(flagScopes) > 0 {
		return flagScopes
	}
	if getenv == nil {
		return nil
	}
	env := getenv("VIBEXP_OAUTH_SCOPE")
	if strings.TrimSpace(env) == "" {
		return nil
	}
	return strings.FieldsFunc(env, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == ','
	})
}

// reusableClientID returns the stored OAuth client_id for a context, but only
// when it exists and its recorded scopes cover want; otherwise "" (register a
// fresh client). A stored client whose last authorization request did not carry
// what we need was either registered without those scopes or refused them by a
// scope-enforcing authorization server, so it must not be reused. A login that
// only got through on the no-scope retry therefore re-registers on the next
// login — deliberately, since replaying the refused request would just cost the
// user another rejected browser round trip.
func reusableClientID(store *cred.Store, contextName string, want []string) string {
	entry, err := store.Get(contextName)
	if err != nil || entry == nil || entry.ClientID == "" {
		return ""
	}
	if !scopesCovered(entry.Scopes, want) {
		return ""
	}
	return entry.ClientID
}

// scopesCovered reports whether every scope in want appears in have.
func scopesCovered(have, want []string) bool {
	if len(want) == 0 {
		return true
	}
	set := make(map[string]struct{}, len(have))
	for _, s := range have {
		set[s] = struct{}{}
	}
	for _, w := range want {
		if _, ok := set[w]; !ok {
			return false
		}
	}
	return true
}

// openBrowser is the real launcher, indirected through a package variable so
// the login flow can be driven end to end in tests without a display server.
// Never reassigned outside tests.
var openBrowser = oauth.OpenBrowser

// browserOpener opens the URL and, on failure, prints it for manual opening so
// the flow can still complete.
func browserOpener(cmd *cobra.Command) oauth.BrowserOpener {
	return func(rawURL string) error {
		if err := openBrowser(rawURL); err != nil {
			cmd.PrintErrln("Could not open a browser automatically. Open this URL to continue:")
			cmd.PrintErrln("  " + rawURL)
		}
		return nil
	}
}
