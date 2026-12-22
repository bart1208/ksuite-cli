package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bart1208/ksuite-cli/internal/api"
	"github.com/bart1208/ksuite-cli/internal/policy"
)

// msgRow is the stable --json shape of a message summary.
type msgRow struct {
	ID             string `json:"id"`
	Date           string `json:"date"`
	From           string `json:"from"`
	To             string `json:"to"`
	Subject        string `json:"subject"`
	Seen           bool   `json:"seen"`
	Flagged        bool   `json:"flagged"`
	HasAttachments bool   `json:"has_attachments"`
	Folder         string `json:"folder,omitempty"`
	Preview        string `json:"preview,omitempty"`
	Draft          string `json:"draft,omitempty"`
}

func toRow(m api.Message) msgRow {
	subject := m.Subject
	if subject == "" {
		subject = "(no subject)"
	}
	return msgRow{ID: m.UID, Date: m.Date, From: people(m.From), To: people(m.To), Subject: subject, Seen: m.Seen,
		Flagged: m.Flagged, HasAttachments: m.HasAttachments, Folder: m.Folder, Preview: m.Preview}
}

func (a *App) printMessages(rows []msgRow) {
	if len(rows) == 0 {
		a.printf("(no messages)\n")
	}
	for _, r := range rows {
		mark := "  "
		if !r.Seen {
			mark = "* "
		}
		if r.Flagged {
			mark += "[flagged] "
		}
		if r.HasAttachments {
			mark += "[att] "
		}
		a.printf("%s%s  %s\n   %s\n   id %s\n", mark, shortDate(r.Date), r.From, r.Subject, r.ID)
	}
}

func mailCmd(a *App) *cobra.Command {
	mail := &cobra.Command{Use: "mail", Short: "kMail: read, organise, draft and send"}
	mail.AddCommand(
		need(policy.Read, mailboxesCmd(a)), need(policy.Read, foldersCmd(a)), need(policy.Read, listCmd(a)),
		need(policy.Read, searchCmd(a)), need(policy.Read, readCmd(a)), need(policy.Read, attachmentCmd(a)),
		need(policy.Read, draftsCmd(a)), draftCmd(a),
		need(policy.Organize, moveCmd(a)),
		need(policy.Organize, roleMoveCmd(a, "archive", "ARCHIVE", "Move messages to Archives")),
		need(policy.Organize, roleMoveCmd(a, "trash", "TRASH", "Move messages to Trash (they can be restored)")),
		need(policy.Organize, markCmd(a)), need(policy.Organize, flagCmd(a)),
		need(policy.Send, sendCmd(a)),
		need(policy.Full, mailDeleteCmd(a)), need(policy.Full, mailEmptyCmd(a)),
	)
	return mail
}

func mailboxesCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "mailboxes", Short: "Mailboxes the token can use", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			boxes, err := c.Mailboxes()
			if err != nil {
				return err
			}
			return a.emit(boxes, func() {
				for _, b := range boxes {
					primary := ""
					if b.IsPrimary {
						primary = "(primary)"
					}
					a.printf("%-35s %s\n", b.Email, primary)
				}
			})
		},
	}
}

func foldersCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "folders", Short: "Folders with unread and total counts", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			all, err := c.Folders()
			if err != nil {
				return err
			}
			var folders []api.Folder
			for _, f := range all {
				if !strings.HasPrefix(f.Path, ".ik") {
					folders = append(folders, f)
				}
			}
			return a.emit(folders, func() {
				for _, f := range folders {
					a.printf("%-24s %-15s %4d unread / %6d\n", f.Path, f.Role, f.Unread, f.Total)
				}
			})
		},
	}
}

