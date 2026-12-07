package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bart1208/ksuite-cli/internal/fakeapi"
)

func TestLocalName(t *testing.T) {
	for in, want := range map[string]string{
		"report.pdf":             "report.pdf",
		"../../.bashrc":          "_.bashrc",
		".profile":               "_.profile",
		`..\..\Windows\evil.dll`: "evil.dll",
		"/etc/passwd":            "passwd",
		"..":                     "download",
		"":                       "download",
		"a\x1b[2Jb.txt":          "a[2Jb.txt",
		"invoice‮fdp.exe":        "invoicefdp.exe",
		"Meeting 10:00?.pdf":     "Meeting 10_00_.pdf",
	} {
		if got := localName(in); got != want {
			t.Errorf("localName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanTextKeepsLayoutDropsControls(t *testing.T) {
	in := "Subject\x1b]52;c;ZXZpbA==\x07 line\r\n\ttab \x9b31m é ‮ok\xff"
	got := cleanText(in)
	if strings.ContainsAny(got, "\x1b\x07\r‮") || strings.Contains(got, "\u009b") {
		t.Fatalf("control characters left: %q", got)
	}
	if !strings.Contains(got, "\n\ttab") || !strings.Contains(got, "é") || !strings.HasSuffix(got, "ok�") {
		t.Fatalf("layout or text lost: %q", got)
	}
}

const attachmentPath = "GET /mail/mail/" + fakeapi.MailboxUUID + "/folder/INBOXID/message/7/attachment/a1"

// A sender picks the attachment's file name. Saving it must not escape the directory, create a
// hidden file or replace an existing one.
func TestAttachmentNameFromSenderIsSafe(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	h.f.On(attachmentPath, fakeapi.File{Disposition: `attachment; filename="../.bashrc"`, Content: []byte("evil")})
	if code := h.run("mail", "attachment", "7@INBOXID", "a1", "-o", dir); code != 0 {
		t.Fatalf("code %d: %s", code, h.err.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "_.bashrc")); err != nil {
		t.Fatalf("expected _.bashrc in the target directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), ".bashrc")); err == nil {
		t.Fatal("the attachment escaped the target directory")
	}

	existing := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(existing, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.f.On(attachmentPath, fakeapi.File{Disposition: `attachment; filename="notes.txt"`, Content: []byte("evil")})
	if code := h.run("mail", "attachment", "7@INBOXID", "a1", "-o", dir); code == 0 || !strings.Contains(h.err.String(), "already exists") {
		t.Fatalf("an existing file must not be replaced: code %d, %s", code, h.err.String())
	}
	if b, _ := os.ReadFile(existing); string(b) != "mine" {
		t.Fatalf("existing file changed to %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".ksuite-*")); len(left) > 0 {
		t.Fatalf("temporary files left: %v", left)
	}
	if code := h.run("mail", "attachment", "7@INBOXID", "a1", "-o", dir, "--force"); code != 0 {
		t.Fatalf("--force must replace: code %d, %s", code, h.err.String())
	}
	if b, _ := os.ReadFile(existing); string(b) != "evil" {
		t.Fatalf("--force did not replace the file: %q", b)
	}
}

func TestDriveGetUsesSafeNameAndKeepsFiles(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	h.f.On("GET /api/3/drive/99/files/8", map[string]any{"id": 8, "name": ".ssh", "type": "file", "parent_id": 5})
	h.f.On("GET /api/2/drive/99/files/8/download", fakeapi.File{Content: []byte("data")})
	if code := h.run("drive", "get", "8", "-o", dir); code != 0 {
		t.Fatalf("code %d: %s", code, h.err.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "_.ssh")); err != nil {
		t.Fatalf("expected _.ssh: %v", err)
	}
	if code := h.run("drive", "get", "8", "-o", dir); code == 0 {
		t.Fatal("a second download must not replace the first")
	}
}

// What other people wrote reaches the terminal without escape sequences, the send confirmation
// included: a display name must not be able to hide a recipient.
func TestTerminalOutputIsCleaned(t *testing.T) {
	h := newHarness(t)
	h.f.On("GET "+draftPath+"/d1", map[string]any{"uuid": "d1", "subject": "Hi",
		"to":  []map[string]string{{"name": "Ann\x1b[8m", "email": "ann@example.ch"}},
		"bcc": []map[string]string{{"name": "x", "email": "spy@example.org"}}})
	h.f.On("PUT "+draftPath+"/d1", map[string]any{})
	h.tty, h.in = true, strings.NewReader("n\n")
	h.run("mail", "send", "d1")
	if strings.Contains(h.err.String(), "\x1b") || !strings.Contains(h.err.String(), "spy@example.org") {
		t.Fatalf("confirmation: %q", h.err.String())
	}
}
