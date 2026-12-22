package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	. "github.com/bart1208/ksuite-cli/internal/api"
	"github.com/bart1208/ksuite-cli/internal/fakeapi"
)

func TestMailboxSelection(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	c := f.Client()
	box, err := c.Mailbox()
	if err != nil || box.UUID != fakeapi.MailboxUUID {
		t.Fatalf("primary mailbox: got %+v, %v", box, err)
	}
	for _, ref := range []string{"OTHER@example.ch", "other"} {
		c := f.Client()
		c.MailboxRef = ref
		if box, err := c.Mailbox(); err != nil || box.UUID != "other" {
			t.Errorf("mailbox %q: got %+v, %v", ref, box, err)
		}
	}
	c = f.Client()
	c.MailboxRef = "alias@example.ch"
	if box, err := c.Mailbox(); err != nil || box.UUID != fakeapi.MailboxUUID {
		t.Errorf("alias lookup: got %+v, %v", box, err)
	}
	c = f.Client()
	c.MailboxRef = "nobody@example.ch"
	if _, err := c.Mailbox(); err == nil || !strings.Contains(err.Error(), "me@example.ch") {
		t.Errorf("unknown mailbox should list the real ones, got %v", err)
	}
}

func TestFolderLookup(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	c := f.Client()
	for ref, want := range map[string]string{"INBOX": "INBOXID", "inbox": "INBOXID", "trash": "TRASHID",
		"INBOX/Receipts": "SUBID", "receipts": "SUBID", "ARCHID": "ARCHID"} {
		got, err := c.Folder(ref)
		if err != nil || got.ID != want {
			t.Errorf("Folder(%q) = %+v, %v; want %s", ref, got, err, want)
		}
	}
	if _, err := c.Folder("nope"); err == nil || !strings.Contains(err.Error(), "INBOX/Receipts") {
		t.Errorf("unknown folder should list folders, got %v", err)
	}
}

func TestSplitUIDRequiresFolder(t *testing.T) {
	if _, _, err := SplitUID("7"); err == nil {
		t.Fatal("a bare uid must be rejected: the API needs the folder")
	}
	uid, folder, err := SplitUID("7@eJzz9HP")
	if err != nil || uid != "7" || folder != "eJzz9HP" {
		t.Fatalf("got %q %q %v", uid, folder, err)
	}
}

func TestTrashIsAMoveNeverADelete(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	f.On("POST /mail/mail/"+fakeapi.MailboxUUID+"/message/move", nil)
	c := f.Client()
	if _, err := c.MoveToRole([]string{"1@INBOXID", "2@INBOXID"}, "TRASH"); err != nil {
		t.Fatal(err)
	}
	body := f.Last("message/move")
	if body["to"] != "TRASHID" {
		t.Errorf("moved to %v, want TRASHID", body["to"])
	}
	if got := f.Find("message/delete"); len(got) > 0 {
		t.Errorf("the permanent-delete endpoint must never be called, got %d calls", len(got))
	}
}

func TestDraftPayloadSendsNullForEmptyRecipients(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	f.On("POST /mail/mail/"+fakeapi.MailboxUUID+"/draft", map[string]any{"uuid": "d1"})
	f.On("GET /mail/mail/"+fakeapi.MailboxUUID+"/draft/d1", map[string]any{"uuid": "d1", "subject": "Hi",
		"to": []map[string]string{{"email": "a@example.ch"}}})
	c := f.Client()
	d := &Draft{Subject: "Hi", Body: "<p>x</p>", To: []Recipient{{Email: "a@example.ch"}}, Cc: []Recipient{}}
	saved, err := c.SaveDraft(d)
	if err != nil {
		t.Fatal(err)
	}
	if saved.UUID != "d1" {
		t.Errorf("uuid %q", saved.UUID)
	}
	body := f.Last("POST /mail/mail/" + fakeapi.MailboxUUID + "/draft")
	if body["cc"] != nil || body["bcc"] != nil {
		t.Errorf("empty cc/bcc must be null (the API answers 422 to []), got cc=%v bcc=%v", body["cc"], body["bcc"])
	}
	if body["action"] != "save" || body["uuid"] != nil {
		t.Errorf("a new draft is saved with a null uuid, got action=%v uuid=%v", body["action"], body["uuid"])
	}
	from := body["from"].(map[string]any)
	if from["email"] != "me@example.ch" {
		t.Errorf("from %v", from)
	}
}