func listCmd(a *App) *cobra.Command {
	var folder string
	var o api.ListOptions
	cmd := &cobra.Command{
		Use: "list", Short: "Messages in a folder, newest first", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if o.Unread && o.Flagged {
				return errors.New("choose --unread or --flagged, not both (the API takes one filter)")
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			f, err := c.Folder(folder)
			if err != nil {
				return err
			}
			msgs, err := c.Messages(f.ID, o)
			if err != nil {
				return err
			}
			rows := rowsOf(msgs)
			return a.emit(rows, func() { a.printMessages(rows) })
		},
	}
	cmd.Flags().StringVar(&folder, "folder", "INBOX", "name, path, role or id")
	cmd.Flags().IntVar(&o.Limit, "limit", 20, "how many")
	cmd.Flags().IntVar(&o.Offset, "offset", 0, "skip this many")
	cmd.Flags().BoolVar(&o.Unread, "unread", false, "only unread")
	cmd.Flags().BoolVar(&o.Flagged, "flagged", false, "only flagged")
	return cmd
}

func rowsOf(msgs []api.Message) []msgRow {
	rows := []msgRow{}
	for _, m := range msgs {
		rows = append(rows, toRow(m))
	}
	return rows
}

func searchCmd(a *App) *cobra.Command {
	var folder string
	var o api.ListOptions
	cmd := &cobra.Command{
		Use: "search [TEXT]", Short: "Search one folder, or all of them", Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 1 {
				o.Text = args[0]
			}
			if o.Text == "" && o.From == "" && o.To == "" && o.Subject == "" && o.Since == "" && o.Before == "" {
				return errors.New("give a search text or at least one of --from --to --subject --since --before")
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			if folder == "" {
				folder, o.Everywhere = "INBOX", true
			}
			f, err := c.Folder(folder)
			if err != nil {
				return err
			}
			msgs, err := c.Messages(f.ID, o)
			if err != nil {
				return err
			}
			rows := rowsOf(msgs)
			return a.emit(rows, func() { a.printMessages(rows) })
		},
	}
	cmd.Flags().StringVar(&o.From, "from", "", "sender contains")
	cmd.Flags().StringVar(&o.To, "to", "", "recipient contains")
	cmd.Flags().StringVar(&o.Subject, "subject", "", "subject contains")
	cmd.Flags().StringVar(&o.Since, "since", "", "on or after YYYY-MM-DD")
	cmd.Flags().StringVar(&o.Before, "before", "", "before YYYY-MM-DD")
	cmd.Flags().StringVar(&folder, "folder", "", "only this folder (default: every folder)")
	cmd.Flags().IntVar(&o.Limit, "limit", 20, "how many")
	cmd.Flags().IntVar(&o.Offset, "offset", 0, "skip this many")
	return cmd
}

func readCmd(a *App) *cobra.Command {
	var rawHTML, headers bool
	cmd := &cobra.Command{
		Use: "read ID", Short: "One message, body as text", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			m, err := c.ReadMessage(args[0])
			if err != nil {
				return err
			}
			body, isHTML := m.BodyText()
			if isHTML && !rawHTML {
				body = HTMLToText(body)
			}
			type att struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				MimeType string `json:"mime_type"`
				Size     int64  `json:"size"`
			}
			atts := []att{}
			for _, x := range m.Attachments {
				atts = append(atts, att{x.ID(), x.Name, x.MimeType, x.Size})
			}
			out := map[string]any{"id": m.UID, "msg_id": m.MsgID, "date": m.Date, "from": people(m.From),
				"to": people(m.To), "cc": people(m.Cc), "reply_to": people(m.ReplyTo), "subject": m.Subject,
				"folder": m.Folder, "seen": m.Seen, "flagged": m.Flagged, "attachments": atts, "body": body}
			if headers {
				out["headers"] = m.Headers
			}
			return a.emit(out, func() {
				for _, kv := range [][2]string{{"date", "Date"}, {"from", "From"}, {"to", "To"}, {"cc", "Cc"},
					{"reply_to", "Reply-To"}, {"subject", "Subject"}, {"folder", "Folder"}, {"id", "ID"}} {
					if v, _ := out[kv[0]].(string); v != "" {
						a.printf("%-9s %s\n", kv[1], v)
					}
				}
				for _, x := range atts {
					a.printf("%-9s %s (%s, %s)  id %s\n", "Attach", x.Name, humanSize(x.Size), x.MimeType, x.ID)
				}
				if headers {
					for k, v := range m.Headers {
						a.printf("  %s: %s\n", k, fmt.Sprint(v))
					}
				}
				a.printText("\n" + strings.TrimSpace(body))
			})
		},
	}
	cmd.Flags().BoolVar(&rawHTML, "html", false, "raw HTML body")
	cmd.Flags().BoolVar(&headers, "headers", false, "include all headers")
	return cmd
}

