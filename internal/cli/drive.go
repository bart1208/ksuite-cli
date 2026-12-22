package cli

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bart1208/ksuite-cli/internal/api"
	"github.com/bart1208/ksuite-cli/internal/policy"
)

type fileRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Size     *int64 `json:"size,omitempty"`
	Path     string `json:"path,omitempty"`
	ParentID int64  `json:"parent_id"`
	Modified string `json:"modified,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

func (a *App) location() *time.Location {
	if a.Settings != nil && a.Settings.Timezone != "" {
		if loc, err := time.LoadLocation(a.Settings.Timezone); err == nil {
			return loc
		}
		a.note("ksuite: unknown timezone %q, using local time", a.Settings.Timezone)
	}
	return time.Local
}

func (a *App) fileRowOf(f *api.File) fileRow {
	r := fileRow{ID: f.ID, Name: f.Name, Type: f.Type, Size: f.Size, Path: f.Path, ParentID: f.ParentID, MimeType: f.MimeType}
	if f.LastModifiedAt > 0 {
		r.Modified = time.Unix(f.LastModifiedAt, 0).In(a.location()).Format("2006-01-02 15:04")
	}
	return r
}

func (a *App) printFiles(rows []fileRow) {
	if len(rows) == 0 {
		a.printf("(empty)\n")
	}
	for _, r := range rows {
		kind, size := "-", ""
		if r.Type == "dir" {
			kind = "d"
		} else if r.Size != nil {
			size = humanSize(*r.Size)
		}
		a.printf("%s %-40s %9s  %-16s  id %d\n", kind, r.Name, size, r.Modified, r.ID)
	}
}

func displayPath(r fileRow) string {
	if r.Path != "" {
		return r.Path
	}
	return r.Name
}

func driveCmd(a *App) *cobra.Command {
	drive := &cobra.Command{
		Use:   "drive",
		Short: "kDrive: files and folders",
		Long: `kDrive files and folders. PATH starts at the kDrive root ("Private/Taxes/2026.pdf");
