// Package cli wires the commands: `ksuite <area> <command>`.
package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/bart1208/ksuite-cli/internal/api"
	"github.com/bart1208/ksuite-cli/internal/config"
	"github.com/bart1208/ksuite-cli/internal/policy"
)

const description = `Unofficial command-line client for Infomaniak kSuite: Mail, Calendar, kDrive and Contacts.

Built for scripts and AI agents: a permission level decides what ksuite may do.

  read      list, read, search, download
  draft     + create, edit and delete mail drafts
  organize  + move, archive, trash, flag; calendar events; kDrive uploads, moves, trash
  send      + send drafts and calendar invitations (the default)
  full      + permanent deletes, public share links, sending without a draft

Set it with [policy] level in the config file; KSUITE_LEVEL or --level can only lower it.
Several accounts: [profiles.NAME] sections, chosen with --profile or KSUITE_PROFILE.
[policy] send_to limits who mail may go to. A refused action exits with code 3.
Every command takes --json.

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

	jsonOut   bool
	mailbox   string
	levelFlag string
	profile   string
	action    string
	args      []string // as given on the command line, for the action log
	log       *os.File
	client    *api.Client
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
	if err := a.loadSettings(); err != nil {
		return nil, err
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
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(data); err != nil {
			return err
		}
		_, err := a.Out.Write(escapeInvisible(buf.Bytes()))
		return err
	}
	text()
	return nil
}

// printf writes text output. Every value shown passes through cleanText and stays on its line:
// much of it was written by other people (see cleanText and oneLine). Only the format can
// break lines; text that has lines of its own goes through printText.
func (a *App) printf(format string, args ...any) {
	_, _ = io.WriteString(a.Out, cleanText(fmt.Sprintf(format, lineArgs(args)...)))
}

// printText writes text with its line breaks, such as a mail body.
func (a *App) printText(s string) { _, _ = io.WriteString(a.Out, cleanText(s)+"\n") }

// note goes to stderr so --json output stays clean.
func (a *App) note(format string, args ...any) {
	_, _ = io.WriteString(a.Err, cleanText(fmt.Sprintf(format, lineArgs(args)...))+"\n")
}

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
	root.PersistentFlags().StringVar(&a.profile, "profile", "", "account from [profiles.NAME] in the config file (also KSUITE_PROFILE)")
	root.PersistentFlags().StringVar(&a.levelFlag, "level", "", "lower the permission level for this run: "+strings.Join(policy.Names(), ", "))
	root.PersistentPreRunE = a.preRun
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
	a.args = args
	_, err := root.ExecuteC()
	a.finishLog(err)
	switch {
	case err == nil:
		return 0
	case policy.IsBlocked(err):
		a.note("ksuite: %v", err)
		return ExitBlocked
	default:
		a.note("ksuite: %v", err)
		return 1
	}
}

func whoamiCmd(a *App) *cobra.Command {
	return need(policy.Read, &cobra.Command{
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
				"account": p.DisplayName, "mailbox": box.Email, "aliases": box.Aliases, "config": a.Settings.Path, "profile": a.Settings.Profile,
				"level": a.Settings.Policy.Level.String(), "level_from": a.Settings.Policy.Source,
			}
			if tz, err := c.AccountTimezone(); err == nil {
				out["account_timezone"] = tz
			} else {
				a.note("ksuite: warning: %v", err)
			}
			if len(a.Settings.Policy.SendTo) > 0 {
				out["send_to"] = a.Settings.Policy.SendTo
			}
			if a.Settings.LogPath != "" {
				out["action_log"] = a.Settings.LogPath
			}
			if id, err := c.Drive(); err == nil {
				out["drive_id"] = id
			}
			if cal, err := c.Calendar(""); err == nil {
				out["default_calendar"] = cal.Name
			}
			return a.emit(out, func() {
				for _, k := range []string{"profile", "account", "mailbox", "aliases", "account_timezone", "drive_id",
					"default_calendar", "level", "level_from", "send_to", "action_log", "config"} {
					if v, ok := out[k]; ok {
						a.printf("%-17s %v\n", k, v)
					}
				}
			})
		},
	})
}
