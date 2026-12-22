package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bart1208/ksuite-cli/internal/address"
)

// Mailbox is one mailbox the token can use.
type Mailbox struct {
	UUID      string   `json:"uuid"`
	Email     string   `json:"email"`
	IsPrimary bool     `json:"is_primary"`
	Aliases   []string `json:"aliases"`
}

// Folder is a mail folder, flattened with its full path.
type Folder struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Path      string   `json:"path"`
	Role      string   `json:"role"`
	Unread    int      `json:"unread_count"`
	Total     int      `json:"total_count"`
	Separator string   `json:"separator,omitempty"`
	Children  []Folder `json:"children,omitempty"`
}

// Recipient is a name and an address.
type Recipient struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Attachment as returned with a message or a draft.
type Attachment struct {
	UUID     string `json:"uuid,omitempty"`
	Resource string `json:"resource,omitempty"`
	PartID   any    `json:"part_id,omitempty"`
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size"`
}

// ID is the value to pass to DownloadAttachment.
func (a Attachment) ID() string {
	if a.Resource != "" {
		return a.Resource[strings.LastIndex(a.Resource, "/")+1:]
	}
	if a.PartID != nil {
		return fmt.Sprint(a.PartID)
	}
	return a.UUID
}

// Message is a message summary or, from ReadMessage, the full message.
type Message struct {
	UID            string          `json:"uid"`
	MsgID          string          `json:"msg_id"`
	Date           string          `json:"date"`
	Subject        string          `json:"subject"`
	From           []Recipient     `json:"from"`
	To             []Recipient     `json:"to"`
	Cc             []Recipient     `json:"cc"`
	ReplyTo        []Recipient     `json:"reply_to"`
	Seen           bool            `json:"seen"`
	Flagged        bool            `json:"flagged"`
	HasAttachments bool            `json:"has_attachments"`
	Folder         string          `json:"folder"`
	FolderID       string          `json:"folder_id"`
	Preview        string          `json:"preview"`
	DraftResource  string          `json:"draft_resource"`
	Body           json.RawMessage `json:"body"`
	Attachments    []Attachment    `json:"attachments"`
	Headers        map[string]any  `json:"headers"`
}

// BodyText returns the body and whether it is HTML. The API sends either a string or {value, subtype}.
func (m *Message) BodyText() (string, bool) {
	if len(m.Body) == 0 {
		return "", false
	}
	var s string
	if json.Unmarshal(m.Body, &s) == nil {
		return s, strings.Contains(s, "<")
	}
	var obj struct {
		Value   string `json:"value"`
		Subtype string `json:"subtype"`
	}
	if json.Unmarshal(m.Body, &obj) == nil {
		return obj.Value, obj.Subtype == "html" || (obj.Subtype == "" && strings.Contains(obj.Value, "<"))
	}
	return "", false
}

// SplitUID splits a message id "uid@folder_id" as printed by list and search.
func SplitUID(id string) (uid, folder string, err error) {
	uid, folder, ok := strings.Cut(id, "@")
	if !ok || uid == "" || folder == "" {
		return "", "", errorf("message id %q needs its folder: use the full value printed by list or search (e.g. 7@eJzz…)", id)
	}
	return uid, folder, nil
}

