//go:build e2e

// Package e2e runs ksuite against a real Infomaniak account. It is not part of `go test ./...`.
//
// It needs an account you can spare and a profile for it with level "full" and send_to limited
// to the account's own address, for example:
//
//	[profiles.e2e]
//	token_command = "pass show infomaniak/test-account"
//	[profiles.e2e.policy]
//	level   = "full"
//	send_to = ["test-account@example.ch"]
//
// Run it with:
//
//	KSUITE_E2E=1 KSUITE_PROFILE=e2e KSUITE_E2E_MAILBOX=test-account@example.ch \
//	    go test -tags e2e -v -count=1 ./e2e/
//
// The tests touch only what they create: every message, event, file and folder carries a
// unique tag, mail goes only to the account itself, and permanent deletes target those items
// alone. They never empty the Trash, the Spam folder or the kDrive trash, so the account can be
// one that is also used for other things.
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bart1208/ksuite-cli/internal/cli"
)

type result struct {
	code     int
	out, err string
}

// ks runs one ksuite command in-process, as an unattended program would (no terminal).
func ks(t *testing.T, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	a := cli.NewApp()
	a.Out, a.Err, a.In = &out, &errb, strings.NewReader("")
	a.IsTTY = func() bool { return false }
	code := cli.Run(a, "e2e", args)
	return result{code, out.String(), errb.String()}
}

// must runs a command with --json, fails the test unless it succeeds, and decodes the output.
func must(t *testing.T, v any, args ...string) {
	t.Helper()
	r := ks(t, append([]string{"--json"}, args...)...)
	if r.code != 0 {
		t.Fatalf("ksuite %s: exit %d: %s", strings.Join(args, " "), r.code, r.err)
	}
	if v != nil {
		if err := json.Unmarshal([]byte(r.out), v); err != nil {
			t.Fatalf("ksuite %s: %v in %q", strings.Join(args, " "), err, r.out)
		}
	}
}

var (
	tag     = fmt.Sprintf("ksuite-e2e-%d", time.Now().Unix())
	mailbox string
)