func attachmentCmd(a *App) *cobra.Command {
	var output string
	var force bool
	cmd := &cobra.Command{
		Use: "attachment ID ATTACHMENT_ID", Short: "Download an attachment (never replaces a file unless --force)",
		Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			dir, target := ".", ""
			if info, err := os.Stat(output); output != "" && err == nil && info.IsDir() {
				dir = output
			} else if output != "" {
				dir, target = filepath.Dir(output), output
			}
			tmp, err := os.CreateTemp(dir, ".ksuite-*.part")
			if err != nil {
				return err
			}
			defer os.Remove(tmp.Name())
			name, err := c.DownloadAttachment(args[0], args[1], tmp)
			if cerr := tmp.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			if target == "" {
				target = filepath.Join(dir, localName(name))
			}
			if err := placeDownload(tmp.Name(), target, force); err != nil {
				return err
			}
			return a.savedReport(target)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "file or directory")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing file")
	return cmd
}

func (a *App) savedReport(path string) error {
	abs, _ := filepath.Abs(path)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	return a.emit(map[string]any{"saved": abs, "size": info.Size()}, func() {
		a.printf("saved %s (%s)\n", abs, humanSize(info.Size()))
	})
}

func moveCmd(a *App) *cobra.Command {
	var to string
	cmd := &cobra.Command{
		Use: "move ID...", Short: "Move messages to a folder", Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, ids []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			f, err := c.Folder(to)
			if err != nil {
				return err
			}
			if err := c.MoveMessages(ids, f.ID); err != nil {
				return err
			}
			return a.emit(map[string]any{"moved": ids, "to": f.Path}, func() { a.printf("moved %d to %s\n", len(ids), f.Path) })
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "folder name, path, role or id")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func roleMoveCmd(a *App, name, role, short string) *cobra.Command {
	return &cobra.Command{
		Use: name + " ID...", Short: short, Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, ids []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			f, err := c.MoveToRole(ids, role)
			if err != nil {
				return err
			}
			return a.emit(map[string]any{"moved": ids, "to": f.Path}, func() { a.printf("moved %d to %s\n", len(ids), f.Path) })
		},
	}
}

func markCmd(a *App) *cobra.Command {
	var unread bool
	cmd := &cobra.Command{
		Use: "mark ID...", Short: "Mark messages read (or --unread)", Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, ids []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			if err := c.MarkSeen(ids, !unread); err != nil {
				return err
			}
			state := map[bool]string{false: "read", true: "unread"}[unread]
			return a.emit(map[string]any{"ids": ids, "seen": !unread}, func() { a.printf("marked %d %s\n", len(ids), state) })
		},
	}
	cmd.Flags().BoolVar(&unread, "unread", false, "mark unread instead")
	return cmd
}

func flagCmd(a *App) *cobra.Command {
	var off bool
	cmd := &cobra.Command{
		Use: "flag ID...", Short: "Flag messages (or --off)", Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, ids []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			if err := c.Flag(ids, !off); err != nil {
				return err
			}
			state := map[bool]string{false: "flagged", true: "unflagged"}[off]
			return a.emit(map[string]any{"ids": ids, "flagged": !off}, func() { a.printf("%s %d\n", state, len(ids)) })
		},
	}
	cmd.Flags().BoolVar(&off, "off", false, "remove the flag")
	return cmd
}