func checkUIDs(ids []string) error {
	for _, id := range ids {
		if _, _, err := SplitUID(id); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) Mailboxes() ([]Mailbox, error) {
	if c.mailboxes == nil {
		var boxes []Mailbox
		if err := c.get(c.MailBase+"/mailbox", url.Values{"with": {"aliases"}}, &boxes); err != nil {
			return nil, err
		}
		if len(boxes) == 0 {
			return nil, errorf("the token sees no mailbox (does it have the workspace:mail scope?)")
		}
		c.mailboxes = boxes
	}
	return c.mailboxes, nil
}

// Mailbox returns the mailbox selected by MailboxRef, or the primary one.
func (c *Client) Mailbox() (*Mailbox, error) {
	if c.mailbox != nil {
		return c.mailbox, nil
	}
	boxes, err := c.Mailboxes()
	if err != nil {
		return nil, err
	}
	if c.MailboxRef == "" {
		c.mailbox = &boxes[0]
		for i := range boxes {
			if boxes[i].IsPrimary {
				c.mailbox = &boxes[i]
				break
			}
		}
		return c.mailbox, nil
	}
	ref := strings.ToLower(c.MailboxRef)
	var names []string
	for i, b := range boxes {
		names = append(names, b.Email)
		if strings.ToLower(b.Email) == ref || strings.ToLower(b.UUID) == ref {
			c.mailbox = &boxes[i]
			return c.mailbox, nil
		}
		for _, alias := range b.Aliases {
			if strings.ToLower(alias) == ref {
				c.mailbox = &boxes[i]
				return c.mailbox, nil
			}
		}
	}
	return nil, errorf("no mailbox %q; mailboxes: %s", c.MailboxRef, strings.Join(names, ", "))
}

func (c *Client) mb() (string, error) {
	box, err := c.Mailbox()
	if err != nil {
		return "", err
	}
	return c.MailBase + "/mail/" + box.UUID, nil
}

// Folders lists every folder, flattened; Infomaniak's internal ".ik" folders included.
func (c *Client) Folders() ([]Folder, error) {
	if c.folders != nil {
		return c.folders, nil
	}
	base, err := c.mb()
	if err != nil {
		return nil, err
	}
	var tree []Folder
	if err := c.get(base+"/folder", url.Values{"with": {"ik-static"}}, &tree); err != nil {
		return nil, err
	}
	var flat []Folder
	var walk func([]Folder, string)
	walk = func(nodes []Folder, prefix string) {
		for _, f := range nodes {
			f.Path = prefix + f.Name
			sep := f.Separator
			if sep == "" {
				sep = "/"
			}
			children := f.Children
			f.Children, f.Separator = nil, ""
			flat = append(flat, f)
			walk(children, f.Path+sep)
		}
	}
	walk(tree, "")
	c.folders = flat
	return flat, nil
}

// Folder finds a folder by id, role (INBOX, SENT, DRAFT, TRASH, ARCHIVE, SPAM), path or name.
func (c *Client) Folder(ref string) (*Folder, error) {
	folders, err := c.Folders()
	if err != nil {
		return nil, err
	}
	keys := []func(Folder) string{
		func(f Folder) string { return f.ID },
		func(f Folder) string { return f.Role },
		func(f Folder) string { return f.Path },
		func(f Folder) string { return f.Name },
	}
	for i, key := range keys {
		for j := range folders {
			v := key(folders[j])
			if v == ref || (i > 0 && v != "" && strings.EqualFold(v, ref)) {
				return &folders[j], nil
			}
		}
	}
	var names []string
	for _, f := range folders {
		if !strings.HasPrefix(f.Path, ".ik") {
			names = append(names, f.Path)
		}
	}
	return nil, errorf("no mail folder %q; folders: %s", ref, strings.Join(names, ", "))
}

// ListOptions filter a folder listing or a search.
type ListOptions struct {
	Limit, Offset   int
	Unread, Flagged bool
	Text, From, To  string
	Subject         string
	Since, Before   string // YYYY-MM-DD
	Everywhere      bool
}

// Messages lists one folder (or, with Everywhere, searches all of them), newest first.
func (c *Client) Messages(folderID string, o ListOptions) ([]Message, error) {
	base, err := c.mb()
	if err != nil {
		return nil, err
	}
	if o.Limit <= 0 {
		o.Limit = 20
	}
	q := url.Values{"offset": {fmt.Sprint(o.Offset)}, "limit": {fmt.Sprint(o.Limit)}, "thread": {"off"}}
	switch {
	case o.Unread:
		q.Set("filters", "unseen")
	case o.Flagged:
		q.Set("filters", "starred")
	}
	for k, v := range map[string]string{"scontains": o.Text, "sfrom": o.From, "sto": o.To, "ssubject": o.Subject} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if o.Since != "" {
		q.Set("sfromdate", o.Since+" 00:00:00")
	}
	if o.Before != "" {
		q.Set("stodate", o.Before+" 00:00:00")
	}
	if o.Everywhere {
		q.Set("severywhere", "1")
	} else if o.Text != "" || o.From != "" || o.To != "" || o.Subject != "" || o.Since != "" || o.Before != "" {
		q.Set("severywhere", "0")
	}
	var data struct {
		Threads []struct {
			Message
			Messages []Message `json:"messages"`
		} `json:"threads"`
	}
	if err := c.get(base+"/folder/"+url.PathEscape(folderID)+"/message", q, &data); err != nil {
		return nil, err
	}
	var out []Message
	for _, t := range data.Threads {
		if len(t.Messages) == 0 {
			out = append(out, t.Message)
		}
		out = append(out, t.Messages...)
	}
	return out, nil
}

// ReadMessage returns a full message, body preferably as HTML.
func (c *Client) ReadMessage(id string) (*Message, error) {
	uid, folder, err := SplitUID(id)
	if err != nil {
		return nil, err
	}
	base, err := c.mb()
	if err != nil {
		return nil, err
	}
	m := &Message{}
	q := url.Values{"prefered_format": {"html"}, "with": {"auto_uncrypt"}}
	if err := c.get(base+"/folder/"+url.PathEscape(folder)+"/message/"+url.PathEscape(uid), q, m); err != nil {
		return nil, err
	}
	return m, nil
}

// DownloadAttachment writes an attachment to w and returns its file name from Content-Disposition.
func (c *Client) DownloadAttachment(id, attachmentID string, w io.Writer) (string, error) {
	uid, folder, err := SplitUID(id)
	if err != nil {
		return "", err
	}
	base, err := c.mb()
	if err != nil {
		return "", err
	}
	h, err := c.download(base+"/folder/"+url.PathEscape(folder)+"/message/"+url.PathEscape(uid)+"/attachment/"+url.PathEscape(attachmentID), w)
	if err != nil {
		return "", err
	}
	if _, params, err := mime.ParseMediaType(h.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		return filepath.Base(params["filename"]), nil
	}
	return attachmentID, nil
}

// MoveMessages moves messages to a folder. Trash and archive are moves too:
// this package never deletes a message permanently.
func (c *Client) MoveMessages(ids []string, folderID string) error {
	if err := checkUIDs(ids); err != nil {
		return err
	}
	base, err := c.mb()
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodPost, url: base + "/message/move",
		body: map[string]any{"uids": ids, "to": folderID, "move_reactions": false}}, nil)
	return err
}

