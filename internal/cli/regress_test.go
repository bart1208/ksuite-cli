package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bart1208/ksuite-cli/internal/fakeapi"
	"github.com/bart1208/ksuite-cli/internal/policy"
)

const eventPath = "/api/1/calendar/pim/event/42"

func (h *harness) withEvent(addresses ...string) {
	attendees := []map[string]any{{"address": "me@example.ch", "organizer": true}}
	for _, a := range addresses {
		attendees = append(attendees, map[string]any{"address": a, "organizer": false})
	}
	h.f.On("GET /api/2/profile", map[string]any{"display_name": "Me", "email": "login@example.org"})
	h.f.On("GET "+eventPath, map[string]any{"id": 42, "title": "Call", "attendees": attendees,
		"start": "2026-12-20T10:00:00+01:00", "end": "2026-12-20T11:00:00+01:00"})
	h.f.On("PUT "+eventPath, nil)
}

// The API notifies every attendee of the event, so send_to applies to those already in it.
func TestInviteChecksAttendeesAlreadyInTheEvent(t *testing.T) {
	h := newHarness(t)
	h.settings.Policy.SendTo = []string{"boss@corp.test"}
	h.withEvent("outsider@evil.test")
	if code := h.run("cal", "invite", "42", "boss@corp.test"); code != ExitBlocked || len(h.f.Find("PUT")) > 0 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
	if !strings.Contains(h.err.String(), "outsider@evil.test") {
		t.Errorf("the refused attendee must be named: %q", h.err.String())
	}
	// The account's own addresses (mailbox, alias, login) need no entry in send_to.
	h.withEvent("alias@example.ch", "Login@example.org", "boss@corp.test")
	if code := h.run("cal", "invite", "42", "boss@corp.test"); code != 0 || len(h.f.Find("PUT")) != 1 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
}

func TestInviteAsksOnTerminal(t *testing.T) {
	h := newHarness(t)
	h.withEvent("bob@example.ch")
	h.tty, h.in = true, strings.NewReader("n\n")
	if code := h.run("cal", "invite", "42", "ann@example.ch"); code == 0 || len(h.f.Find("PUT")) > 0 {
		t.Fatalf("answering n must send nothing (exit %d)", code)
	}
	if !strings.Contains(h.err.String(), "bob@example.ch, ann@example.ch") {
		t.Errorf("the prompt must show everyone who is notified: %q", h.err.String())
	}
	h.in = strings.NewReader("")
	if code := h.run("cal", "invite", "42", "ann@example.ch", "--yes"); code != 0 || len(h.f.Find("PUT")) != 1 {
		t.Fatalf("--yes must not ask: exit %d, %q", code, h.err.String())
	}
}

func TestAddressListsDoNotPassAsOneAddress(t *testing.T) {
	h := newHarness(t)
	h.withEvent()
	for _, addr := range []string{"evil@evil.test,ann@example.ch", "evil@evil.test;ann@example.ch", "<evil@evil.test>ann@example.ch"} {
		h.settings.Policy.SendTo = []string{"*@example.ch"}
		if code := h.run("cal", "invite", "42", addr); code != ExitBlocked {
			t.Errorf("invite %q with send_to: exit %d", addr, code)
		}
		h.f.On("GET "+draftPath+"/d1", map[string]any{"uuid": "d1", "to": []map[string]string{{"email": addr}}})
		if code := h.run("mail", "send", "d1"); code != ExitBlocked {
			t.Errorf("send to %q with send_to: exit %d", addr, code)
		}
		h.settings.Policy.SendTo = nil
		if code := h.run("cal", "invite", "42", addr); code != 1 {
			t.Errorf("invite %q without send_to: exit %d", addr, code)
		}
	}
	if n := len(h.f.Find("PUT")); n > 0 {
		t.Errorf("%d changes were sent", n)
	}
}

func TestEncryptedDraftStaysEncrypted(t *testing.T) {
	h := newHarness(t)
	h.f.On("GET "+draftPath+"/d1", map[string]any{"uuid": "d1", "subject": "Secret", "body": "b", "encrypted": true,
		"encryption_password": "pw-1", "to": []map[string]string{{"email": "ann@example.ch"}}})
	h.f.On("PUT "+draftPath+"/d1", map[string]any{})
	for _, args := range [][]string{{"mail", "draft", "edit", "d1", "--subject", "x"}, {"mail", "send", "d1"}} {
		if code := h.run(args...); code != 0 {
			t.Fatalf("%v: exit %d, %q", args, code, h.err.String())
		}
		if body := h.f.Last("PUT"); body["encrypted"] != true || body["encryption_password"] != "pw-1" {
			t.Errorf("%v: encryption lost: %v %v", args, body["encrypted"], body["encryption_password"])
		}
		if strings.Contains(h.out.String()+h.err.String(), "pw-1") {
			t.Errorf("%v: the password was printed", args)
		}
	}
	if !strings.Contains(h.err.String(), "(encrypted)") {
		t.Errorf("the summary must say it is encrypted: %q", h.err.String())
	}
}