// --- drafts -----------------------------------------------------------------

type draftView struct {
	Draft       string   `json:"draft"`
	To          string   `json:"to"`
	Cc          string   `json:"cc,omitempty"`
	Bcc         string   `json:"bcc,omitempty"`
	Subject     string   `json:"subject"`
	InReplyTo   string   `json:"in_reply_to,omitempty"`
	Attachments []string `json:"attachments"`
	Encrypted   bool     `json:"encrypted,omitempty"`
	Body        string   `json:"body"`
}

func viewOf(d *api.Draft) draftView {
	v := draftView{Draft: d.UUID, To: people(d.To), Cc: people(d.Cc), Bcc: people(d.Bcc), Subject: d.Subject,
		Body: HTMLToText(d.Body), Attachments: []string{}, Encrypted: d.Encrypted}
	if d.InReplyTo != nil {
		v.InReplyTo = *d.InReplyTo
	}
	for _, x := range d.Attachments {
		v.Attachments = append(v.Attachments, x.Name)
	}
	return v
}

func (a *App) showDraft(d *api.Draft) error {
	v := viewOf(d)
	return a.emit(v, func() {
		for _, kv := range [][2]string{{"Draft", v.Draft}, {"To", v.To}, {"Cc", v.Cc}, {"Bcc", v.Bcc},
			{"Subject", v.Subject}, {"In-Reply-To", v.InReplyTo}} {
			if kv[1] != "" {
				a.printf("%-12s %s\n", kv[0], kv[1])
			}
		}
		for _, name := range v.Attachments {
			a.printf("%-12s %s\n", "Attachment", name)
		}
		if v.Encrypted {
			a.printf("%-12s %s\n", "Encrypted", "yes")
		}
		a.printText("\n" + v.Body)
	})
}

func draftsCmd(a *App) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use: "drafts", Short: "List drafts", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			msgs, err := c.Drafts(limit)
			if err != nil {
				return err
			}
			rows := []msgRow{}
			for _, m := range msgs {
				r := toRow(m)
				r.Draft = api.DraftUUID(m)
				rows = append(rows, r)
			}
			return a.emit(rows, func() {
				if len(rows) == 0 {
					a.printf("(no drafts)\n")
				}
				for _, r := range rows {
					to := r.To
					if to == "" {
						to = "-"
					}
					a.printf("%s  to %s\n   %s\n   draft %s\n", shortDate(r.Date), to, r.Subject, r.Draft)
				}
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 50, "how many")
	return cmd
}

type draftFlags struct {
	to, cc, bcc, subject, body, bodyFile, replyTo string
	html                                          bool
	attach                                        []string
}

func (f *draftFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.to, "to", "", "comma-separated; 'Name <a@b.ch>' allowed")
	cmd.Flags().StringVar(&f.cc, "cc", "", "comma-separated")
	cmd.Flags().StringVar(&f.bcc, "bcc", "", "comma-separated")
	cmd.Flags().StringVar(&f.subject, "subject", "", "subject")
	cmd.Flags().StringVar(&f.body, "body", "", "plain text (or --body-file, or stdin)")
	cmd.Flags().StringVar(&f.bodyFile, "body-file", "", "read the text from a file")
	cmd.Flags().BoolVar(&f.html, "html", false, "the body is already HTML")
	cmd.Flags().StringArrayVar(&f.attach, "attach", nil, "file to attach (repeatable)")
	cmd.Flags().StringVar(&f.replyTo, "reply-to", "", "message ID this draft replies to (threading, recipient, subject)")
}