// MoveToRole moves messages to the folder with a role (TRASH, ARCHIVE …).
func (c *Client) MoveToRole(ids []string, role string) (*Folder, error) {
	f, err := c.Folder(role)
	if err != nil {
		return nil, err
	}
	return f, c.MoveMessages(ids, f.ID)
}

// MarkSeen marks messages read or unread.
func (c *Client) MarkSeen(ids []string, seen bool) error {
	return c.messageAction(ids, map[bool]string{true: "seen", false: "unseen"}[seen])
}

// Flag stars or unstars messages.
func (c *Client) Flag(ids []string, flagged bool) error {
	return c.messageAction(ids, map[bool]string{true: "star", false: "unstar"}[flagged])
}

func (c *Client) messageAction(ids []string, action string) error {
	if err := checkUIDs(ids); err != nil {
		return err
	}
	base, err := c.mb()
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodPost, url: base + "/message/" + action, body: map[string]any{"uids": ids}}, nil)
	return err
}

// --- drafts -----------------------------------------------------------------

// Draft is a draft as returned by GET /draft/{uuid}.
type Draft struct {
	UUID         string       `json:"uuid"`
	Date         string       `json:"date"`
	Subject      string       `json:"subject"`
	Body         string       `json:"body"`
	Quote        *string      `json:"quote"`
	MimeType     string       `json:"mime_type"`
	To           []Recipient  `json:"to"`
	Cc           []Recipient  `json:"cc"`
	Bcc          []Recipient  `json:"bcc"`
	References   *string      `json:"references"`
	InReplyTo    *string      `json:"in_reply_to"`
	InReplyToUID *string      `json:"in_reply_to_uid"`
	ForwardedUID *string      `json:"forwarded_uid"`
	IdentityID   any          `json:"identity_id"`
	AckRequest   bool         `json:"ack_request"`
	Priority     string       `json:"priority"`
	StUUID       *string      `json:"st_uuid"`
	Attachments  []Attachment `json:"attachments"`
	// Set on drafts encrypted in the webmail. Every save and send replaces the whole draft, so
	// leaving them out would send a message in clear that its author had encrypted.
	Encrypted          bool    `json:"encrypted"`
	EncryptionPassword *string `json:"encryption_password"`

	newAttachments []string // uploaded attachment uuids, not yet saved
}

