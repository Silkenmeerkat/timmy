package slack

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/slack-go/slack/socketmode"
	"github.com/spf13/cobra"

	slackapi "github.com/slack-go/slack"

	"github.com/Silkenmeerkat/timmy/internal/cli"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/internal/killswitch"
	"github.com/Silkenmeerkat/timmy/internal/memory"
)

// Environment variables. Tokens are read from the environment only, never
// from timmy.yaml, and never printed.
const (
	EnvBotToken      = "SLACK_BOT_TOKEN"      //nolint:gosec // an environment variable name, not a credential
	EnvSigningSecret = "SLACK_SIGNING_SECRET" //nolint:gosec // an environment variable name, not a credential
	EnvAppToken      = "SLACK_APP_TOKEN"      //nolint:gosec // an environment variable name, not a credential
	// EnvAPIURL points Timmy at a fake Slack API. It exists for tests; leave it unset.
	EnvAPIURL = "TIMMY_SLACK_API_URL"

	defaultStorageURL = "sqlite://.timmy/timmy.db"
	defaultStateDir   = ".timmy"
	defaultListen     = "127.0.0.1:3000"
)

// Env holds what the Slack commands read from the outside world.
type Env struct {
	// Getenv reads environment variables.
	Getenv func(string) string
}

func init() {
	cli.Register("slack", func(d *cli.Deps) *cobra.Command { return Command(d, Env{Getenv: os.Getenv}) })
}

// Command is `timmy slack`, with the subcommands `post` and `serve`.
func Command(d *cli.Deps, env Env) *cobra.Command {
	root := &cobra.Command{Use: "slack", Short: "Post scans to Slack and answer /timmy in Slack"}
	root.AddCommand(postCommand(d, env), serveCommand(d, env))
	return root
}

// storageURL is the memory database, as `timmy scan` resolves it: the default
// URL follows a non-default state directory.
func storageURL(cfg config.Config, stateDir string) string {
	if cfg.Storage.URL == defaultStorageURL && stateDir != defaultStateDir {
		return "sqlite://" + stateDir + "/timmy.db"
	}
	return cfg.Storage.URL
}

// handlerFor builds the Handler that serves d's project.
func handlerFor(d *cli.Deps, api API) Handler {
	return Handler{
		Open: func(ctx context.Context) (Store, error) {
			s, err := memory.Open(ctx, storageURL(d.Config, d.StateDir), d.Clock)
			if err != nil {
				return nil, err
			}
			return s, nil
		},
		API:    api,
		Switch: killswitch.Switch{Dir: d.StateDir},
		Clock:  d.Clock,
		Level:  d.Config.Level,
	}
}

// newClient checks that Slack is enabled and the bot token is set, and builds
// the Slack client. With wantApp it also requires the app-level token.
func newClient(d *cli.Deps, env Env, wantApp bool) (*slackapi.Client, error) {
	if !d.Config.Slack.Enabled {
		return nil, cli.UsageError(errors.New("slack is disabled: set slack.enabled: true in timmy.yaml"))
	}
	token := env.Getenv(EnvBotToken)
	if token == "" {
		return nil, cli.UsageError(fmt.Errorf("%s is not set: Slack tokens come from the environment", EnvBotToken))
	}
	opts := []slackapi.Option{}
	if app := env.Getenv(EnvAppToken); app != "" {
		opts = append(opts, slackapi.OptionAppLevelToken(app))
	} else if wantApp {
		return nil, cli.UsageError(fmt.Errorf("%s is not set: Socket Mode needs an app-level token", EnvAppToken))
	}
	if u := env.Getenv(EnvAPIURL); u != "" {
		opts = append(opts, slackapi.OptionAPIURL(strings.TrimRight(u, "/")+"/"))
	}
	return slackapi.New(token, opts...), nil
}

func postCommand(d *cli.Deps, env Env) *cobra.Command {
	return &cobra.Command{
		Use:   "post",
		Short: "Post the last scan's summary to the Slack channel, with the top stories in the thread",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := newClient(d, env, false)
			if err != nil {
				return err
			}
			channel := d.Config.Slack.Channel
			if channel == "" {
				return cli.UsageError(errors.New("slack.channel is not set in timmy.yaml"))
			}
			h := handlerFor(d, client)
			store, err := h.Open(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			summary, err := LoadSummary(cmd.Context(), store)
			if err != nil {
				return err
			}
			if _, err := Post(cmd.Context(), client, channel, summary); err != nil {
				return err
			}
			fmt.Fprintf(d.Stdout, "Posted scan %d to %s\n", summary.ScanID, channel)
			return nil
		},
	}
}

func serveCommand(d *cli.Deps, env Env) *cobra.Command {
	var listen string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Answer /timmy commands and approval buttons in Slack",
		Long: "Serve answers `/timmy status` and `/timmy grounded`, and records approval clicks in the audit log.\n" +
			"It executes nothing, and Timmy cannot be un-grounded from Slack.\n" +
			"With slack.socket_mode: true it connects out to Slack; otherwise it listens for signed HTTP requests\n" +
			"at /slack/commands and /slack/interactivity.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			socket := d.Config.Slack.SocketMode
			client, err := newClient(d, env, socket)
			if err != nil {
				return err
			}
			h := handlerFor(d, client)
			if socket {
				fmt.Fprintln(d.Stdout, "Timmy is listening in Slack Socket Mode")
				return RunSocket(cmd.Context(), socketmode.New(client), h, d.Stderr)
			}
			handler, err := NewHTTPHandler(h, env.Getenv(EnvSigningSecret))
			if err != nil {
				return cli.UsageError(err)
			}
			ln, err := net.Listen("tcp", listen)
			if err != nil {
				return fmt.Errorf("listening on %s: %w", listen, err)
			}
			fmt.Fprintf(d.Stdout, "Listening for Slack on http://%s\n", ln.Addr())
			return Serve(cmd.Context(), ln, handler)
		},
	}
	cmd.Flags().StringVar(&listen, "listen", defaultListen, "address for Slack's HTTP requests (ignored in Socket Mode)")
	return cmd
}