func TestSendDraftPutsActionSend(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	f.On("PUT /mail/mail/"+fakeapi.MailboxUUID+"/draft/d1", map[string]any{})
	c := f.Client()
	d := &Draft{UUID: "d1", Subject: "Hi", To: []Recipient{{Email: "a@example.ch"}},
		Attachments: []Attachment{{UUID: "att-1", Name: "x.pdf"}}}
	if err := c.SendDraft(d); err != nil {
		t.Fatal(err)
	}
	body := f.Last("PUT /mail/mail/" + fakeapi.MailboxUUID + "/draft/d1")
	if body["action"] != "send" || body["uuid"] != "d1" {
		t.Errorf("action=%v uuid=%v", body["action"], body["uuid"])
	}
	if !strings.HasSuffix(body["resource"].(string), "/draft/d1") {
		t.Errorf("resource %v", body["resource"])
	}
	atts := body["attachments"].([]any)
	if len(atts) != 1 || atts[0] != "att-1" {
		t.Errorf("attachments must be sent back as uuids, got %v", atts)
	}
}

func TestSendDraftWithoutRecipientsFails(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	if err := f.Client().SendDraft(&Draft{UUID: "d1"}); err == nil {
		t.Fatal("expected an error")
	}
	if len(f.Find("PUT")) > 0 {
		t.Fatal("nothing may be sent")
	}
}

func TestDraftByMessageID(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	f.On("GET /mail/mail/"+fakeapi.MailboxUUID+"/folder/DRAFTID/message/7",
		map[string]any{"uid": "7@DRAFTID", "draft_resource": "/api/mail/" + fakeapi.MailboxUUID + "/draft/d9"})
	f.On("GET /mail/mail/"+fakeapi.MailboxUUID+"/draft/d9", map[string]any{"uuid": "d9", "subject": "S"})
	d, err := f.Client().Draft("7@DRAFTID")
	if err != nil || d.UUID != "d9" {
		t.Fatalf("got %+v, %v", d, err)
	}
}

func TestReplyThreading(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	f.On("GET /mail/mail/"+fakeapi.MailboxUUID+"/folder/INBOXID/message/3", map[string]any{
		"uid": "3@INBOXID", "msg_id": "<b@x>", "subject": "Lunch",
		"from":    []map[string]string{{"name": "Ann", "email": "ann@example.ch"}},
		"headers": map[string]any{"References": "<a@x>"},
	})
	d := &Draft{}
	if err := f.Client().ReplyTo(d, "3@INBOXID", true, true); err != nil {
		t.Fatal(err)
	}
	if *d.InReplyTo != "<b@x>" || *d.References != "<a@x> <b@x>" || *d.InReplyToUID != "3@INBOXID" {
		t.Errorf("threading: %q %q %q", *d.InReplyTo, *d.References, *d.InReplyToUID)
	}
	if d.Subject != "Re: Lunch" || len(d.To) != 1 || d.To[0].Email != "ann@example.ch" {
		t.Errorf("subject %q to %+v", d.Subject, d.To)
	}
}

func TestParseRecipients(t *testing.T) {
	rs, err := ParseRecipients(`a@x.ch, "Ann Lee" <ann@y.ch>,  `)
	if err != nil || len(rs) != 2 || rs[1].Name != "Ann Lee" || rs[1].Email != "ann@y.ch" {
		t.Fatalf("got %+v, %v", rs, err)
	}
	rs, err = ParseRecipients(`"Lee, \"Ann\"" <ann@y.ch>, Bob (work) <bob@y.ch>`)
	if err != nil || len(rs) != 2 || rs[0].Name != `Lee, "Ann"` || rs[0].Email != "ann@y.ch" || rs[1].Name != "Bob (work)" {
		t.Fatalf("got %+v, %v", rs, err)
	}
	for _, bad := range []string{"not-an-address", "a@x.ch;b@x.ch", "a@x.ch b@x.ch", "Lee, Ann <ann@y.ch>",
		`"Ann <ann@y.ch>`, "Ann <a@x.ch;b@x.ch>", "<a@x.ch>b@y.ch"} {
		if rs, err := ParseRecipients(bad); err == nil {
			t.Errorf("%q: expected an error, got %+v", bad, rs)
		}
	}
}

func TestAPIErrorsAreReadable(t *testing.T) {
	f := fakeapi.New(t)
	f.Handle("GET /mail/mailbox", func(*http.Request, []byte) (int, any) {
		return 422, `{"result":"error","error":{"code":"validation_failed","description":"Validation failed",` +
			`"errors":[{"code":"validation_rule_min","description":"The cc field must have at least 1 items."}]}}`
	})
	_, err := f.Client().Mailboxes()
	if err == nil || !strings.Contains(err.Error(), "HTTP 422") || !strings.Contains(err.Error(), "cc field") {
		t.Fatalf("got %v", err)
	}
	if calls := f.Find("mailbox"); calls[0].Header.Get("Authorization") != "Bearer test-token" {
		t.Errorf("missing bearer token")
	}
}

