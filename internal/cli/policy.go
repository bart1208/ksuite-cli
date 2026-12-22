package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bart1208/ksuite-cli/internal/config"
	"github.com/bart1208/ksuite-cli/internal/policy"
)

// ExitBlocked is the exit code when the policy refused the action, so scripts and agents can
// tell "not allowed" from "failed".
const ExitBlocked = 3

const levelKey = "ksuite/level"

// need marks the level a command requires. Every runnable command must have one: commands
// without it are treated as needing "full" (see levelOf), and a test checks none is missing.
func need(l policy.Level, cmd *cobra.Command) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[levelKey] = l.String()
	return cmd
}

// levelOf returns the level cmd requires. Cobra's own help and completion commands need none.
func levelOf(cmd *cobra.Command) (policy.Level, bool) {
	if v, ok := cmd.Annotations[levelKey]; ok {
		l, err := policy.Parse(v)
		if err == nil {
			return l, true
		}
	}
	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "help" || c.Name() == "completion" || c.Name() == cobra.ShellCompRequestCmd ||
			c.Name() == cobra.ShellCompNoDescRequestCmd {
			return policy.Read, false
		}
	}
	return policy.Full, false // fail closed
}

func (a *App) loadSettings() error {
	if a.Settings != nil {
		return nil
	}
	s, err := config.Load(config.Path(), a.profile)
	if err != nil {
		return err
	}
	a.Settings = s
	return nil
}

// preRun loads the settings, applies --level, opens the action log for commands that change
// something, then checks the command's level.
func (a *App) preRun(cmd *cobra.Command, _ []string) error {
	l, annotated := levelOf(cmd)
	if !annotated && l == policy.Read {
		return nil // help, completion
	}
	if err := a.loadSettings(); err != nil {
		return err
	}
	if a.levelFlag != "" {
		if err := a.Settings.Policy.Lower(a.levelFlag, "--level"); err != nil {
			return err
		}
		a.levelFlag = "" // applied once, even if Run is called again with the same App
	}
	a.action = strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
	if l > policy.Read && a.Settings.LogPath != "" {
		if err := a.openLog(); err != nil {
			return a.logError(err)
		}
	}
	if err := a.require(l, a.action); err != nil {
		return err
	}
	if a.log != nil {
		if err := a.writeLog("started", ""); err != nil {
			return a.logError(err)
		}
	}
	return nil
}

func (a *App) logError(err error) error {
	return fmt.Errorf("action log %s: %w (fix it or remove [policy] log; nothing was changed)", a.Settings.LogPath, err)
}

// require checks the level for an action decided inside a command (e.g. sending without a draft).
func (a *App) require(l policy.Level, action string) error {
	if err := a.loadSettings(); err != nil {
		return err
	}
	return a.Settings.Policy.Require(l, "`"+action+"`")
}

// confirm asks on a terminal unless yes; without a terminal it proceeds (the policy level and
// the caller's own rules decide what an unattended program may do).
func (a *App) confirm(question string, yes bool) error {
	if yes || !a.IsTTY() {
		return nil
	}
	_, _ = io.WriteString(a.Err, cleanText(oneLine(question))+" [y/N] ")
	answer, _ := bufio.NewReader(a.In).ReadString('\n')
	if ans := strings.ToLower(strings.TrimSpace(answer)); ans != "y" && ans != "yes" {
		return errDeclined
	}
	return nil
}

var errDeclined = errors.New("cancelled, nothing was changed")

func (a *App) openLog() error {
	if a.log != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(a.Settings.LogPath), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(a.Settings.LogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	a.log = f
	return nil
}

// logEntry is one line of the action log. A change that was allowed has two: "started", written
// before anything happens, and its outcome. A "started" without an outcome means ksuite was
// interrupted or could not write the second line: the change may have been made.
type logEntry struct {
	Time    string   `json:"time"`
	Profile string   `json:"profile"`
	Action  string   `json:"action"`
	Args    []string `json:"args"`
	Level   string   `json:"level"`
	Result  string   `json:"result"` // started, ok, blocked, cancelled, error
	Error   string   `json:"error,omitempty"`
}

func (a *App) writeLog(result, errText string) error {
	line, err := json.Marshal(logEntry{Time: a.Now().Format(time.RFC3339), Profile: a.Settings.Profile, Action: a.action,
		Args: redact(a.args), Level: a.Settings.Policy.Level.String(), Result: result, Error: errText})
	if err != nil {
		return err
	}
	_, err = a.log.Write(append(line, '\n'))
	return err
}

// finishLog records the outcome of a change or a refusal. Reads are not logged.
func (a *App) finishLog(err error) {
	if a.log == nil {
		return
	}
	defer func() { a.log.Close(); a.log = nil }()
	result, errText := "ok", ""
	switch {
	case err == nil:
	case policy.IsBlocked(err):
		result, errText = "blocked", err.Error()
	case errors.Is(err, errDeclined):
		result = "cancelled"
	default:
		result, errText = "error", err.Error()
	}
	if werr := a.writeLog(result, errText); werr != nil {
		a.note("ksuite: warning: cannot write the outcome to the action log: %v", werr)
	}
}

// redact hides secrets and shortens long values (mail bodies) in logged arguments.
func redact(args []string) []string {
	out := make([]string, 0, len(args))
	hideNext := false
	for _, arg := range args {
		switch {
		case hideNext:
			arg, hideNext = "***", false
		case arg == "--password":
			hideNext = true
		case strings.HasPrefix(arg, "--password="):
			arg = "--password=***"
		}
		if r := []rune(arg); len(r) > 200 {
			arg = string(r[:200]) + "…"
		}
		out = append(out, arg)
	}
	return out
}