every command also takes the numeric id printed by ls. trash moves to the kDrive trash;
permanent deletion (delete, empty-trash) and share links need level full.`,
	}
	drive.AddCommand(
		need(policy.Read, lsCmd(a)), need(policy.Read, infoCmd(a)), need(policy.Read, driveSearchCmd(a)),
		need(policy.Read, getCmd(a)), need(policy.Read, trashedCmd(a)),
		need(policy.Organize, putCmd(a)), need(policy.Organize, mkdirCmd(a)), need(policy.Organize, mvCmd(a)),
		need(policy.Organize, renameCmd(a)), need(policy.Organize, driveTrashCmd(a)), need(policy.Organize, restoreCmd(a)),
		need(policy.Organize, unshareCmd(a)),
		need(policy.Full, driveDeleteCmd(a)), need(policy.Full, emptyTrashCmd(a)), need(policy.Full, shareCmd(a)),
	)
	return drive
}

func (a *App) resolve(ref string) (*api.Client, *api.File, error) {
	c, err := a.Client()
	if err != nil {
		return nil, nil, err
	}
	f, err := c.Resolve(ref)
	return c, f, err
}

func lsCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "ls [PATH|ID]", Short: "List a folder (default: the root)", Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			ref := strconv.Itoa(api.RootID)
			if len(args) == 1 {
				ref = args[0]
			}
			c, f, err := a.resolve(ref)
			if err != nil {
				return err
			}
			files := []api.File{*f}
			if f.IsDir() {
				if files, err = c.Children(f.ID); err != nil {
					return err
				}
			}
			rows := []fileRow{}
			for i := range files {
				rows = append(rows, a.fileRowOf(&files[i]))
			}
			sort.SliceStable(rows, func(i, j int) bool {
				if (rows[i].Type == "dir") != (rows[j].Type == "dir") {
					return rows[i].Type == "dir"
				}
				return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name)
			})
			return a.emit(rows, func() { a.printFiles(rows) })
		},
	}
}

func infoCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "info PATH|ID", Short: "Details of a file or folder", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			_, f, err := a.resolve(args[0])
			if err != nil {
				return err
			}
			r := a.fileRowOf(f)
			return a.emit(r, func() {
				a.printf("%-10s %d\n%-10s %s\n%-10s %s\n%-10s %s\n", "id", r.ID, "name", r.Name, "type", r.Type, "path", r.Path)
				if r.Size != nil {
					a.printf("%-10s %s\n", "size", humanSize(*r.Size))
				}
				a.printf("%-10s %s\n", "modified", r.Modified)
				if r.MimeType != "" {
					a.printf("%-10s %s\n", "mime_type", r.MimeType)
				}
			})
		},
	}
}

func driveSearchCmd(a *App) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use: "search TEXT", Short: "Search files by name", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			files, err := c.Search(args[0], limit)
			if err != nil {
				return err
			}
			rows := []fileRow{}
			for i := range files {
				rows = append(rows, a.fileRowOf(&files[i]))
			}
			return a.emit(rows, func() {
				if len(rows) == 0 {
					a.printf("(nothing found)\n")
				}
				for _, r := range rows {
					kind := "-"
					if r.Type == "dir" {
						kind = "d"
					}
					a.printf("%s %s  id %d\n", kind, displayPath(r), r.ID)
				}
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "how many")
	return cmd
}

func getCmd(a *App) *cobra.Command {
	var output string
	var force bool
	cmd := &cobra.Command{
		Use: "get PATH|ID", Short: "Download a file (never replaces a file unless --force)", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, f, err := a.resolve(args[0])
			if err != nil {
				return err
			}
			if f.IsDir() {
				return errors.New("that is a folder: download files one by one, or use rclone (WebDAV) for bulk copies")
			}
			target := output
			if target == "" {
				target = localName(f.Name)
			} else if info, err := os.Stat(target); err == nil && info.IsDir() {
				target = filepath.Join(target, localName(f.Name))
			}
			tmp, err := os.CreateTemp(filepath.Dir(target), ".ksuite-*.part")
			if err != nil {
				return err
			}
			defer os.Remove(tmp.Name())
			err = c.Download(f, tmp)
			if cerr := tmp.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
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

func putCmd(a *App) *cobra.Command {
	var name string
	var replace bool
	cmd := &cobra.Command{
		Use: "put LOCAL_FILE [DIR]", Short: "Upload a file (default folder: the root)", Args: cobra.RangeArgs(1, 2),
		RunE: func(_ *cobra.Command, args []string) error {
			fh, err := os.Open(args[0])
			if err != nil {
				return err
			}
			defer fh.Close()
			info, err := fh.Stat()
			if err != nil {
				return err
			}
			if info.IsDir() {
				return errors.New(args[0] + " is a directory: upload files one by one, or use rclone for bulk copies")
			}
			dir := strconv.Itoa(api.RootID)
			if len(args) == 2 {
				dir = args[1]
			}
			c, d, err := a.resolve(dir)
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return errors.New(dir + " is not a folder")
			}
			if name == "" {
				name = filepath.Base(args[0])
			}
			if err := a.checkNotPublic(c, d, "drive put"); err != nil {
				return err
			}
			if replace {
				if err := a.checkReplaced(c, d, name); err != nil {
					return err
				}
			}
			f, err := c.Upload(d.ID, name, fh, info.Size(), replace)
			if err != nil {
				return err
			}
			r := a.fileRowOf(f)
			return a.emit(r, func() { a.printf("uploaded %s (%s)  id %d\n", displayPath(r), humanSize(info.Size()), r.ID) })
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name on kDrive (default: the local name)")
	cmd.Flags().BoolVar(&replace, "replace", false, "store a new version of a same-named file instead of failing")
	return cmd
}

// checkNotPublic refuses, below level full, to put something in a folder that a share link opens
// to anyone: that publishes it, which is what drive share needs level full for.
func (a *App) checkNotPublic(c *api.Client, dir *api.File, action string) error {
	if a.Settings.Policy.Level >= policy.Full {
		return nil
	}
	shared, err := c.PublicFolder(dir)
	if err != nil {
		return fmt.Errorf("cannot tell whether %s is public, nothing was changed: %w", dir.Name, err)
	}
	if shared == nil {
		return nil
	}
	return a.require(policy.Full, fmt.Sprintf("%s into %s, public through the share link of %s,", action, dir.Name, shared.Name))
}

// checkReplaced does the same for a new version of a file that has a share link of its own.
func (a *App) checkReplaced(c *api.Client, dir *api.File, name string) error {
	if a.Settings.Policy.Level >= policy.Full {
		return nil
	}
	files, err := c.Children(dir.ID)
	if err != nil {
		return err
	}
	for i := range files {
		if files[i].IsDir() || !strings.EqualFold(files[i].Name, name) {
			continue
		}
		link, err := c.Link(&files[i])
		if err != nil {
			return fmt.Errorf("cannot tell whether %s is public, nothing was changed: %w", files[i].Name, err)
		}
		if link.Public() {
			return a.require(policy.Full, "drive put --replace of "+files[i].Name+", which has a share link,")
		}
	}
	return nil
}

func mkdirCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "mkdir PATH", Short: "Create a folder", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			clean := strings.Trim(args[0], "/")
			parent, name := path.Split(clean)
			if name == "" {
				return errors.New("give the folder path, e.g. Private/Taxes")
			}
			if parent == "" {
				parent = strconv.Itoa(api.RootID)
			}
			c, p, err := a.resolve(parent)
			if err != nil {
				return err
			}
			f, err := c.Mkdir(p.ID, name)
			if err != nil {
				return err
			}
			r := a.fileRowOf(f)
			return a.emit(r, func() { a.printf("created %s  id %d\n", displayPath(r), r.ID) })
		},
	}
}

func mvCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "mv PATH|ID DIR", Short: "Move a file or folder into a folder", Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			c, f, err := a.resolve(args[0])
			if err != nil {
				return err
			}
			d, err := c.Resolve(args[1])
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return errors.New(args[1] + " is not a folder")
			}
			if err := a.checkNotPublic(c, d, "drive mv"); err != nil {
				return err
			}
			if err := c.Move(f, d.ID); err != nil {
				return err
			}
			return a.reportFile(c, f.ID, "moved to")
		},
	}
}

func (a *App) reportFile(c *api.Client, id int64, verb string) error {
	f, err := c.File(id)
	if err != nil {
		return err
	}
	r := a.fileRowOf(f)
	return a.emit(r, func() { a.printf("%s %s\n", verb, displayPath(r)) })
}

func renameCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "rename PATH|ID NAME", Short: "Rename a file or folder", Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			c, f, err := a.resolve(args[0])
			if err != nil {
				return err
			}
			if err := c.Rename(f, args[1]); err != nil {
				return err
			}
			return a.reportFile(c, f.ID, "renamed to")
		},
	}
}

func driveTrashCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "trash PATH|ID", Short: "Move to the kDrive trash (top-level folders need level full)", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, f, err := a.resolve(args[0])
			if err != nil {
				return err
			}
			topLevel := f.ParentID == api.RootID && f.ID != api.RootID
			if topLevel {
				if err := a.require(policy.Full, "drive trash of the top-level folder "+f.Name); err != nil {
					return err
				}
			}
			if err := c.Trash(f, topLevel); err != nil {
				return err
			}
			r := a.fileRowOf(f)
			return a.emit(r, func() {
				a.printf("moved %s to the kDrive trash (restore: ksuite drive restore %d)\n", displayPath(r), r.ID)
			})
		},
	}
}

func trashedCmd(a *App) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use: "trashed", Short: "List the kDrive trash", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			files, err := c.Trashed(limit)
			if err != nil {
				return err
			}
			rows := []fileRow{}
			for i := range files {
				rows = append(rows, a.fileRowOf(&files[i]))
			}
			return a.emit(rows, func() { a.printFiles(rows) })
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 200, "how many")
	return cmd
}

func restoreCmd(a *App) *cobra.Command {
	var to string
	cmd := &cobra.Command{
		Use: "restore ID", Short: "Restore from the kDrive trash", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return errors.New("restore takes the numeric id printed by trash or trashed")
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			var dest int64
			if to != "" {
				d, err := c.Resolve(to)
				if err != nil {
					return err
				}
				if err := a.checkNotPublic(c, d, "drive restore"); err != nil {
					return err
				}
				dest = d.ID
			}
			if err := c.Restore(id, dest); err != nil {
				return err
			}
			return a.reportFile(c, id, "restored")
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "destination folder (default: where it was)")
	return cmd
}

func driveDeleteCmd(a *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete ID...",
		Short: "Permanently delete items that are in the kDrive trash (level full)",
		Long: `Permanently delete items that are already in the kDrive trash (ids from trash or
trashed). Move them there first with trash. This cannot be undone.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			ids := make([]int64, 0, len(args))
			for _, arg := range args {
				id, err := strconv.ParseInt(arg, 10, 64)
				if err != nil {
					return fmt.Errorf("%q: delete takes the numeric ids printed by trashed", arg)
				}
				ids = append(ids, id)
			}
			c, err := a.Client()
			if err != nil {
				return err
			}
			// Check locally that every id is in the trash, so a wrong id can never reach a
			// file that is still in use, whatever the API would do with it.
			trashed, err := c.Trashed(1000)
			if err != nil {
				return err
			}
			names := map[int64]string{}
			for _, f := range trashed {
				names[f.ID] = f.Name
			}
			for _, id := range ids {
				if _, ok := names[id]; !ok {
					return fmt.Errorf("%d is not in the kDrive trash (see drive trashed): move it there with drive trash first", id)
				}
			}
			if err := a.confirm(fmt.Sprintf("Permanently delete %d item(s) from the kDrive trash? This cannot be undone.", len(ids)), yes); err != nil {
				return err
			}
			for i, id := range ids {
				if err := c.DeleteFromTrash(id); err != nil {
					return fmt.Errorf("%w (%d of %d deleted before the error)", err, i, len(ids))
				}
			}
			return a.emit(map[string]any{"deleted": ids}, func() { a.printf("permanently deleted %d item(s)\n", len(ids)) })
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask on a terminal")
	return cmd
}

