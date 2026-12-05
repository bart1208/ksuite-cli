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
	"runtime"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/bart1208/ksuite-cli/internal/policy"
)

// TokenVars are read in order; INFOMANIAK_TOKEN is accepted because other tools use that name.
var TokenVars = []string{"KSUITE_TOKEN", "INFOMANIAK_TOKEN"}

// Settings are the effective settings. Environment variables override the file.
type Settings struct {
	Path         string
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

type fileFormat struct {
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

// Load reads the config file if it exists, then applies environment overrides.
func Load(path string) (*Settings, error) {
	s := &Settings{Path: path, Policy: policy.Policy{Level: policy.Default, Source: "default"}}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		var f fileFormat
		meta, err := toml.Decode(string(data), &f)
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", path, err)
		}
		// A misspelt policy key must not silently leave the default level in place.
		if undecoded := meta.Undecoded(); len(undecoded) > 0 {
			key := undecoded[0].String()
			if key == "policy.send" {
				return nil, fmt.Errorf("%s: [policy] send was replaced by level: use level = \"organize\" (no sending) or \"send\"", path)
			}
			return nil, fmt.Errorf("%s: unknown setting %q", path, key)
		}
		s.Loaded = true
		s.TokenCommand, s.Token, s.Mailbox, s.Timezone = f.TokenCommand, f.Token, f.Mailbox, f.Timezone
		if f.DriveID != nil {
			s.DriveID = fmt.Sprint(f.DriveID)
		}
		if f.Policy.Level != "" {
			l, err := policy.Parse(f.Policy.Level)
			if err != nil {
				return nil, fmt.Errorf("%s: [policy] %w", path, err)
			}
			s.Policy.Level, s.Policy.Source = l, path
		}
		if err := policy.ValidatePatterns(f.Policy.SendTo); err != nil {
			return nil, fmt.Errorf("%s: [policy] %w", path, err)
		}
		s.Policy.SendTo = f.Policy.SendTo
		s.LogPath = expandHome(f.Policy.Log)
		if s.Token != "" && runtime.GOOS != "windows" {
			if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
				s.Warnings = append(s.Warnings, path+" holds a token and is readable by others: chmod 600 it")
			}
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if v := os.Getenv("KSUITE_MAILBOX"); v != "" {
		s.Mailbox = v
	}
	if v := os.Getenv("KSUITE_DRIVE_ID"); v != "" {
		s.DriveID = v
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
		if t := os.Getenv(v); t != "" {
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
	return "", fmt.Errorf("no API token: set KSUITE_TOKEN, or token_command in %s "+
		"(create a token at https://manager.infomaniak.com/v3/ng/accounts/token/list)", s.Path)
}