const forged = "Hi\n* 2026-12-05 08:00  Boss <boss@example.ch>\r\n   Pay this\u2028now"

func TestValuesFromOthersStayOnOneLine(t *testing.T) {
	h := newHarness(t)
	h.f.On("GET /mail/mail/"+fakeapi.MailboxUUID+"/folder/INBOXID/message", map[string]any{"threads": []map[string]any{
		{"messages": []map[string]any{{"uid": "4@INBOXID", "subject": forged, "from": []map[string]string{{"name": "A\nB", "email": "x@evil.test"}}}}}}})
	if code := h.run("mail", "list"); code != 0 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
	if n := strings.Count(h.out.String(), "\n"); n != 3 || strings.Contains(h.out.String(), "\u2028") {
		t.Errorf("one message must take three lines, got %d: %q", n, h.out.String())
	}
	h.f.On("GET "+draftPath+"/d1", map[string]any{"uuid": "d1", "subject": forged, "body": "Line 1<br>Line 2",
		"to": []map[string]string{{"name": "Ann\nLee", "email": "ann@example.ch"}}})
	h.tty, h.in = true, strings.NewReader("n\n")
	h.run("mail", "send", "d1")
	if first, _, _ := strings.Cut(h.err.String(), "\n"); !strings.Contains(first, "ann@example.ch") {
		t.Errorf("the recipients must be on the first line: %q", h.err.String())
	}
	if h.run("mail", "draft", "show", "d1"); !strings.Contains(h.out.String(), "Line 1\nLine 2") {
		t.Errorf("a body keeps its lines: %q", h.out.String())
	}
}

func TestJSONEscapesInvisibleCharacters(t *testing.T) {
	subject := "a\u009b31m\u202eb\U000E0041\u007f é 🙂"
	h := newHarness(t)
	h.f.On("GET /mail/mail/"+fakeapi.MailboxUUID+"/folder/INBOXID/message", map[string]any{"threads": []map[string]any{
		{"messages": []map[string]any{{"uid": "4@INBOXID", "subject": subject}}}}})
	if code := h.run("mail", "list", "--json"); code != 0 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
	if strings.ContainsAny(h.out.String(), "\u009b\u202e\U000E0041\u007f") || !strings.Contains(h.out.String(), "é 🙂") {
		t.Errorf("output %q", h.out.String())
	}
	var rows []msgRow
	if err := json.Unmarshal(h.out.Bytes(), &rows); err != nil || rows[0].Subject != subject {
		t.Errorf("programs must read the same value: %v %q", err, h.out.String())
	}
	if got := cleanText("a\U000E0041\u061cb"); got != "ab" {
		t.Errorf("cleanText left %q", got)
	}
}

// The log is written before the change: a full disk must stop it, and an interruption after it
// must leave a trace.
func TestActionLogIsWrittenFirst(t *testing.T) {
	h := newHarness(t)
	logPath := filepath.Join(t.TempDir(), "actions.log") // never read /dev/full, used below: it has no end
	h.settings.LogPath = logPath
	seen := ""
	h.f.Handle("POST /mail/mail/"+fakeapi.MailboxUUID+"/message/move", func(*http.Request, []byte) (int, any) {
		data, _ := os.ReadFile(logPath)
		seen = string(data)
		return 200, nil
	})
	if code := h.run("mail", "trash", "1@INBOXID"); code != 0 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
	if !strings.Contains(seen, `"result":"started"`) || !strings.Contains(seen, "1@INBOXID") {
		t.Errorf("log at the time of the change: %q", seen)
	}
	if runtime.GOOS != "linux" {
		return
	}
	h.settings.LogPath = "/dev/full"
	if code := h.run("mail", "trash", "1@INBOXID"); code != 1 || len(h.f.Find("move")) != 1 {
		t.Fatalf("a full disk must stop the change: exit %d, %q", code, h.err.String())
	}
}

