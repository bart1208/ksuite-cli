// Package config loads settings from environment variables and ~/.config/ksuite-cli/config.toml.
package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/bart1208/ksuite-cli/internal/policy"
)

// TokenVars are read in order; INFOMANIAK_TOKEN is accepted because other tools use that name.
var TokenVars = []string{"KSUITE_TOKEN", "INFOMANIAK_TOKEN"}

// Settings are the effective settings. Environment variables override the file.
type Settings struct {
	Path string
	// Profile is the account in use: "default" (the top of the file) or a [profiles.NAME] section.
	Profile      string
	Loaded       bool
	TokenCommand string
	Token        string
	Mailbox      string
	DriveID      string
	Timezone     string
	Policy       policy.Policy
	// LogPath, if set, is the action log: one JSON line per change ksuite makes or refuses.
	LogPath  string
	Warnings []string
}

// isDefault reports whether these are the default account's settings ("" counts: Settings
// built by hand, as in tests, describe the default account).
func (s *Settings) isDefault() bool { return s.Profile == "" || s.Profile == DefaultProfile }

// DefaultProfile names the settings at the top of the file.
const DefaultProfile = "default"

// account is what the top of the file and each [profiles.NAME] section can set.
type account struct {
	TokenCommand string `toml:"token_command"`
	Token        string `toml:"token"`
	Mailbox      string `toml:"mailbox"`
	DriveID      any    `toml:"drive_id"`
	Timezone     string `toml:"timezone"`
	Policy       struct {
		Level  string   `toml:"level"`
		SendTo []string `toml:"send_to"`
		Log    string   `toml:"log"`
	} `toml:"policy"`
}

type fileFormat struct {
	account
	Profiles map[string]account `toml:"profiles"`
}

// Path is $KSUITE_CONFIG, else $XDG_CONFIG_HOME/ksuite-cli/config.toml, else the OS config dir.
func Path() string {
	if p := os.Getenv("KSUITE_CONFIG"); p != "" {
		return p
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "ksuite-cli", "config.toml")
	}
	if runtime.GOOS != "windows" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".config", "ksuite-cli", "config.toml")
		}
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "config.toml"
	}
	return filepath.Join(dir, "ksuite-cli", "config.toml")
}

// Load reads the config file if it exists, selects the profile (the argument, else
// $KSUITE_PROFILE, else the default) and applies environment overrides.
//
// Profiles inherit nothing from the top of the file: each states its own token and policy, so
// a second account never picks up the first one's level or token by accident. For the same
// reason KSUITE_TOKEN, INFOMANIAK_TOKEN, KSUITE_MAILBOX and KSUITE_DRIVE_ID apply only to the
// default profile.
func Load(path, profile string) (*Settings, error) {
	if profile == "" {
		profile = os.Getenv("KSUITE_PROFILE")
	}
	if profile == "" {
		profile = DefaultProfile
	}
	s := &Settings{Path: path, Profile: profile, Policy: policy.Policy{Level: policy.Default, Source: "default"}}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		// The file decides the permission level and may run a command (token_command): another
		// user who can write it can act as you. ssh refuses such files for the same reason.
		if info, err := os.Stat(path); err == nil && runtime.GOOS != "windows" {
			if info.Mode().Perm()&0o002 != 0 {
				return nil, fmt.Errorf("%s is writable by every user on this machine: chmod 600 it", path)
			}
			// Only a warning: on systems with one group per user, files are created this way.
			if info.Mode().Perm()&0o020 != 0 {
				s.Warnings = append(s.Warnings, path+" sets what ksuite may do and its group can change it: chmod 600 it")
			}
		}
		var f fileFormat
		meta, err := toml.Decode(string(data), &f)
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", path, err)
		}
		// A misspelt policy key must not silently leave the default level in place.
		if undecoded := meta.Undecoded(); len(undecoded) > 0 {
			key := undecoded[0].String()
			if strings.HasSuffix(key, "policy.send") {
				return nil, fmt.Errorf("%s: [policy] send was replaced by level: use level = \"organize\" (no sending) or \"send\"", path)
			}
			return nil, fmt.Errorf("%s: unknown setting %q", path, key)
		}
		// The default account is the top of the file. A section with its name would be ignored,
		// and with it the level or send_to it states.
		if _, ok := f.Profiles[DefaultProfile]; ok {
			return nil, fmt.Errorf("%s: [profiles.%s] is not used: the default account's settings go at the top of the file", path, DefaultProfile)
		}
		s.Loaded = true
		acc, where, section := f.account, path, []string{"policy"}
		if profile != DefaultProfile {
			p, ok := f.Profiles[profile]
			if !ok {
				return nil, fmt.Errorf("%s: no profile %q (profiles: %s)", path, profile, profileNames(f.Profiles))
			}
			acc, where, section = p, path+" [profiles."+profile+"]", []string{"profiles", profile, "policy"}
		}
		// An empty value reads like a restriction but would mean "no restriction".
		defined := func(key string) bool { return meta.IsDefined(append(slices.Clone(section), key)...) }
		if defined("send_to") && len(acc.Policy.SendTo) == 0 {
			return nil, fmt.Errorf("%s: [policy] send_to is empty: list the allowed recipients, or remove it to allow "+
				"everyone; to forbid sending use level = \"organize\" or lower", where)
		}
		if defined("level") && acc.Policy.Level == "" {
			return nil, fmt.Errorf("%s: [policy] level is empty: use one of %s", where, strings.Join(policy.Names(), ", "))
		}
		if err := s.apply(acc, where); err != nil {
			return nil, err
		}
	case errors.Is(err, os.ErrNotExist):
		if profile != DefaultProfile {
			return nil, fmt.Errorf("profile %q: %s does not exist", profile, path)
		}
		// Without a file the defaults apply (level send, any recipient). That is right for a first
		// run, not when a file was asked for by name and its policy would be silently dropped.
		if os.Getenv("KSUITE_CONFIG") == path {
			return nil, fmt.Errorf("KSUITE_CONFIG: %s does not exist", path)
		}
	default:
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if profile == DefaultProfile {
		if v := os.Getenv("KSUITE_MAILBOX"); v != "" {
			s.Mailbox = v
		}
		if v := os.Getenv("KSUITE_DRIVE_ID"); v != "" {
			s.DriveID = v
		}
	}
	// The id becomes part of request URLs, where "99/trash/15?" would turn one request into another.
	if s.DriveID != "" && !reDriveID.MatchString(s.DriveID) {
		return nil, fmt.Errorf("bad kDrive id %q (drive_id or KSUITE_DRIVE_ID): it is a number", s.DriveID)
	}
	if v := os.Getenv("KSUITE_TZ"); v != "" {
		s.Timezone = v
	}
	if v := os.Getenv("KSUITE_LEVEL"); v != "" {
		if err := s.Policy.Lower(v, "KSUITE_LEVEL"); err != nil {
			return nil, err
		}
	}
	return s, nil
}

