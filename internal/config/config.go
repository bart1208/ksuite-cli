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
	AllowSend    bool
	Warnings     []string
}

type fileFormat struct {
	TokenCommand string `toml:"token_command"`
	Token        string `toml:"token"`
	Mailbox      string `toml:"mailbox"`
	DriveID      any    `toml:"drive_id"`
	Timezone     string `toml:"timezone"`
	Policy       struct {
		Send *bool `toml:"send"`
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
	s := &Settings{Path: path, AllowSend: true}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		var f fileFormat
		if _, err := toml.Decode(string(data), &f); err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", path, err)
		}
		s.Loaded = true
		s.TokenCommand, s.Token, s.Mailbox, s.Timezone = f.TokenCommand, f.Token, f.Mailbox, f.Timezone
		if f.DriveID != nil {
			s.DriveID = fmt.Sprint(f.DriveID)
		}
		if f.Policy.Send != nil {
			s.AllowSend = *f.Policy.Send
		}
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
	return s, nil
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