func nilIfEmpty(r []Recipient) []Recipient {
	if len(r) == 0 {
		return nil // the API rejects [] with HTTP 422 "must have at least 1 items"
	}
	return r
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// payload is the full body of POST /draft and PUT /draft/{uuid}.
func (c *Client) payload(d *Draft, uuid, action string) (map[string]any, error) {
	box, err := c.Mailbox()
	if err != nil {
		return nil, err
	}
	attachments := []string{}
	for _, a := range d.Attachments {
		if a.UUID != "" {
			attachments = append(attachments, a.UUID)
		}
	}
	attachments = append(attachments, d.newAttachments...)
	mimeType := d.MimeType
	if mimeType == "" {
		mimeType = "text/html"
	}
	priority := d.Priority
	if priority == "" {
		priority = "normal"
	}
	var uuidVal, resource any
	if uuid != "" {
		uuidVal, resource = uuid, "/api/mail/"+box.UUID+"/draft/"+uuid
	}
	return map[string]any{
		"uuid": uuidVal, "subject": d.Subject, "body": d.Body, "quote": d.Quote, "mime_type": mimeType,
		"from":     map[string]any{"id": nil, "name": "", "email": box.Email},
		"reply_to": map[string]any{"name": "", "email": box.Email},
		"to":       nilIfEmpty(d.To), "cc": nilIfEmpty(d.Cc), "bcc": nilIfEmpty(d.Bcc),
		"references": str(d.References), "in_reply_to": d.InReplyTo, "in_reply_to_uid": d.InReplyToUID,
		"forwarded_uid": d.ForwardedUID, "attachments": attachments, "identity_id": d.IdentityID,
		"ack_request": d.AckRequest, "st_uuid": d.StUUID, "uid": nil, "resource": resource,
		"priority": priority, "encrypted": d.Encrypted, "encryption_password": str(d.EncryptionPassword), "event_poll_uuid": nil,
		"action": action, "delay": 0,
	}, nil
}

// Draft returns a draft by uuid, or by its message id in the Drafts folder.
func (c *Client) Draft(ref string) (*Draft, error) {
	base, err := c.mb()
	if err != nil {
		return nil, err
	}
	if strings.Contains(ref, "@") {
		uid, folder, err := SplitUID(ref)
		if err != nil {
			return nil, err
		}
		var m Message
		if err := c.get(base+"/folder/"+url.PathEscape(folder)+"/message/"+url.PathEscape(uid), nil, &m); err != nil {
			return nil, err
		}
		if m.DraftResource == "" {
			return nil, errorf("%s is not a draft", ref)
		}
		ref = m.DraftResource[strings.LastIndex(m.DraftResource, "/")+1:]
	}
	d := &Draft{}
	if err := c.get(base+"/draft/"+url.PathEscape(ref), nil, d); err != nil {
		return nil, err
	}
	if d.UUID == "" {
		d.UUID = ref
	}
	return d, nil
}

// Drafts lists the Drafts folder, each message with its draft uuid.
func (c *Client) Drafts(limit int) ([]Message, error) {
	f, err := c.Folder("DRAFT")
	if err != nil {
		return nil, err
	}
	return c.Messages(f.ID, ListOptions{Limit: limit})
}

// DraftUUID extracts the draft uuid from a message in the Drafts folder.
func DraftUUID(m Message) string {
	return m.DraftResource[strings.LastIndex(m.DraftResource, "/")+1:]
}

// AttachFile uploads a file and queues it on the draft; SaveDraft links it.
func (c *Client) AttachFile(d *Draft, path string) error {
	base, err := c.mb()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	mimeType := mime.TypeByExtension(filepath.Ext(name))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	var res struct {
		UUID string `json:"uuid"`
	}
	_, err = c.call(request{method: http.MethodPost, url: base + "/draft/attachment", body: bytes.NewReader(data),
		size: int64(len(data)), headers: map[string]string{
			"Content-Type":                "application/x-www-form-urlencoded",
			"x-ws-attachment-disposition": "attachment",
			"x-ws-attachment-filename":    url.QueryEscape(name),
			"x-ws-attachment-mime-type":   mimeType,
		}}, &res)
	if err != nil {
		return err
	}
	d.newAttachments = append(d.newAttachments, res.UUID)
	return nil
}

// SaveDraft creates the draft (empty UUID) or updates it, and returns it as saved.
func (c *Client) SaveDraft(d *Draft) (*Draft, error) {
	base, err := c.mb()
	if err != nil {
		return nil, err
	}
	p, err := c.payload(d, d.UUID, "save")
	if err != nil {
		return nil, err
	}
	var res struct {
		UUID string `json:"uuid"`
	}
	if d.UUID == "" {
		_, err = c.call(request{method: http.MethodPost, url: base + "/draft", body: p}, &res)
	} else {
		_, err = c.call(request{method: http.MethodPut, url: base + "/draft/" + url.PathEscape(d.UUID), body: p}, &res)
		res.UUID = d.UUID
	}
	if err != nil {
		return nil, err
	}
	return c.Draft(res.UUID)
}

// SendDraft sends an existing draft. There is no compose-and-send in this package:
// whatever is sent was a draft a person could read first.
func (c *Client) SendDraft(d *Draft) error {
	if len(d.To)+len(d.Cc)+len(d.Bcc) == 0 {
		return errorf("the draft has no recipients")
	}
	base, err := c.mb()
	if err != nil {
		return err
	}
	p, err := c.payload(d, d.UUID, "send")
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodPut, url: base + "/draft/" + url.PathEscape(d.UUID), body: p}, nil)
	return err
}

