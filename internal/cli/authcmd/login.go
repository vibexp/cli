package authcmd

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/vibexp/cli/internal/config"
	"github.com/vibexp/cli/internal/cred"
	"github.com/vibexp/cli/internal/exitcode"
	"github.com/vibexp/cli/internal/logging"
)

func newLogin(resolve StoreResolver, resolveConfig ConfigResolver, getenv config.Getenv) *cobra.Command {
	var withAPIKey bool
	var scopes []string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate a context (browser or API key)",
		Long: "Authenticate the active context.\n\n" +
			"By default this opens a browser for interactive OAuth 2.1 login and\n" +
			"stores rotating tokens. With --with-api-key the key is read from a\n" +
			"hidden prompt (TTY) or stdin — never a command-line argument, which\n" +
			"would leak into shell history. Credentials are stored per context in\n" +
			"~/.vibexp/credentials.json (0600).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if withAPIKey {
				return runAPIKeyLogin(cmd, resolve, resolveConfig, getenv)
			}
			return runBrowserLogin(cmd, resolve, resolveConfig, getenv, scopes)
		},
	}
	cmd.Flags().BoolVar(&withAPIKey, "with-api-key", false, "authenticate with an API key (read from prompt or stdin) instead of the browser")
	cmd.Flags().StringArrayVar(&scopes, "scope", nil, "OAuth scope to request (repeatable); overrides scope negotiation. Also VIBEXP_OAUTH_SCOPE")
	return cmd
}

// runAPIKeyLogin implements `auth login --with-api-key`.
func runAPIKeyLogin(cmd *cobra.Command, resolve StoreResolver, resolveConfig ConfigResolver, getenv config.Getenv) error {
	ctx := cmd.Context()
	rt, err := requireRuntime(ctx)
	if err != nil {
		return err
	}
	if _, err := requireContextName(rt); err != nil {
		return err
	}
	baseURL, err := requireBaseURL(rt)
	if err != nil {
		return err
	}

	key, err := readAPIKey(cmd)
	if err != nil {
		return exitcode.New(exitcode.RuntimeErr, err)
	}
	if key == "" {
		return exitcode.Usage("no API key provided")
	}
	logging.RegisterSecret(key)

	user, err := fetchIdentity(ctx, baseURL, key, rt.Timeout)
	if err != nil {
		return err
	}

	targetContext, switched, created := resolveLoginContext(cmd, resolveConfig, getenv, rt, user)

	store, err := resolve()
	if err != nil {
		return exitcode.New(exitcode.RuntimeErr, err)
	}
	if err := store.Save(targetContext, cred.Entry{Type: cred.TypeAPIKey, APIKey: key}); err != nil {
		return exitcode.New(exitcode.RuntimeErr, err)
	}

	reportLogin(cmd, resolveConfig, rt, targetContext, switched, created, user, "")
	return nil
}

// readAPIKey reads the key from a hidden TTY prompt or, when stdin is piped,
// from a single line of stdin.
func readAPIKey(cmd *cobra.Command) (string, error) {
	in := cmd.InOrStdin()
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		cmd.PrintErr("API key: ")
		b, err := term.ReadPassword(int(f.Fd()))
		cmd.PrintErrln()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