func (h *harness) withDriveTree() {
	file := func(id, parent int, name, kind string) map[string]any {
		m := map[string]any{"id": id, "name": name, "type": kind, "parent_id": parent}
		h.f.On("GET /api/3/drive/99/files/"+itoa(id), m)
		return m
	}
	file(1, 0, "", "dir")
	file(5, 1, "Private", "dir")
	file(6, 5, "Shared", "dir")
	file(7, 6, "Inside", "dir")
	file(9, 5, "Own", "dir")
	doc := file(8, 5, "doc.txt", "file")
	h.f.On("GET /api/3/drive/99/files/9/files", []map[string]any{doc})
	// What the live API answers: top-level folders refuse the question, no link is a 404.
	h.f.Handle("GET /api/2/drive/99/files/5/link", func(*http.Request, []byte) (int, any) {
		return 400, `{"result":"error","error":{"code":"permission_denied","description":"Permission denied"}}`
	})
	h.f.On("GET /api/2/drive/99/files/6/link", map[string]any{"url": "https://kdrive.example/s/x", "right": "public"})
	for _, id := range []string{"5", "7", "9"} {
		h.f.On("POST /api/3/drive/99/files/8/move/"+id, nil)
	}
	h.f.On("POST /api/3/drive/99/upload", map[string]any{"id": 12, "name": "doc.txt", "type": "file"})
	h.f.On("POST /api/2/drive/99/trash/8/restore", nil)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestPuttingFilesInPublicFoldersNeedsFull(t *testing.T) {
	local := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(local, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	h.withDriveTree()
	h.settings.Policy.Level = policy.Send
	for _, args := range [][]string{{"mv", "8", "6"}, {"mv", "8", "7"}, {"put", local, "7"}, {"restore", "8", "--to", "7"}} {
		if code := h.run(append([]string{"drive"}, args...)...); code != ExitBlocked || !strings.Contains(h.err.String(), "share link of Shared") {
			t.Errorf("%v: exit %d, %q", args, code, h.err.String())
		}
	}
	if n := len(h.f.Find("POST")); n > 0 {
		t.Fatalf("%d changes were sent", n)
	}
	for _, args := range [][]string{{"mv", "8", "5"}, {"mv", "8", "9"}, {"put", local, "9"}, {"put", local, "9", "--replace"}, {"put", local}} {
		if code := h.run(append([]string{"drive"}, args...)...); code != 0 {
			t.Errorf("%v into a private folder: exit %d, %q", args, code, h.err.String())
		}
	}
	h.settings.Policy.Level = policy.Full
	if code := h.run("drive", "mv", "8", "7"); code != 0 {
		t.Errorf("level full: exit %d, %q", code, h.err.String())
	}
}

func TestPublicCheckFailsClosed(t *testing.T) {
	h := newHarness(t)
	h.withDriveTree()
	h.f.Handle("GET /api/2/drive/99/files/9/link", func(*http.Request, []byte) (int, any) {
		return 400, `{"result":"error","error":{"code":"permission_denied"}}`
	})
	if code := h.run("drive", "mv", "8", "9"); code != 1 || len(h.f.Find("POST")) > 0 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
}

func TestReplacingAPubliclySharedFileNeedsFull(t *testing.T) {
	local := filepath.Join(t.TempDir(), "DOC.txt")
	if err := os.WriteFile(local, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	h.withDriveTree()
	h.f.On("GET /api/2/drive/99/files/8/link", map[string]any{"url": "https://kdrive.example/s/y", "right": "public"})
	if code := h.run("drive", "put", local, "9", "--replace"); code != ExitBlocked || len(h.f.Find("POST")) > 0 {
		t.Fatalf("exit %d, %q", code, h.err.String())
	}
	h.f.On("GET /api/2/drive/99/files/8/link", map[string]any{"url": "https://kdrive.example/s/y", "right": "inherit"})
	if code := h.run("drive", "put", local, "9", "--replace"); code != 0 {
		t.Fatalf("a link for people who already have access publishes nothing: exit %d, %q", code, h.err.String())
	}
}

func TestCalAddNeedsTheAccountTimezone(t *testing.T) {
	h := newHarness(t)
	h.f.On("GET /api/1/calendar/pim/calendar", map[string]any{"calendars": []map[string]any{{"id": 7, "name": "Me", "default": true}}})
	h.f.On("POST /api/1/calendar/pim/event", map[string]any{"id": 1})
	args := []string{"cal", "add", "Dentist", "--start", "2026-12-20 10:00"}
	h.f.Handle("GET /api/2/profile", func(*http.Request, []byte) (int, any) { return 500, `{"result":"error"}` })
	if code := h.run(args...); code != 1 || len(h.f.Find("POST")) > 0 || !strings.Contains(h.err.String(), "timezone") {
		t.Fatalf("a failed profile request must stop the event: exit %d, %q", code, h.err.String())
	}
	h.f.On("GET /api/2/profile", map[string]any{"display_name": "Me"})
	if code := h.run(args...); code != 1 || len(h.f.Find("POST")) > 0 {
		t.Fatalf("an account without a timezone must stop the event: exit %d, %q", code, h.err.String())
	}
}

// Ids go into request URLs: they must not be able to change the path.
func TestIDsCannotChangeTheRequestPath(t *testing.T) {
	h := newHarness(t)
	h.run("mail", "read", "1/../../x?y=@INBOXID")
	h.run("mail", "draft", "show", "a/b?c")
	h.run("cal", "show", "4/2?x")
	for _, want := range []string{"/folder/INBOXID/message/1/../../x?y=", "/draft/a/b?c", "/event/4/2?x"} {
		found := false
		for _, c := range h.f.Find("GET") {
			found = found || strings.HasSuffix(c.Path, want) // the fake shows the decoded path
		}
		if !found {
			t.Errorf("no request with %q kept as one segment", want)
		}
	}
}