// apply copies the flags that were given onto d.
func (a *App) applyDraftFlags(cmd *cobra.Command, c *api.Client, f *draftFlags, d *api.Draft, isNew bool) error {
	changed := cmd.Flags().Changed
	if f.replyTo != "" {
		if err := c.ReplyTo(d, f.replyTo, isNew && !changed("to"), isNew && !changed("subject")); err != nil {
			return err
		}
	}
	for _, field := range []struct {
		flag  string
		value string
		dest  *[]api.Recipient
	}{{"to", f.to, &d.To}, {"cc", f.cc, &d.Cc}, {"bcc", f.bcc, &d.Bcc}} {
		if changed(field.flag) {
			rs, err := api.ParseRecipients(field.value)
			if err != nil {
				return err
			}
			*field.dest = rs
		}
	}
	if changed("subject") {
		d.Subject = f.subject
	}
	body, have, err := a.readBody(cmd, f, isNew)
	if err != nil {
		return err
	}
	if have {
		if !f.html {
			body = TextToHTML(body)
		}
		d.Body, d.MimeType = body, "text/html"
	}
	for _, path := range f.attach {
		if err := c.AttachFile(d, path); err != nil {
			return err
		}
	}
	if isNew && len(d.To) == 0 {
		return errors.New("a new draft needs --to (or --reply-to)")
	}
	return nil
}

func (a *App) readBody(cmd *cobra.Command, f *draftFlags, required bool) (string, bool, error) {
	switch {
	case cmd.Flags().Changed("body"):
		return f.body, true, nil
	case f.bodyFile != "":
		data, err := os.ReadFile(f.bodyFile)
		return string(data), err == nil, err
	case required && !a.IsTTY():
		data, err := io.ReadAll(a.In)
		return string(data), err == nil, err
	case required:
		return "", false, errors.New("give the text with --body, --body-file or on stdin")
	}
	return "", false, nil
}

func draftCmd(a *App) *cobra.Command {
	draft := &cobra.Command{Use: "draft", Short: "Create, show, edit or delete a draft"}
	var nf, ef draftFlags
	newCmd := &cobra.Command{
		Use: "new", Short: "Create a draft", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			d := &api.Draft{}
			if err := a.applyDraftFlags(cmd, c, &nf, d, true); err != nil {
				return err
			}
			saved, err := c.SaveDraft(d)
			if err != nil {
				return err
			}
			return a.showDraft(saved)
		},
	}
	nf.register(newCmd)
	editCmd := &cobra.Command{
		Use: "edit DRAFT", Short: "Change a draft (only the flags given)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			d, err := c.Draft(args[0])
			if err != nil {
				return err
			}
			if err := a.applyDraftFlags(cmd, c, &ef, d, false); err != nil {
				return err
			}
			saved, err := c.SaveDraft(d)
			if err != nil {
				return err
			}
			return a.showDraft(saved)
		},
	}
	ef.register(editCmd)
	showCmd := &cobra.Command{
		Use: "show DRAFT", Short: "Print a draft", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			d, err := c.Draft(args[0])
			if err != nil {
				return err
			}
			return a.showDraft(d)
		},
	}
	deleteCmd := &cobra.Command{
		Use: "delete DRAFT", Short: "Delete a draft", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			d, err := c.Draft(args[0])
			if err != nil {
				return err
			}
			if err := c.DeleteDraft(d.UUID); err != nil {
				return err
			}
			return a.emit(map[string]string{"deleted_draft": d.UUID}, func() { a.printf("deleted draft %s\n", d.UUID) })
		},
	}
	draft.AddCommand(need(policy.Draft, newCmd), need(policy.Draft, editCmd), need(policy.Read, showCmd),
		need(policy.Draft, deleteCmd))
	return draft
}