// DeleteDraft deletes a draft (the only hard delete in this package, and only for drafts).
func (c *Client) DeleteDraft(uuid string) error {
	base, err := c.mb()
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodDelete, url: base + "/draft/" + url.PathEscape(uuid)}, nil)
	return err
}

// ReplyTo fills threading headers, recipients and subject of d from the message id.
func (c *Client) ReplyTo(d *Draft, id string, setRecipients, setSubject bool) error {
	src, err := c.ReadMessage(id)
	if err != nil {
		return err
	}
	var refs []string
	for k, v := range src.Headers {
		if strings.EqualFold(k, "references") {
			if s, ok := v.(string); ok {
				refs = strings.Fields(s)
			}
		}
	}
	if src.MsgID != "" && !contains(refs, src.MsgID) {
		refs = append(refs, src.MsgID)
	}
	joined := strings.Join(refs, " ")
	msgID, uid := src.MsgID, src.UID
	d.References, d.InReplyTo, d.InReplyToUID = &joined, &msgID, &uid
	if setRecipients {
		d.To = src.ReplyTo
		if len(d.To) == 0 {
			d.To = src.From
		}
	}
	if setSubject {
		d.Subject = src.Subject
		if !regexp.MustCompile(`(?i)^re:`).MatchString(d.Subject) {
			d.Subject = "Re: " + d.Subject
		}
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

var reNamed = regexp.MustCompile(`^(.*)<([^<>]+)>$`)

// ParseRecipients parses "a@x.ch, Name <b@y.ch>, \"Lee, Ann\" <c@z.ch>".
func ParseRecipients(s string) ([]Recipient, error) {
	parts, err := splitRecipients(s)
	if err != nil {
		return nil, err
	}
	var out []Recipient
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		r := Recipient{Email: part}
		if m := reNamed.FindStringSubmatch(part); m != nil {
			r = Recipient{Name: unquote(strings.TrimSpace(m[1])), Email: strings.TrimSpace(m[2])}
		}
		if !address.Valid(r.Email) {
			return nil, errorf("not an e-mail address: %q (separate several with commas; quote a name that contains one)", r.Email)
		}
		out = append(out, r)
	}
	return out, nil
}

// splitRecipients splits on the commas outside double quotes.
func splitRecipients(s string) ([]string, error) {
	var parts []string
	start, quoted, escaped := 0, false, false
	for i, r := range s {
		switch {
		case escaped:
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	if quoted {
		return nil, errorf("unclosed quote in %q", s)
	}
	return append(parts, s[start:]), nil
}

// unquote removes the quotes around a display name and the backslashes inside them.
func unquote(name string) string {
	if len(name) < 2 || name[0] != '"' || name[len(name)-1] != '"' {
		return name
	}
	return strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(name[1 : len(name)-1])
}

// --- permanent deletion (policy level full) --------------------------------

// DeleteMessages deletes messages permanently. It cannot be undone.
func (c *Client) DeleteMessages(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if err := checkUIDs(ids); err != nil {
		return err
	}
	base, err := c.mb()
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodPost, url: base + "/message/delete",
		body: map[string]any{"uids": ids, "move_reactions": false}}, nil)
	return err
}

// EmptiableRoles are the folders EmptyFolder accepts: emptying Trash or Spam is what the
// webmail offers; wiping the Inbox in one call is not.
var EmptiableRoles = []string{"TRASH", "SPAM"}

// EmptyFolder permanently deletes every message in a Trash or Spam folder, in batches.
// It returns how many were deleted.
func (c *Client) EmptyFolder(f *Folder) (int, error) {
	if !slices.Contains(EmptiableRoles, f.Role) {
		return 0, errorf("refusing to empty %q: only the Trash and Spam folders can be emptied", f.Path)
	}
	deleted := 0
	seen := map[string]bool{}
	for {
		msgs, err := c.Messages(f.ID, ListOptions{Limit: 100})
		if err != nil {
			return deleted, err
		}
		if len(msgs) == 0 {
			return deleted, nil
		}
		ids := make([]string, 0, len(msgs))
		for _, m := range msgs {
			if seen[m.UID] { // the server kept a message we deleted: stop rather than loop
				return deleted, errorf("message %s is still in %s after deletion", m.UID, f.Path)
			}
			seen[m.UID] = true
			ids = append(ids, m.UID)
		}
		if err := c.DeleteMessages(ids); err != nil {
			return deleted, err
		}
		deleted += len(ids)
	}
}
