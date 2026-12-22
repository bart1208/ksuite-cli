package cli

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bart1208/ksuite-cli/internal/config"
	"github.com/bart1208/ksuite-cli/internal/fakeapi"
	"github.com/bart1208/ksuite-cli/internal/policy"
)

// A command added without need(...) would silently require "full": make that a test failure.
func TestEveryCommandDeclaresItsLevel(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Runnable() && c.HasParent() {
			if _, ok := c.Annotations[levelKey]; !ok {
				t.Errorf("%q has no level: wrap it in need(...)", c.CommandPath())
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(Root(NewApp(), "test"))
}

// The level table in the README and the help text must match the code.
func TestLevelsOfKeyCommands(t *testing.T) {
	want := map[string]policy.Level{
		"mail read": policy.Read, "mail draft show": policy.Read, "drive get": policy.Read, "whoami": policy.Read,
		"mail draft new": policy.Draft, "mail draft delete": policy.Draft,
		"mail trash": policy.Organize, "cal add": policy.Organize, "drive put": policy.Organize, "drive trash": policy.Organize,
		"drive unshare": policy.Organize,
		"mail send":     policy.Send, "cal invite": policy.Send,
		"mail delete": policy.Full, "mail empty": policy.Full, "drive delete": policy.Full,
		"drive empty-trash": policy.Full, "drive share": policy.Full,
	}
	root := Root(NewApp(), "test")
	for path, level := range want {
		cmd, _, err := root.Find(strings.Fields(path))
		if err != nil {
			t.Fatal(path, err)
		}
		if got, _ := levelOf(cmd); got != level {
			t.Errorf("%s: level %s, want %s", path, got, level)
		}
	}
}

func TestBlockedCommandSendsNothingAndExits3(t *testing.T) {
	h := newHarness(t)
	h.settings.Policy.Level = policy.Read
	h.in = strings.NewReader("text")
	code := h.run("mail", "draft", "new", "--to", "ann@example.ch", "--subject", "x")
	if code != ExitBlocked {
		t.Fatalf("exit %d", code)
	}
	if len(h.f.Find("draft")) > 0 || !strings.Contains(h.err.String(), "`mail draft new` needs level draft (current: read") {
		t.Fatalf("calls %d, stderr %q", len(h.f.Find("draft")), h.err.String())
	}
}

func TestLevelFlagOnlyLowers(t *testing.T) {
	h := newHarness(t)
	h.settings.Policy.Level = policy.Organize
	if code := h.run("--level", "read", "mail", "trash", "1@INBOXID"); code != ExitBlocked || len(h.f.Find("move")) > 0 {
		t.Fatalf("--level read must block trash: exit %d", code)
	}
	if !strings.Contains(h.err.String(), "from --level") {
		t.Errorf("stderr should name the source: %q", h.err.String())
	}
	h.settings.Policy = policy.Policy{Level: policy.Organize, Source: "cfg"}
	if code := h.run("--level", "full", "mail", "list"); code != 1 || !strings.Contains(h.err.String(), "cannot raise") {
		t.Fatalf("--level above the config must fail: exit %d, %q", code, h.err.String())
	}
}

func TestSendToAllowlist(t *testing.T) {
	h := newHarness(t)
	h.f.On("GET "+draftPath+"/d1", map[string]any{"uuid": "d1", "subject": "Hello", "body": "Hi",
		"to":  []map[string]string{{"email": "ann@example.ch"}},
		"bcc": []map[string]string{{"email": "Eve@Evil.test"}}})
	h.f.On("PUT "+draftPath+"/d1", map[string]any{})
	h.settings.Policy.SendTo = []string{"*@example.ch"}
	if code := h.run("mail", "send", "d1"); code != ExitBlocked || len(h.f.Find("PUT")) > 0 {
		t.Fatalf("a bcc outside send_to must block: exit %d, %q", code, h.err.String())
	}
	if !strings.Contains(h.err.String(), "Eve@Evil.test") {
		t.Errorf("the refused address must be named: %q", h.err.String())
	}
	h.settings.Policy.SendTo = []string{"*@example.ch", "@evil.test"}
	if code := h.run("mail", "send", "d1"); code != 0 || len(h.f.Find("PUT")) != 1 {
		t.Fatalf("all recipients allowed: exit %d, %q", code, h.err.String())
	}
}

func TestSendWithoutDraftNeedsFull(t *testing.T) {
	h := newHarness(t)
	h.f.On("POST "+draftPath, map[string]any{"uuid": "d9"})
	h.f.On("GET "+draftPath+"/d9", map[string]any{"uuid": "d9", "subject": "Now", "body": "b",
		"to": []map[string]string{{"email": "ann@example.ch"}}})
	h.f.On("PUT "+draftPath+"/d9", map[string]any{})
	args := []string{"mail", "send", "--to", "ann@example.ch", "--subject", "Now", "--body", "b"}
	if code := h.run(args...); code != ExitBlocked || len(h.f.Find("draft")) > 0 {
		t.Fatalf("direct send at level send must be blocked: exit %d", code)
	}
	h.settings.Policy.Level = policy.Full
	if code := h.run(args...); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	if len(h.f.Find("POST "+draftPath)) != 1 || h.f.Last("PUT " + draftPath + "/d9")["action"] != "send" {
		t.Error("expected one saved draft, then sent")
	}
	if code := h.run("mail", "send"); code != 1 {
		t.Error("send with neither a draft nor flags must fail")
	}
	if code := h.run("mail", "send", "d9", "--subject", "changed"); code != 1 {
		t.Error("a DRAFT plus draft flags must fail instead of ignoring the flags")
	}
}

func TestPermanentDeleteAsksOnTerminal(t *testing.T) {
	h := newHarness(t)
	h.settings.Policy.Level = policy.Full
	h.f.On("POST /mail/mail/"+fakeapi.MailboxUUID+"/message/delete", nil)
	h.tty, h.in = true, strings.NewReader("n\n")
	if code := h.run("mail", "delete", "1@INBOXID"); code == 0 || len(h.f.Find("message/delete")) > 0 {
		t.Fatalf("answering n must delete nothing (exit %d)", code)
	}
	h.in = strings.NewReader("y\n")
	if code := h.run("mail", "delete", "1@INBOXID"); code != 0 || len(h.f.Find("message/delete")) != 1 {
		t.Fatalf("answering y must delete (exit %d, %q)", code, h.err.String())
	}
	if h.f.Last("message/delete")["uids"].([]any)[0] != "1@INBOXID" {
		t.Error("wrong uids")
	}
}

func TestDriveTrashTopLevelNeedsFull(t *testing.T) {
	h := newHarness(t)
	h.settings.Policy.Level = policy.Organize
	h.f.On("GET /api/3/drive/99/files/5", map[string]any{"id": 5, "name": "Private", "type": "dir", "parent_id": 1})
	h.f.On("DELETE /api/2/drive/99/files/5", nil)
	if code := h.run("drive", "trash", "5"); code != ExitBlocked || len(h.f.Find("DELETE")) > 0 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
	h.settings.Policy.Level = policy.Full
	if code := h.run("drive", "trash", "5"); code != 0 || len(h.f.Find("DELETE")) != 1 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
}

func TestShareRefusesSecondLinkAndPrintsURL(t *testing.T) {
	h := newHarness(t)
	h.settings.Policy.Level = policy.Full
	h.f.On("GET /api/3/drive/99/files/8", map[string]any{"id": 8, "name": "a.pdf", "type": "file", "parent_id": 5})
	h.f.On("POST /api/2/drive/99/files/8/link", map[string]any{"url": "https://kdrive.example/s/x"})
	if code := h.run("drive", "share", "8", "--expires", "2026-12-31"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	if strings.TrimSpace(h.out.String()) != "https://kdrive.example/s/x" {
		t.Errorf("stdout must be the URL alone: %q", h.out.String())
	}
	h.f.On("GET /api/2/drive/99/files/8/link", map[string]any{"url": "https://kdrive.example/s/x"})
	if code := h.run("drive", "share", "8"); code != 1 || len(h.f.Find("POST")) != 1 {
		t.Fatalf("an existing link must not be replaced: exit %d", code)
	}
	if code := h.run("drive", "share", "8", "--expires", "2026-01-01"); code != 1 {
		t.Error("a past expiry must be refused")
	}
}

func TestActionLog(t *testing.T) {
	h := newHarness(t)
	h.settings.LogPath = filepath.Join(t.TempDir(), "state", "actions.log")
	h.f.On("POST /mail/mail/"+fakeapi.MailboxUUID+"/message/move", nil)
	h.run("mail", "list") // reads are not logged (and the route is missing: an error)
	if code := h.run("mail", "trash", "1@INBOXID"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	h.run("drive", "share", "8", "--password", "hunter2")
	data, err := os.ReadFile(h.settings.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hunter2") {
		t.Fatal("the log must not contain passwords")
	}
	var entries []logEntry
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		var e logEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, e)
	}
	if len(entries) != 3 || entries[0].Action != "mail trash" || entries[0].Result != "started" ||
		entries[1].Action != "mail trash" || entries[1].Result != "ok" ||
		entries[2].Action != "drive share" || entries[2].Result != "blocked" {
		t.Fatalf("entries %+v", entries)
	}
	if info, _ := os.Stat(h.settings.LogPath); runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Errorf("log mode %v", info.Mode().Perm())
	}
}

func TestActionLogFailsClosed(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	h.settings.LogPath = filepath.Join(dir, "file", "actions.log")
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil { // a file where the directory should be
		t.Fatal(err)
	}
	h.f.On("POST /mail/mail/"+fakeapi.MailboxUUID+"/message/move", nil)
	if code := h.run("mail", "trash", "1@INBOXID"); code == 0 || len(h.f.Find("move")) > 0 {
		t.Fatalf("an unwritable log must stop the change: exit %d", code)
	}
}

func TestConfigPolicySettings(t *testing.T) {
	t.Setenv("KSUITE_LEVEL", "")
	write := func(body string) string {
		p := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	s, err := config.Load(write("[policy]\nlevel = \"organize\"\nsend_to = [\"*@example.ch\"]\nlog = \"~/ks.log\"\n"), "")
	if err != nil || s.Policy.Level != policy.Organize || len(s.Policy.SendTo) != 1 || !filepath.IsAbs(s.LogPath) {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := config.Load(write("[policy]\nlevl = \"read\"\n"), ""); err == nil || !strings.Contains(err.Error(), "policy.levl") {
		t.Errorf("a misspelt key must be an error: %v", err)
	}
	if _, err := config.Load(write("[policy]\nsend = false\n"), ""); err == nil || !strings.Contains(err.Error(), "replaced by level") {
		t.Errorf("the old send switch must explain the change: %v", err)
	}
	if _, err := config.Load(write("[policy]\nlevel = \"admin\"\n"), ""); err == nil {
		t.Error("an unknown level must be an error")
	}
	if _, err := config.Load(write("[policy]\nsend_to = [\"example.ch\"]\n"), ""); err == nil {
		t.Error("a send_to entry without @ must be an error")
	}
	missing := filepath.Join(t.TempDir(), "none.toml")
	if s, _ := config.Load(missing, ""); s.Policy.Level != policy.Send || s.Policy.Source != "default" {
		t.Errorf("default level %+v", s.Policy)
	}
	t.Setenv("KSUITE_LEVEL", "read")
	if s, _ := config.Load(missing, ""); s.Policy.Level != policy.Read || s.Policy.Source != "KSUITE_LEVEL" {
		t.Errorf("KSUITE_LEVEL must lower: %+v", s.Policy)
	}
	t.Setenv("KSUITE_LEVEL", "full")
	if _, err := config.Load(missing, ""); err == nil {
		t.Error("KSUITE_LEVEL must not raise the level")
	}
}

func TestDriveDeleteOnlyTouchesTrashedItems(t *testing.T) {
	h := newHarness(t)
	h.settings.Policy.Level = policy.Full
	h.f.On("GET /api/3/drive/99/trash", []map[string]any{{"id": 15, "name": "old", "type": "dir"}})
	h.f.On("DELETE /api/2/drive/99/trash/15", nil)
	h.f.On("DELETE /api/2/drive/99/trash/3", nil)
	if code := h.run("drive", "delete", "15", "3"); code != 1 || len(h.f.Find("DELETE")) > 0 {
		t.Fatalf("an id outside the trash must stop everything: exit %d, %d deletes", code, len(h.f.Find("DELETE")))
	}
	if code := h.run("drive", "delete", "15"); code != 0 || len(h.f.Find("DELETE /api/2/drive/99/trash/15")) != 1 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
}

func TestProfiles(t *testing.T) {
	t.Setenv("KSUITE_PROFILE", "")
	t.Setenv("KSUITE_LEVEL", "")
	t.Setenv("KSUITE_TOKEN", "env-token-of-the-default-account")
	t.Setenv("KSUITE_MAILBOX", "me@example.ch")
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `token_command = "echo main"
[policy]
level = "full"

[profiles.agent]
token_command = "echo agent"
mailbox = "bot@example.ch"
[profiles.agent.policy]
send_to = ["me@example.ch"]
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	main, err := config.Load(path, "")
	if err != nil || main.Profile != "default" || main.Policy.Level != policy.Full || main.Mailbox != "me@example.ch" {
		t.Fatalf("default: %+v %v", main, err)
	}
	if tok, _ := main.ResolveToken(); tok != "env-token-of-the-default-account" {
		t.Errorf("the default profile takes the environment token, got %q", tok)
	}
	agent, err := config.Load(path, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if agent.Policy.Level != policy.Default || agent.Mailbox != "bot@example.ch" || len(agent.Policy.SendTo) != 1 {
		t.Errorf("a profile must not inherit the top-level level or the env mailbox: %+v", agent)
	}
	if tok, _ := agent.ResolveToken(); tok != "agent" {
		t.Errorf("a profile must use its own token, never the environment one: %q", tok)
	}
	t.Setenv("KSUITE_PROFILE", "agent")
	if s, _ := config.Load(path, ""); s.Profile != "agent" {
		t.Error("KSUITE_PROFILE must select the profile")
	}
	if _, err := config.Load(path, "nobody"); err == nil || !strings.Contains(err.Error(), "agent") {
		t.Errorf("an unknown profile must fail and list the known ones: %v", err)
	}
	bad := filepath.Join(t.TempDir(), "bad.toml")
	_ = os.WriteFile(bad, []byte("[profiles.agent.policy]\nlevle = \"read\"\n"), 0o600)
	if _, err := config.Load(bad, "agent"); err == nil {
		t.Error("a misspelt key inside a profile must be an error")
	}
}

func TestConfigWritableByEveryoneIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[policy]\nlevel = \"read\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o646); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path, ""); err == nil || !strings.Contains(err.Error(), "writable by every user") {
		t.Fatalf("a world-writable config must be refused, got %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path, ""); err != nil {
		t.Fatalf("a readable config without a token is fine: %v", err)
	}
}
