package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func load(t *testing.T, body, profile string) (*Settings, error) {
	t.Helper()
	for _, v := range []string{"KSUITE_CONFIG", "KSUITE_PROFILE", "KSUITE_LEVEL", "KSUITE_MAILBOX", "KSUITE_TZ"} {
		t.Setenv(v, "")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path, profile)
}

// A setting that looks like a restriction must restrict or be an error, never be ignored.
func TestRestrictionsAreNotIgnored(t *testing.T) {
	for name, c := range map[string]struct{ body, profile, want string }{
		"profiles.default":      {"[profiles.default.policy]\nlevel = \"read\"\n", "", "top of the file"},
		"empty send_to":         {"[policy]\nsend_to = []\n", "", "send_to is empty"},
		"empty level":           {"[policy]\nlevel = \"\"\n", "", "level is empty"},
		"profile empty send_to": {"[profiles.bot.policy]\nsend_to = []\n", "bot", "send_to is empty"},
		"profile empty level":   {"[profiles.bot.policy]\nlevel = \"\"\n", "bot", "level is empty"},
	} {
		if _, err := load(t, c.body, c.profile); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", name, err, c.want)
		}
	}
	if _, err := load(t, "[profiles.bot.policy]\nlevel = \"read\"\n", "bot"); err != nil {
		t.Errorf("a profile without send_to is fine: %v", err)
	}
}

func TestDriveIDMustBeANumber(t *testing.T) {
	t.Setenv("KSUITE_DRIVE_ID", "99/trash/15?")
	if _, err := load(t, "", ""); err == nil || !strings.Contains(err.Error(), "kDrive id") {
		t.Errorf("from the environment: %v", err)
	}
	t.Setenv("KSUITE_DRIVE_ID", "")
	if _, err := load(t, `drive_id = "9/../8"`, ""); err == nil {
		t.Error("from the file: expected an error")
	}
	for _, body := range []string{"drive_id = 123", `drive_id = "123"`} {
		if s, err := load(t, body, ""); err != nil || s.DriveID != "123" {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestMissingConfigNamedByTheEnvironmentIsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.toml")
	t.Setenv("KSUITE_PROFILE", "")
	t.Setenv("KSUITE_LEVEL", "")
	t.Setenv("KSUITE_CONFIG", missing)
	if _, err := Load(Path(), ""); err == nil || !strings.Contains(err.Error(), "KSUITE_CONFIG") {
		t.Errorf("got %v", err)
	}
	t.Setenv("KSUITE_CONFIG", "")
	if _, err := Load(missing, ""); err != nil {
		t.Errorf("the default path may be missing: %v", err)
	}
}

func TestGroupWritableConfigWarns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	t.Setenv("KSUITE_CONFIG", "")
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o660); err != nil {
		t.Fatal(err)
	}
	if s, err := Load(path, "default"); err != nil || len(s.Warnings) != 1 {
		t.Errorf("want one warning, got %+v, %v", s, err)
	}
}