func emptyTrashCmd(a *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "empty-trash", Short: "Permanently delete everything in the kDrive trash (level full)", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			files, err := c.Trashed(1000)
			if err != nil {
				return err
			}
			if len(files) == 0 {
				return a.emit(map[string]any{"deleted": 0}, func() { a.printf("the kDrive trash is already empty\n") })
			}
			count := fmt.Sprint(len(files))
			if len(files) == 1000 {
				count = "1000+"
			}
			if err := a.confirm("Permanently delete the "+count+" item(s) in the kDrive trash? This cannot be undone.", yes); err != nil {
				return err
			}
			if err := c.EmptyTrash(); err != nil {
				return err
			}
			return a.emit(map[string]any{"deleted": count}, func() { a.printf("emptied the kDrive trash (%s item(s))\n", count) })
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask on a terminal")
	return cmd
}

func shareCmd(a *App) *cobra.Command {
	var password, expires string
	var yes bool
	cmd := &cobra.Command{
		Use:   "share PATH|ID",
		Short: "Create a share link: anyone with the URL can open it (level full)",
		Long: `Create a share link for a file or folder and print its URL. Anyone with the URL can
open and download it, unless --password is given. Remove it with unshare.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			var o api.LinkOptions
			o.Password = password
			if expires != "" {
				day, err := time.ParseInLocation("2006-01-02", expires, a.location())
				if err != nil {
					return errors.New("--expires takes a date, YYYY-MM-DD")
				}
				if !day.After(a.Now()) {
					return errors.New("--expires must be in the future")
				}
				o.ValidUntil = day.AddDate(0, 0, 1).Unix() // valid through that whole day
			}
			c, f, err := a.resolve(args[0])
			if err != nil {
				return err
			}
			if existing, err := c.Link(f); err != nil {
				return err
			} else if existing != nil && existing.URL != "" {
				return fmt.Errorf("%s already has a share link: %s (remove it with drive unshare to make a new one)", f.Name, existing.URL)
			}
			question := fmt.Sprintf("Make %s available to anyone with the link?", f.Name)
			if err := a.confirm(question, yes); err != nil {
				return err
			}
			link, err := c.CreateLink(f, o)
			if err != nil {
				return err
			}
			if link.URL == "" { // some API versions answer without the link: read it back
				if link, err = c.Link(f); err != nil || link == nil {
					return fmt.Errorf("the link was created but cannot be read back: %v", err)
				}
			}
			out := map[string]any{"file": f.Name, "id": f.ID, "url": link.URL, "password": o.Password != ""}
			if o.ValidUntil > 0 {
				out["expires"] = expires
			}
			return a.emit(out, func() {
				a.printf("%s\n", link.URL)
				a.note("anyone with this link can open %s; remove it with: ksuite drive unshare %d", f.Name, f.ID)
			})
		},
	}
	cmd.Flags().StringVar(&password, "password", "", "require this password to open the link (paid kSuite plans)")
	cmd.Flags().StringVar(&expires, "expires", "", "last day the link works, YYYY-MM-DD (paid kSuite plans)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask on a terminal")
	return cmd
}

func unshareCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "unshare PATH|ID", Short: "Remove the share link of a file or folder", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, f, err := a.resolve(args[0])
			if err != nil {
				return err
			}
			if err := c.RemoveLink(f); err != nil {
				return err
			}
			return a.emit(map[string]any{"unshared": f.Name, "id": f.ID}, func() { a.printf("removed the share link of %s\n", f.Name) })
		},
	}
}

func contactsCmd(a *App) *cobra.Command {
	return need(policy.Read, &cobra.Command{
		Use: "contacts [TEXT]", Short: "List or search contacts", Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			all, err := c.Contacts()
			if err != nil {
				return err
			}
			type row struct {
				ID     int64    `json:"id"`
				Name   string   `json:"name"`
				Emails []string `json:"emails"`
				Phones []string `json:"phones"`
			}
			rows := []row{}
			for _, x := range all {
				r := row{ID: x.ID, Name: x.Name, Emails: strs(x.Emails), Phones: strs(x.Phones)}
				if r.Name == "" {
					r.Name = strings.TrimSpace(x.Firstname + " " + x.Lastname)
				}
				if len(args) == 0 || matchesAll(strings.ToLower(r.Name+" "+strings.Join(r.Emails, " ")+" "+strings.Join(r.Phones, " ")), args[0]) {
					rows = append(rows, r)
				}
			}
			return a.emit(rows, func() {
				if len(rows) == 0 {
					a.printf("(no contacts)\n")
				}
				for _, r := range rows {
					parts := []string{r.Name}
					if len(r.Emails) > 0 {
						parts = append(parts, strings.Join(r.Emails, ", "))
					}
					if len(r.Phones) > 0 {
						parts = append(parts, strings.Join(r.Phones, ", "))
					}
					a.printf("%s\n", strings.Join(parts, "  "))
				}
			})
		},
	})
}

func strs(v []any) []string {
	out := []string{}
	for _, x := range v {
		if m, ok := x.(map[string]any); ok {
			for _, k := range []string{"value", "email", "number"} {
				if s, ok := m[k].(string); ok {
					out = append(out, s)
					break
				}
			}
			continue
		}
		out = append(out, fmt.Sprint(x))
	}
	return out
}

func matchesAll(hay, query string) bool {
	for _, w := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}
