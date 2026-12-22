// Package policy defines what ksuite may do: a level from read-only to full, an optional list of
// recipients mail may go to, and the errors that report a blocked action.
//
// The policy is enforced by ksuite itself. It guards against mistakes and against instructions
// smuggled in through mail content (prompt injection); it is not a security boundary against a
// program that can edit the config file or call the API directly. The token's scopes are.
package policy

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/bart1208/ksuite-cli/internal/address"
)

// Level is a permission level. Each level allows everything the previous one does.
type Level int

const (
	// Read lists, reads, searches and downloads; changes nothing.
	Read Level = iota
	// Draft also creates, edits and deletes mail drafts.
	Draft
	// Organize also makes changes that can be undone: move, archive, trash and flag mail,
	// calendar events without notifications, uploads, folders, moves, renames, kDrive trash.
	Organize
	// Send also sends drafts and calendar invitations.
	Send
	// Full also deletes permanently, creates public share links, sends without a draft and
	// trashes top-level kDrive folders.
	Full
)

// Default is the level when the config file sets none: a person at a terminal can send, with
// a confirmation prompt; nothing irreversible.
const Default = Send

var names = []string{"read", "draft", "organize", "send", "full"}

// Names lists the levels from lowest to highest.
func Names() []string { return append([]string(nil), names...) }

func (l Level) String() string {
	if l >= 0 && int(l) < len(names) {
		return names[l]
	}
	return fmt.Sprintf("level(%d)", int(l))
}

// Parse reads a level name.
func Parse(s string) (Level, error) {
	for i, n := range names {
		if strings.EqualFold(strings.TrimSpace(s), n) {
			return Level(i), nil
		}
	}
	return 0, fmt.Errorf("unknown level %q: use one of %s", s, strings.Join(names, ", "))
}

// Blocked reports an action the policy does not allow. Callers can detect it with errors.As
// to exit with a distinct code.
type Blocked struct {
	Action string
	Reason string
}

func (b *Blocked) Error() string { return "blocked by policy: " + b.Action + " " + b.Reason }

// IsBlocked reports whether err is (or wraps) a policy block.
func IsBlocked(err error) bool {
	var b *Blocked
	return errors.As(err, &b)
}

// Policy is the effective policy for one run.
type Policy struct {
	Level Level
	// Source says where Level came from, for messages: "default", the config path,
	// "KSUITE_LEVEL" or "--level".
	Source string
	// SendTo, if not empty, are the only recipients mail and invitations may go to.
	// Entries are addresses or patterns such as "*@example.ch".
	SendTo []string
}

// Require returns a *Blocked error unless the level allows action.
func (p Policy) Require(need Level, action string) error {
	if p.Level >= need {
		return nil
	}
	return &Blocked{Action: action, Reason: fmt.Sprintf("needs level %s (current: %s, from %s)", need, p.Level, p.Source)}
}

// Lower applies a level that may only restrict the current one (from the environment or a
// flag). Asking for a higher level is an error: raising needs the config file.
func (p *Policy) Lower(name, source string) error {
	l, err := Parse(name)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if l > p.Level {
		return fmt.Errorf("%s=%s cannot raise the level above %s (set in %s); edit the config file to raise it",
			source, l, p.Level, p.Source)
	}
	if l < p.Level {
		p.Level, p.Source = l, source
	}
	return nil
}

// CheckRecipients returns a *Blocked error naming the first address SendTo does not allow.
// With SendTo set, anything that is not exactly one plain address is refused too: a pattern such
// as "*@example.ch" would otherwise match a whole list that ends in an allowed address.
func (p Policy) CheckRecipients(action string, addresses []string) error {
	if len(p.SendTo) == 0 {
		return nil
	}
	for _, a := range addresses {
		if !address.Valid(strings.TrimSpace(a)) {
			return &Blocked{Action: action, Reason: fmt.Sprintf("to %q: send_to is set and this is not a single plain address", a)}
		}
		if !p.allowed(a) {
			return &Blocked{Action: action, Reason: fmt.Sprintf("to %s: not in send_to (%s)", a, strings.Join(p.SendTo, ", "))}
		}
	}
	return nil
}

func (p Policy) allowed(addr string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	for _, pattern := range p.SendTo {
		pattern = strings.ToLower(strings.TrimSpace(pattern))
		if strings.HasPrefix(pattern, "@") {
			pattern = "*" + pattern
		}
		if ok, err := path.Match(pattern, addr); err == nil && ok {
			return true
		}
	}
	return false
}

// ValidatePatterns checks send_to entries.
func ValidatePatterns(patterns []string) error {
	for _, p := range patterns {
		if !strings.Contains(p, "@") {
			return fmt.Errorf("send_to entry %q: use an address or a pattern like *@example.ch", p)
		}
		if _, err := path.Match(strings.ToLower(p), ""); err != nil {
			return fmt.Errorf("send_to entry %q: %v", p, err)
		}
	}
	return nil
}
