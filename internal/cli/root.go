// Package cli wires the commands: `ksuite <area> <command>`.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/bart1208/ksuite-cli/internal/api"
	"github.com/bart1208/ksuite-cli/internal/config"
)

const description = `Unofficial command-line client for Infomaniak kSuite: Mail, Calendar, kDrive and Contacts.

Safe by design for scripts and AI agents: mail is sent only from an existing draft,
nothing is deleted permanently (mail and files go to the trash), and there are no
public share links. Every command takes --json.

Configuration: KSUITE_TOKEN, or token_command in ~/.config/ksuite-cli/config.toml.
See https://github.com/bart1208/ksuite-cli`

// App carries what the commands share; tests build one with fakes.
type App struct {
	Out, Err io.Writer
	In       io.Reader
	IsTTY    func() bool
	Now      func() time.Time
	Settings *config.Settings
	// NewClient builds the API client from a token; tests point it at an httptest server.
	NewClient func(token string) *api.Client

	jsonOut bool
	mailbox string
	client  *api.Client
}

// NewApp returns an App wired to the real terminal and network.
func NewApp() *App {
	return &App{
		Out: os.Stdout, Err: os.Stderr, In: os.Stdin,
		// A real terminal, not just a character device: /dev/null is one too, and agents
		// run commands with stdin from /dev/null.
		IsTTY:     func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
		Now:       time.Now,
		NewClient: api.New,
	}
}

// Client loads settings and the token on first use, so --help works without them.
func (a *App) Client() (*api.Client, error) {
	if a.client != nil {
		return a.client, nil
	}
	if a.Settings == nil {
		s, err := config.Load(config.Path())
		if err != nil {
			return nil, err
		}
		a.Settings = s
	}
	for _, w := range a.Settings.Warnings {
		fmt.Fprintln(a.Err, "ksuite: warning:", w)
	}
	token, err := a.Settings.ResolveToken()
	if err != nil {
		return nil, err
	}
	c := a.NewClient(token)
	c.MailboxRef = a.Settings.Mailbox
	if a.mailbox != "" {
		c.MailboxRef = a.mailbox
	}
	if a.Settings.DriveID != "" {
		c.DriveID = a.Settings.DriveID
	}
	a.client = c
	return c, nil
}

// emit prints data as JSON with --json, otherwise calls text.
func (a *App) emit(data any, text func()) error {
	if a.jsonOut {
		enc := json.NewEncoder(a.Out)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(data)
	}
	text()
	return nil
}

func (a *App) printf(format string, args ...any) { fmt.Fprintf(a.Out, format, args...) }

// note goes to stderr so --json output stays clean.
func (a *App) note(format string, args ...any) { fmt.Fprintf(a.Err, format+"\n", args...) }

// Root builds the command tree.
func Root(a *App, version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "ksuite",
		Short:         "Infomaniak kSuite from the command line: Mail, Calendar, kDrive, Contacts",
		Long:          description,
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	root.PersistentFlags().BoolVar(&a.jsonOut, "json", false, "machine-readable output")
	root.PersistentFlags().StringVar(&a.mailbox, "mailbox", "", "mailbox e-mail or uuid (default: the primary one)")
	root.AddCommand(mailCmd(a), calCmd(a), driveCmd(a), contactsCmd(a), whoamiCmd(a))
	return root
}

// Execute runs the CLI and returns the exit code.
func Execute(version string) int {
	a := NewApp()
	return Run(a, version, os.Args[1:])
}

// Run executes args against a and returns the exit code.
func Run(a *App, version string, args []string) int {
	root := Root(a, version)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(a.Err, "ksuite:", err)
		return 1
	}
	return 0
}

func whoamiCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Account, mailbox, kDrive and calendar the token sees",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			p, err := c.Profile()
			if err != nil {
				return err
			}
			box, err := c.Mailbox()
			if err != nil {
				return err
			}
			out := map[string]any{
				"account": p.DisplayName, "mailbox": box.Email, "aliases": box.Aliases,
				"account_timezone": c.AccountTimezone(), "config": a.Settings.Path,
				"sending": map[bool]string{true: "allowed", false: "disabled by policy"}[a.Settings.AllowSend],
			}
			if id, err := c.Drive(); err == nil {
				out["drive_id"] = id
			}
			if cal, err := c.Calendar(""); err == nil {
				out["default_calendar"] = cal.Name
			}
			return a.emit(out, func() {
				for _, k := range []string{"account", "mailbox", "aliases", "account_timezone", "drive_id",
					"default_calendar", "sending", "config"} {
					if v, ok := out[k]; ok {
						a.printf("%-17s %v\n", k, v)
					}
				}
			})
		},
	}
}