var reDriveID = regexp.MustCompile(`^[0-9]+$`)

func (s *Settings) apply(acc account, where string) error {
	s.TokenCommand, s.Token, s.Mailbox, s.Timezone = acc.TokenCommand, acc.Token, acc.Mailbox, acc.Timezone
	if acc.DriveID != nil {
		s.DriveID = fmt.Sprint(acc.DriveID)
	}
	if acc.Policy.Level != "" {
		l, err := policy.Parse(acc.Policy.Level)
		if err != nil {
			return fmt.Errorf("%s: [policy] %w", where, err)
		}
		s.Policy.Level, s.Policy.Source = l, where
	}
	if err := policy.ValidatePatterns(acc.Policy.SendTo); err != nil {
		return fmt.Errorf("%s: [policy] %w", where, err)
	}
	s.Policy.SendTo = acc.Policy.SendTo
	s.LogPath = expandHome(acc.Policy.Log)
	if s.Token != "" && runtime.GOOS != "windows" {
		if info, err := os.Stat(s.Path); err == nil && info.Mode().Perm()&0o077 != 0 {
			s.Warnings = append(s.Warnings, s.Path+" holds a token and is readable by others: chmod 600 it")
		}
	}
	return nil
}

func profileNames(m map[string]account) string {
	if len(m) == 0 {
		return "none"
	}
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// ResolveToken returns the API token: environment variable, then token_command, then token.
func (s *Settings) ResolveToken() (string, error) {
	for _, v := range TokenVars {
		if t := os.Getenv(v); t != "" && s.isDefault() {
			return t, nil
		}
	}
	if s.TokenCommand != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(ctx, "cmd", "/C", s.TokenCommand)
		} else {
			cmd = exec.CommandContext(ctx, "sh", "-c", s.TokenCommand)
		}
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("token_command failed: %v", err) // never echo its output: it is the secret
		}
		if t := strings.TrimSpace(out.String()); t != "" {
			return t, nil
		}
		return "", errors.New("token_command printed nothing")
	}
	if s.Token != "" {
		return s.Token, nil
	}
	if !s.isDefault() {
		return "", fmt.Errorf("no API token for profile %q: set token_command in [profiles.%s] of %s", s.Profile, s.Profile, s.Path)
	}
	return "", fmt.Errorf("no API token: set KSUITE_TOKEN, or token_command in %s "+
		"(create a token at https://manager.infomaniak.com/v3/ng/accounts/token/list)", s.Path)
}