func sendCmd(a *App) *cobra.Command {
	var yes bool
	var df draftFlags
	cmd := &cobra.Command{
		Use:   "send DRAFT | send --to ... --subject ... --body ...",
		Short: "Send an existing draft (or, at level full, a new message)",
		Long: `Send an existing draft: whatever goes out was a draft someone could read first.
With --to/--subject/--body (and the other draft flags) and no DRAFT it composes and sends
in one step, which needs level full. On a terminal it asks for confirmation unless --yes.
[policy] send_to, if set, limits the recipients.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			direct := len(args) == 0
			if direct {
				if !anyChanged(cmd, draftFlagNames) {
					return errors.New("give the DRAFT to send (see mail drafts), or --to, --subject and --body to send a new message")
				}
				if err := a.require(policy.Full, "mail send without a draft"); err != nil {
					return err
				}
			} else if anyChanged(cmd, draftFlagNames) {
				return errors.New("to change the draft, run mail draft edit first; send takes the DRAFT alone")
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var d *api.Draft
			if direct {
				d = &api.Draft{}
				if err := a.applyDraftFlags(cmd, c, &df, d, true); err != nil {
					return err
				}
			} else if d, err = c.Draft(args[0]); err != nil {
				return err
			}
			var addresses []string
			for _, r := range slices.Concat(d.To, d.Cc, d.Bcc) {
				addresses = append(addresses, r.Email)
			}
			if err := a.Settings.Policy.CheckRecipients("`mail send`", addresses); err != nil {
				return err
			}
			v := viewOf(d)
			line := fmt.Sprintf("sending %q to %s", v.Subject, v.To)
			if v.Cc != "" {
				line += ", cc " + v.Cc
			}
			if v.Bcc != "" {
				line += ", bcc " + v.Bcc
			}
			if v.Encrypted {
				line += " (encrypted)"
			}
			a.note("%s", line)
			if err := a.confirm("Send it?", yes); err != nil {
				return err
			}
			if direct {
				if d, err = c.SaveDraft(d); err != nil {
					return err
				}
				v.Draft = d.UUID
			}
			if err := c.SendDraft(d); err != nil {
				return err
			}
			return a.emit(map[string]any{"sent": v}, func() { a.printf("sent %q to %s\n", v.Subject, v.To) })
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask on a terminal")
	df.register(cmd)
	return cmd
}

var draftFlagNames = []string{"to", "cc", "bcc", "subject", "body", "body-file", "html", "attach", "reply-to"}

func anyChanged(cmd *cobra.Command, names []string) bool {
	for _, n := range names {
		if cmd.Flags().Changed(n) {
			return true
		}
	}
	return false
}

func mailDeleteCmd(a *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "delete ID...", Short: "Delete messages permanently (level full; use trash to keep them restorable)",
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, ids []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("Permanently delete %d message(s)? This cannot be undone.", len(ids)), yes); err != nil {
				return err
			}
			if err := c.DeleteMessages(ids); err != nil {
				return err
			}
			return a.emit(map[string]any{"deleted": ids}, func() { a.printf("permanently deleted %d message(s)\n", len(ids)) })
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask on a terminal")
	return cmd
}

func mailEmptyCmd(a *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "empty [Trash|Spam]",
		Short: "Permanently delete every message in the Trash (or Spam) folder (level full)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			ref := "TRASH"
			if len(args) == 1 {
				ref = args[0]
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			f, err := c.Folder(ref)
			if err != nil {
				return err
			}
			if !slices.Contains(api.EmptiableRoles, f.Role) {
				return fmt.Errorf("only the Trash and Spam folders can be emptied, not %q", f.Path)
			}
			if err := a.confirm(fmt.Sprintf("Permanently delete the %d message(s) in %s? This cannot be undone.", f.Total, f.Path), yes); err != nil {
				return err
			}
			n, err := c.EmptyFolder(f)
			if err != nil {
				return fmt.Errorf("%w (%d deleted before the error)", err, n)
			}
			return a.emit(map[string]any{"emptied": f.Path, "deleted": n}, func() {
				a.printf("permanently deleted %d message(s) from %s\n", n, f.Path)
			})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask on a terminal")
	return cmd
}
