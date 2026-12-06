package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bart1208/ksuite-cli/internal/api"
	"github.com/bart1208/ksuite-cli/internal/config"
	"github.com/bart1208/ksuite-cli/internal/fakeapi"
	"github.com/bart1208/ksuite-cli/internal/policy"
)

type harness struct {
	f        *fakeapi.Fake
	out, err bytes.Buffer
	in       *strings.Reader
	tty      bool
	settings *config.Settings
}

func newHarness(t *testing.T) *harness {
	h := &harness{f: fakeapi.New(t), in: strings.NewReader(""),
		settings: &config.Settings{Path: "/test/config.toml", DriveID: "99",
			Policy: policy.Policy{Level: policy.Send, Source: "/test/config.toml"}}}
	t.Setenv("KSUITE_TOKEN", "test-token")
	t.Setenv("INFOMANIAK_TOKEN", "")
	h.f.WithMailbox()
	return h
}

func (h *harness) run(args ...string) int {
	h.out.Reset()
	h.err.Reset()
	a := &App{Out: &h.out, Err: &h.err, In: h.in, IsTTY: func() bool { return h.tty },
		Now:      func() time.Time { return time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC) },
		Settings: h.settings, NewClient: func(string) *api.Client { return h.f.Client() }}
	return Run(a, "test", args)
}

const draftPath = "/mail/mail/" + fakeapi.MailboxUUID + "/draft"

func (h *harness) withDraft() {
	h.f.On("GET "+draftPath+"/d1", map[string]any{"uuid": "d1", "subject": "Hello", "body": "<p>Hi <b>Ann</b></p>",
		"to": []map[string]string{{"name": "Ann", "email": "ann@example.ch"}}})
	h.f.On("PUT "+draftPath+"/d1", map[string]any{})
}

func TestSendRefusedBelowLevelSend(t *testing.T) {
	h := newHarness(t)
	h.withDraft()
	h.settings.Policy.Level = policy.Organize
	if code := h.run("mail", "send", "d1"); code != ExitBlocked {
		t.Fatalf("send must be blocked at level organize, exit %d", code)
	}
	if !strings.Contains(h.err.String(), "needs level send (current: organize") || len(h.f.Find("draft")) > 0 {
		t.Fatalf("stderr %q, draft calls %d", h.err.String(), len(h.f.Find("draft")))
	}
}

func TestSendAsksOnTerminal(t *testing.T) {
	h := newHarness(t)
	h.withDraft()
	h.tty, h.in = true, strings.NewReader("n\n")
	if code := h.run("mail", "send", "d1"); code == 0 || len(h.f.Find("PUT")) > 0 {
		t.Fatalf("answering n must not send (code %d)", code)
	}
	if !strings.Contains(h.err.String(), "ann@example.ch") {
		t.Errorf("the prompt must show the recipients: %q", h.err.String())
	}
	h.in = strings.NewReader("y\n")
	if code := h.run("mail", "send", "d1"); code != 0 || len(h.f.Find("PUT")) != 1 {
		t.Fatalf("answering y must send once (code %d, stderr %q)", code, h.err.String())
	}
}

func TestSendWithoutTerminalSendsAndReports(t *testing.T) {
	h := newHarness(t)
	h.withDraft()
	if code := h.run("mail", "send", "d1", "--json"); code != 0 {
		t.Fatalf("code %d: %s", code, h.err.String())
	}
	var out struct {
		Sent draftView `json:"sent"`
	}
	if err := json.Unmarshal(h.out.Bytes(), &out); err != nil || out.Sent.To != "Ann <ann@example.ch>" {
		t.Fatalf("json %q: %v", h.out.String(), err)
	}
	if h.f.Last("PUT " + draftPath + "/d1")["action"] != "send" {
		t.Error("expected action send")
	}
}

func TestInviteRefusedByPolicy(t *testing.T) {
	h := newHarness(t)
	h.settings.Policy.Level = policy.Organize
	h.f.On("GET /api/1/calendar/pim/event/42", map[string]any{"id": 42, "title": "Call",
		"start": "2026-12-20T10:00:00+01:00", "end": "2026-12-20T11:00:00+01:00"})
	if code := h.run("cal", "invite", "42", "ann@example.ch"); code != ExitBlocked || len(h.f.Find("PUT")) > 0 {
		t.Fatal("invite must be blocked below level send")
	}
	h.settings.Policy = policy.Policy{Level: policy.Send, Source: "test", SendTo: []string{"*@example.ch"}}
	if code := h.run("cal", "invite", "42", "ann@example.ch", "eve@evil.test"); code != ExitBlocked || len(h.f.Find("PUT")) > 0 {
		t.Fatalf("invite must respect send_to: exit %d, %q", code, h.err.String())
	}
}

