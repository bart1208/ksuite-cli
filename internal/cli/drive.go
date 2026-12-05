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
every command also takes the numeric id printed by ls. Deletes go to the kDrive trash.`,
	}
	drive.AddCommand(lsCmd(a), infoCmd(a), driveSearchCmd(a), getCmd(a), putCmd(a), mkdirCmd(a), mvCmd(a), renameCmd(a),
		driveTrashCmd(a), trashedCmd(a), restoreCmd(a))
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
	cmd := &cobra.Command{
		Use: "get PATH|ID", Short: "Download a file", Args: cobra.ExactArgs(1),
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
				target = f.Name
			} else if info, err := os.Stat(target); err == nil && info.IsDir() {
				target = filepath.Join(target, f.Name)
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
			if err := os.Rename(tmp.Name(), target); err != nil {
				return err
			}
			return a.savedReport(target)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "file or directory")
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
		Use: "trash PATH|ID", Short: "Move to the kDrive trash", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, f, err := a.resolve(args[0])
			if err != nil {
				return err
			}
			if err := c.Trash(f); err != nil {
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

func contactsCmd(a *App) *cobra.Command {
	return &cobra.Command{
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
	}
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