func TestMain(m *testing.M) {
	if os.Getenv("KSUITE_E2E") != "1" {
		fmt.Println("skipping: set KSUITE_E2E=1 (see the package comment)")
		os.Exit(0)
	}
	profile, want := os.Getenv("KSUITE_PROFILE"), os.Getenv("KSUITE_E2E_MAILBOX")
	if profile == "" || profile == "default" || want == "" {
		fmt.Println("refusing to run: set KSUITE_PROFILE to a test profile (not the default account) and KSUITE_E2E_MAILBOX to its address")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestAccountAndPolicy(t *testing.T) {
	var who map[string]any
	must(t, &who, "whoami")
	mailbox, _ = who["mailbox"].(string)
	if !strings.EqualFold(mailbox, os.Getenv("KSUITE_E2E_MAILBOX")) {
		t.Fatalf("the profile reaches %q, not KSUITE_E2E_MAILBOX: stopping before anything is changed", mailbox)
	}
	if who["level"] != "full" {
		t.Fatalf("the test profile needs level full, it has %v", who["level"])
	}
	if r := ks(t, "--level", "read", "mail", "draft", "new", "--to", mailbox, "--subject", tag, "--body", "x"); r.code != cli.ExitBlocked {
		t.Errorf("--level read must block a draft: exit %d %s", r.code, r.err)
	}
	r := ks(t, "mail", "send", "--to", "someone-else@example.com", "--subject", tag, "--body", "x")
	if r.code != cli.ExitBlocked || !strings.Contains(r.err, "send_to") {
		t.Errorf("send_to must block other recipients (set it to the account's own address): exit %d %s", r.code, r.err)
	}
}

func requireMailbox(t *testing.T) {
	if mailbox == "" {
		t.Skip("TestAccountAndPolicy did not establish the mailbox")
	}
}

type row struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
}

// waitFor polls a folder until a message with the subject appears.
func waitFor(t *testing.T, folder, subject string) row {
	t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for {
		var rows []row
		must(t, &rows, "mail", "search", "--folder", folder, "--subject", subject)
		for _, r := range rows {
			if r.Subject == subject {
				return r
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q did not arrive in %s", subject, folder)
		}
		time.Sleep(5 * time.Second)
	}
}

func deleteForever(t *testing.T, ids ...string) {
	t.Helper()
	must(t, nil, append([]string{"mail", "delete", "--yes"}, ids...)...)
}

func TestMailRoundTrip(t *testing.T) {
	requireMailbox(t)
	dir := t.TempDir()
	attachment := filepath.Join(dir, "note.txt")
	content := "attachment " + tag
	if err := os.WriteFile(attachment, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	subject := tag + " mail"

	var d struct {
		Draft       string   `json:"draft"`
		Body        string   `json:"body"`
		Attachments []string `json:"attachments"`
	}
	must(t, &d, "mail", "draft", "new", "--to", mailbox, "--subject", subject, "--body", "first", "--attach", attachment)
	must(t, &d, "mail", "draft", "edit", d.Draft, "--body", "second "+tag)
	if !strings.Contains(d.Body, "second") || len(d.Attachments) != 1 {
		t.Fatalf("draft after edit: %+v", d)
	}
	must(t, nil, "mail", "send", d.Draft)

	got := waitFor(t, "INBOX", subject)
	var msg struct {
		Body        string `json:"body"`
		Attachments []struct {
			ID string `json:"id"`
		} `json:"attachments"`
	}
	must(t, &msg, "mail", "read", got.ID)
	if !strings.Contains(msg.Body, "second "+tag) || len(msg.Attachments) != 1 {
		t.Fatalf("received message: %+v", msg)
	}
	var saved struct {
		Saved string `json:"saved"`
	}
	must(t, &saved, "mail", "attachment", got.ID, msg.Attachments[0].ID, "-o", filepath.Join(dir, "got.txt"))
	if data, _ := os.ReadFile(saved.Saved); string(data) != content {
		t.Errorf("attachment content %q", data)
	}

	must(t, nil, "mail", "mark", got.ID, "--unread")
	must(t, nil, "mail", "flag", got.ID)
	must(t, nil, "mail", "archive", got.ID)
	archived := waitFor(t, "ARCHIVE", subject)
	must(t, nil, "mail", "trash", archived.ID)
	trashed := waitFor(t, "TRASH", subject)
	deleteForever(t, trashed.ID)
	var left []row
	must(t, &left, "mail", "search", "--folder", "TRASH", "--subject", subject)
	if len(left) != 0 {
		t.Errorf("mail delete left %d message(s) in the Trash", len(left))
	}
	deleteForever(t, waitFor(t, "SENT", subject).ID)
}

func TestMailSendWithoutDraft(t *testing.T) {
	requireMailbox(t)
	subject := tag + " direct"
	must(t, nil, "mail", "send", "--to", mailbox, "--subject", subject, "--body", "sent without a draft")
	deleteForever(t, waitFor(t, "INBOX", subject).ID)
	deleteForever(t, waitFor(t, "SENT", subject).ID)
}

func TestDraftDeleteForever(t *testing.T) {
	requireMailbox(t)
	subject := tag + " draft"
	var d struct {
		Draft string `json:"draft"`
	}
	must(t, &d, "mail", "draft", "new", "--to", mailbox, "--subject", subject, "--body", "never sent")
	deleteForever(t, waitFor(t, "DRAFT", subject).ID)
	if r := ks(t, "mail", "draft", "show", d.Draft); r.code == 0 {
		t.Error("the draft still exists after mail delete")
	}
}

type event struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Start   string `json:"start"`
	End     string `json:"end"`
	LastDay string `json:"last_day"`
}

func TestCalendar(t *testing.T) {
	if r := ks(t, "cal", "calendars"); r.code != 0 {
		t.Skipf("no calendar for this token: %s", r.err)
	}
	day := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	var e event
	must(t, &e, "cal", "add", tag+" timed", "--start", day+" 10:00", "--duration", "30", "--location", "e2e")
	t.Cleanup(func() { ks(t, "cal", "delete", fmt.Sprint(e.ID)) })
	var list []event
	must(t, &list, "cal", "list", "--from", day, "--days", "1")
	found := false
	for _, x := range list {
		found = found || x.ID == e.ID
	}
	if !found {
		t.Errorf("event %d not listed on %s", e.ID, day)
	}
	must(t, &e, "cal", "update", fmt.Sprint(e.ID), "--start", day+" 11:00")
	if !strings.Contains(e.Start, "11:00") || !strings.Contains(e.End, "11:30") {
		t.Errorf("update must keep the 30-minute duration: %s -> %s", e.Start, e.End)
	}

	var all event
	must(t, &all, "cal", "add", tag+" all day", "--start", day, "--end", day, "--all-day")
	t.Cleanup(func() { ks(t, "cal", "delete", fmt.Sprint(all.ID)) })
	if all.LastDay != day {
		t.Errorf("one-day all-day event: last day %q, want %s", all.LastDay, day)
	}
	var rec event
	must(t, &rec, "cal", "add", tag+" weekly", "--start", day+" 08:00", "--duration", "15", "--rrule", "FREQ=WEEKLY;COUNT=2")
	t.Cleanup(func() { ks(t, "cal", "delete", fmt.Sprint(rec.ID)) })
}

type file struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

func trashed(t *testing.T, id int64) bool {
	var rows []file
	must(t, &rows, "drive", "trashed")
	for _, r := range rows {
		if r.ID == id {
			return true
		}
	}
	return false
}

func TestDrive(t *testing.T) {
	var who map[string]any
	must(t, &who, "whoami")
	if who["drive_id"] == nil {
		t.Skip("no kDrive for this token")
	}
	base := "1"
	var top []file
	must(t, &top, "drive", "ls")
	for _, f := range top {
		if f.Name == "Private" {
			base = "Private"
		}
	}
	var folder file
	must(t, &folder, "drive", "mkdir", strings.TrimPrefix(base+"/"+tag, "1/"))
	deleted := false
	t.Cleanup(func() { // if a step failed, at least leave nothing outside the trash
		if !deleted && !trashed(t, folder.ID) {
			ks(t, "drive", "trash", fmt.Sprint(folder.ID))
		}
	})

	dir := t.TempDir()
	local := filepath.Join(dir, "doc.txt")
	if err := os.WriteFile(local, []byte("drive "+tag), 0o600); err != nil {
		t.Fatal(err)
	}
	var f file
	must(t, &f, "drive", "put", local, fmt.Sprint(folder.ID), "--level", "organize") // below full: checks for share links
	if r := ks(t, "drive", "put", local, fmt.Sprint(folder.ID)); r.code == 0 {
		t.Error("a second upload with the same name must fail without --replace")
	}
	must(t, nil, "drive", "put", local, fmt.Sprint(folder.ID), "--replace")
	var saved struct {
		Saved string `json:"saved"`
	}
	must(t, &saved, "drive", "get", fmt.Sprint(f.ID), "-o", filepath.Join(dir, "back.txt"))
	if data, _ := os.ReadFile(saved.Saved); string(data) != "drive "+tag {
		t.Errorf("downloaded %q", data)
	}
	must(t, &f, "drive", "rename", fmt.Sprint(f.ID), "renamed.txt")
	var sub file
	must(t, &sub, "drive", "mkdir", strings.TrimPrefix(base+"/"+tag+"/sub", "1/"))
	must(t, nil, "drive", "share", fmt.Sprint(folder.ID))
	if r := ks(t, "drive", "mv", fmt.Sprint(f.ID), fmt.Sprint(sub.ID), "--level", "organize"); r.code != cli.ExitBlocked {
		t.Errorf("mv below a publicly shared folder must need level full: exit %d %s", r.code, r.err)
	}
	must(t, nil, "drive", "unshare", fmt.Sprint(folder.ID))
	must(t, &f, "drive", "mv", fmt.Sprint(f.ID), fmt.Sprint(sub.ID), "--level", "organize")
	if !strings.HasSuffix(f.Path, "/sub/renamed.txt") {
		t.Errorf("after mv: %q", f.Path)
	}

	var link struct {
		URL string `json:"url"`
	}
	must(t, &link, "drive", "share", fmt.Sprint(f.ID))
	if code := httpStatus(t, link.URL); code != http.StatusOK {
		t.Errorf("the share link answers %d without login", code)
	}
	must(t, nil, "drive", "unshare", fmt.Sprint(f.ID))
	if code := httpStatus(t, link.URL); code != http.StatusNotFound {
		t.Errorf("after unshare the link answers %d, want 404", code)
	}

	if r := ks(t, "drive", "delete", fmt.Sprint(f.ID)); r.code == 0 || !strings.Contains(r.err, "not in the kDrive trash") {
		t.Fatalf("drive delete must refuse an item outside the trash: exit %d %s", r.code, r.err)
	}
	must(t, nil, "drive", "trash", fmt.Sprint(f.ID))
	must(t, nil, "drive", "restore", fmt.Sprint(f.ID))
	must(t, nil, "drive", "trash", fmt.Sprint(folder.ID))
	must(t, nil, "drive", "delete", "--yes", fmt.Sprint(folder.ID))
	deleted = true
	if trashed(t, folder.ID) {
		t.Error("drive delete left the folder in the trash")
	}
}

func httpStatus(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}