func TestParseWhen(t *testing.T) {
	today := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	cases := map[string]string{
		"2026-12-20":          "2026-12-20 00:00:00",
		"2026-12-20 9:30":     "2026-12-20 09:30:00",
		"2026-12-20T10:00":    "2026-12-20 10:00:00",
		"2026-12-20 10:00:15": "2026-12-20 10:00:15",
		"today":               "2026-12-05 00:00:00",
		"tomorrow":            "2026-12-06 00:00:00",
	}
	for in, want := range cases {
		got, err := ParseWhen(in, false, today)
		if err != nil || got.Format(WallClock) != want {
			t.Errorf("ParseWhen(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	if _, err := ParseWhen("2026-12-20 10:00", true, today); err == nil {
		t.Error("all-day events take a date, not a time")
	}
	if _, err := ParseWhen("20/12/2026", false, today); err == nil {
		t.Error("expected an error")
	}
}

func TestUpdateEventKeepsDurationAndFields(t *testing.T) {
	f := fakeapi.New(t)
	f.On("PUT /api/1/calendar/pim/event/42", map[string]any{})
	loc := "Room 1"
	e := &Event{ID: 42, CalendarID: 7, Title: "Call", Start: "2026-12-20T10:00:00+01:00", End: "2026-12-20T11:30:00+01:00",
		TimezoneStart: "Europe/Zurich", TimezoneEnd: "Europe/Zurich", Location: &loc,
		Alarms: []any{map[string]any{"trigger": "-PT15M"}}}
	start := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	if err := f.Client().UpdateEvent(e, EventChanges{Start: &start}, false); err != nil {
		t.Fatal(err)
	}
	body := f.Last("PUT /api/1/calendar/pim/event/42")
	if body["start"] != "2026-12-21 16:00:00" || body["end"] != "2026-12-21 17:30:00" {
		t.Errorf("moving the start must keep the 90-minute duration: %v -> %v", body["start"], body["end"])
	}
	if body["location"] != "Room 1" || body["timezone_start"] != "Europe/Zurich" || len(body["alarms"].([]any)) != 1 {
		t.Errorf("untouched fields must be sent back: %v", body)
	}
	if body["notifyAttendees"] != false {
		t.Error("update must not notify attendees")
	}
}

func TestInviteAddsOrganizerAndNotifies(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	f.On("GET /api/2/profile", map[string]any{"display_name": "Me", "email": "login@example.ch"})
	f.On("PUT /api/1/calendar/pim/event/42", map[string]any{})
	e := &Event{ID: 42, CalendarID: 7, Title: "Call", Start: "2026-12-20T10:00:00+01:00", End: "2026-12-20T11:00:00+01:00"}
	if err := f.Client().Invite(e, []string{"ann@example.ch", "ANN@example.ch"}); err != nil {
		t.Fatal(err)
	}
	body := f.Last("PUT /api/1/calendar/pim/event/42")
	att := body["attendees"].([]any)
	if len(att) != 2 {
		t.Fatalf("want organizer + one guest (duplicates merged), got %v", att)
	}
	org := att[0].(map[string]any)
	if org["address"] != "me@example.ch" || org["organizer"] != true {
		t.Errorf("organizer %v", org)
	}
	if body["notifyAttendees"] != true {
		t.Error("an invitation must notify")
	}
}

func TestDrivePathResolutionFollowsPagination(t *testing.T) {
	f := fakeapi.New(t)
	f.On("GET /api/2/drive/init", map[string]any{"drives": []map[string]any{{"id": 99}}})
	f.On("GET /api/3/drive/99/files/1", map[string]any{"id": 1, "name": "root", "type": "dir", "path": "/"})
	f.Handle("GET /api/3/drive/99/files/1/files", func(r *http.Request, _ []byte) (int, any) {
		if r.URL.Query().Get("cursor") == "" {
			return 200, `{"result":"success","data":[{"id":5,"name":"Private","type":"dir","parent_id":1}],"cursor":"c2","has_more":true}`
		}
		return 200, `{"result":"success","data":[{"id":3,"name":"Common documents","type":"dir","parent_id":1}],"has_more":false}`
	})
	f.On("GET /api/3/drive/99/files/3/files", []map[string]any{{"id": 8, "name": "Plan.PDF", "type": "file", "parent_id": 3}})
	c := f.Client()
	got, err := c.Resolve("Common documents/plan.pdf")
	if err != nil || got.ID != 8 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := c.Resolve("Common documents/missing"); err == nil || !strings.Contains(err.Error(), "Plan.PDF") {
		t.Errorf("a missing name should list the folder, got %v", err)
	}
}

func TestDriveTrashRefusesTopLevel(t *testing.T) {
	f := fakeapi.New(t)
	c := f.Client()
	c.DriveID = "99"
	if err := c.Trash(&File{ID: 5, Name: "Private", ParentID: RootID}, false); err == nil {
		t.Fatal("top-level folders must not be trashed")
	}
	if err := c.Trash(&File{ID: RootID, Name: ""}, true); err == nil {
		t.Fatal("the root must never be trashed")
	}
	if len(f.Find("DELETE")) > 0 {
		t.Fatal("no request may be sent")
	}
	f.On("DELETE /api/2/drive/99/files/8", nil)
	if err := c.Trash(&File{ID: 8, Name: "x", ParentID: 5}, false); err != nil {
		t.Fatal(err)
	}
	f.On("DELETE /api/2/drive/99/files/5", nil)
	if err := c.Trash(&File{ID: 5, Name: "Private", ParentID: RootID}, true); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyFolderDeletesInBatchesAndOnlyTrashOrSpam(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	c := f.Client()
	inbox, _ := c.Folder("INBOX")
	if _, err := c.EmptyFolder(inbox); err == nil {
		t.Fatal("the inbox must not be emptied")
	}
	pages := [][]string{{"1@TRASHID", "2@TRASHID"}, {"3@TRASHID"}, {}}
	f.Handle("GET /mail/mail/"+fakeapi.MailboxUUID+"/folder/TRASHID/message", func(*http.Request, []byte) (int, any) {
		page := pages[0]
		pages = pages[1:]
		threads := []map[string]any{}
		for _, uid := range page {
			threads = append(threads, map[string]any{"uid": uid})
		}
		return 200, map[string]any{"threads": threads}
	})
	f.On("POST /mail/mail/"+fakeapi.MailboxUUID+"/message/delete", nil)
	trash, _ := c.Folder("TRASH")
	n, err := c.EmptyFolder(trash)
	if err != nil || n != 3 || len(f.Find("message/delete")) != 2 {
		t.Fatalf("deleted %d, %v, %d delete calls", n, err, len(f.Find("message/delete")))
	}
}

func TestEmptyFolderStopsIfMessagesComeBack(t *testing.T) {
	f := fakeapi.New(t)
	f.WithMailbox()
	lists := 0
	f.Handle("GET /mail/mail/"+fakeapi.MailboxUUID+"/folder/TRASHID/message", func(*http.Request, []byte) (int, any) {
		if lists++; lists > 5 { // without the guard the loop would never end: end it here and fail below
			return 200, map[string]any{"threads": []any{}}
		}
		return 200, map[string]any{"threads": []map[string]any{{"uid": "1@TRASHID"}}}
	})
	f.On("POST /mail/mail/"+fakeapi.MailboxUUID+"/message/delete", nil)
	c := f.Client()
	trash, _ := c.Folder("TRASH")
	if _, err := c.EmptyFolder(trash); err == nil || len(f.Find("message/delete")) != 1 {
		t.Fatalf("a message that survives deletion must stop the loop at once: %v, %d deletes", err, len(f.Find("message/delete")))
	}
}

func TestShareLinkRequestAndMissingLink(t *testing.T) {
	f := fakeapi.New(t)
	f.On("POST /api/2/drive/99/files/8/link", map[string]any{"url": "https://kdrive.example/s/abc", "right": "password"})
	c := f.Client()
	c.DriveID = "99"
	link, err := c.CreateLink(&File{ID: 8}, LinkOptions{Password: "pw", ValidUntil: 1800000000})
	if err != nil || link.URL != "https://kdrive.example/s/abc" {
		t.Fatalf("%+v %v", link, err)
	}
	body := f.Last("POST /api/2/drive/99/files/8/link")
	if body["right"] != "password" || body["password"] != "pw" || body["valid_until"] != float64(1800000000) || body["can_edit"] != false {
		t.Errorf("body %v", body)
	}
	if l, err := c.Link(&File{ID: 9}); l != nil || err != nil {
		t.Errorf("a file without a link (HTTP 404) must give nil, nil: %+v %v", l, err)
	}
}

func TestUploadSendsSizeAndConflictMode(t *testing.T) {
	f := fakeapi.New(t)
	f.On("POST /api/3/drive/99/upload", map[string]any{"id": 12, "name": "a.txt", "type": "file"})
	c := f.Client()
	c.DriveID = "99"
	if _, err := c.Upload(5, "a.txt", strings.NewReader("hello"), 5, false); err != nil {
		t.Fatal(err)
	}
	up := f.Find("upload")[0]
	if string(up.Body) != "hello" || !strings.Contains(up.Query, "conflict=error") || !strings.Contains(up.Query, "total_size=5") {
		t.Errorf("upload %q %q", up.Body, up.Query)
	}
}