func TestDraftNewFromStdinAndShow(t *testing.T) {
	h := newHarness(t)
	h.f.On("POST "+draftPath, map[string]any{"uuid": "d2"})
	h.f.On("GET "+draftPath+"/d2", map[string]any{"uuid": "d2", "subject": "Report", "body": "<div>Line 1<br>Line &amp; 2</div>",
		"to": []map[string]string{{"email": "ann@example.ch"}}, "cc": []map[string]string{}})
	h.in = strings.NewReader("Line 1\nLine & 2")
	if code := h.run("mail", "draft", "new", "--to", "ann@example.ch", "--subject", "Report"); code != 0 {
		t.Fatalf("code %d: %s", code, h.err.String())
	}
	sent := h.f.Last("POST " + draftPath)
	if sent["body"] != TextToHTML("Line 1\nLine & 2") {
		t.Errorf("body %v", sent["body"])
	}
	if !strings.Contains(h.out.String(), "Line 1\nLine & 2") || !strings.Contains(h.out.String(), "Draft        d2") {
		t.Errorf("output %q", h.out.String())
	}
}

func TestDraftEditChangesOnlyGivenFlags(t *testing.T) {
	h := newHarness(t)
	h.withDraft()
	if code := h.run("mail", "draft", "edit", "d1", "--cc", "Bob <bob@example.ch>"); code != 0 {
		t.Fatalf("code %d: %s", code, h.err.String())
	}
	body := h.f.Last("PUT " + draftPath + "/d1")
	if body["subject"] != "Hello" || body["body"] != "<p>Hi <b>Ann</b></p>" || body["action"] != "save" {
		t.Errorf("untouched fields changed: %v", body)
	}
	cc := body["cc"].([]any)[0].(map[string]any)
	if cc["name"] != "Bob" || cc["email"] != "bob@example.ch" {
		t.Errorf("cc %v", cc)
	}
}

func TestListJSONShape(t *testing.T) {
	h := newHarness(t)
	h.f.On("GET /mail/mail/"+fakeapi.MailboxUUID+"/folder/INBOXID/message", map[string]any{"threads": []map[string]any{
		{"messages": []map[string]any{{"uid": "4@INBOXID", "subject": "", "seen": false,
			"from": []map[string]string{{"email": "x@example.ch"}}}}},
	}})
	if code := h.run("--json", "mail", "list"); code != 0 {
		t.Fatalf("code %d: %s", code, h.err.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("%q: %v", h.out.String(), err)
	}
	if rows[0]["id"] != "4@INBOXID" || rows[0]["subject"] != "(no subject)" || rows[0]["from"] != "x@example.ch" {
		t.Errorf("row %v", rows[0])
	}
}

func TestCalAddAllDayUsesInclusiveLastDay(t *testing.T) {
	h := newHarness(t)
	h.f.On("GET /api/1/calendar/pim/calendar", map[string]any{"calendars": []map[string]any{{"id": 7, "name": "Me", "default": true}}})
	h.f.On("GET /api/2/profile", map[string]any{"preferences": map[string]any{"timezone": map[string]any{"name": "Europe/Zurich"}}})
	h.f.On("POST /api/1/calendar/pim/event", map[string]any{"id": 1, "title": "Holidays", "fullday": true,
		"start": "2026-12-24", "end": "2026-12-27"})
	if code := h.run("cal", "add", "Holidays", "--start", "2026-12-24", "--end", "2026-12-26", "--all-day"); code != 0 {
		t.Fatalf("code %d: %s", code, h.err.String())
	}
	body := h.f.Last("POST /api/1/calendar/pim/event")
	if body["start"] != "2026-12-24 00:00:00" || body["end"] != "2026-12-27 00:00:00" || body["timezone_start"] != "Europe/Zurich" {
		t.Errorf("body %v", body)
	}
	if !strings.Contains(h.out.String(), "2026-12-24 -> 2026-12-26  all day") {
		t.Errorf("output must show the last day itself: %q", h.out.String())
	}
}

func TestHTMLToText(t *testing.T) {
	in := `<html><head><style>p{color:red}</style></head><body><p>Hello&nbsp;Ann,</p><div>Line <b>two</b> &amp; more</div>` +
		`<script>alert(1)</script></body></html>`
	want := "Hello Ann,\n\nLine two & more"
	if got := HTMLToText(in); got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if HTMLToText("plain") != "plain" {
		t.Error("plain text must pass through")
	}
}

func TestTokenResolutionOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("token_command = \"echo from-command\"\ntoken = \"from-file\"\n[policy]\nlevel = \"draft\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KSUITE_TOKEN", "")
	t.Setenv("INFOMANIAK_TOKEN", "")
	s, err := config.Load(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Policy.Level != policy.Draft || s.Policy.Source != path {
		t.Errorf("[policy] level not applied: %+v", s.Policy)
	}
	if tok, _ := s.ResolveToken(); tok != "from-command" {
		t.Errorf("token_command must win over token, got %q", tok)
	}
	t.Setenv("INFOMANIAK_TOKEN", "from-env")
	if tok, _ := s.ResolveToken(); tok != "from-env" {
		t.Errorf("the environment must win, got %q", tok)
	}
	s.TokenCommand = "exit 3"
	t.Setenv("INFOMANIAK_TOKEN", "")
	if _, err := s.ResolveToken(); err == nil {
		t.Error("a failing token_command must be an error")
	}
}

func TestConfigWarnsAboutReadableToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`token = "x"`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := config.Load(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) == 0 {
		t.Error("expected a chmod warning")
	}
}
