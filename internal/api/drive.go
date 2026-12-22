package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// RootID is the id of the kDrive root folder.
const RootID = 1

// File is a kDrive file or folder.
type File struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Type           string `json:"type"` // "dir" or "file"
	Size           *int64 `json:"size"`
	Path           string `json:"path"`
	ParentID       int64  `json:"parent_id"`
	LastModifiedAt int64  `json:"last_modified_at"`
	MimeType       string `json:"mime_type"`
}

func (f *File) IsDir() bool { return f.Type == "dir" }

// Drive returns the kDrive id: DriveID if set, else the first drive the token sees.
func (c *Client) Drive() (string, error) {
	if c.DriveID == "" {
		var init struct {
			Drives []struct {
				ID int64 `json:"id"`
			} `json:"drives"`
		}
		if err := c.get(c.APIBase+"/2/drive/init", url.Values{"with": {"drives"}}, &init); err != nil {
			return "", err
		}
		if len(init.Drives) == 0 {
			return "", errorf("the token sees no kDrive (does it have the drive scope?)")
		}
		c.DriveID = fmt.Sprint(init.Drives[0].ID)
	}
	return c.DriveID, nil
}

func (c *Client) drv(version int) (string, error) {
	id, err := c.Drive()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%d/drive/%s", c.APIBase, version, id), nil
}

var withPath = url.Values{"with": {"path"}}

// File returns a file by id. kDrive omits the path unless asked with=path.
func (c *Client) File(id int64) (*File, error) {
	base, err := c.drv(3)
	if err != nil {
		return nil, err
	}
	f := &File{}
	if err := c.get(fmt.Sprintf("%s/files/%d", base, id), withPath, f); err != nil {
		return nil, err
	}
	return f, nil
}

// Children lists a folder, following the pagination cursor.
func (c *Client) Children(dirID int64) ([]File, error) {
	base, err := c.drv(3)
	if err != nil {
		return nil, err
	}
	var all []File
	cursor := ""
	for {
		q := url.Values{"limit": {"1000"}, "with": {"path"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page []File
		env, err := c.call(request{method: http.MethodGet, url: fmt.Sprintf("%s/files/%d/files", base, dirID), query: q}, &page)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if !env.HasMore || env.Cursor == "" {
			return all, nil
		}
		cursor = env.Cursor
	}
}

// Resolve finds a file by numeric id or by path from the root ("Private/Taxes/2026.pdf").
func (c *Client) Resolve(ref string) (*File, error) {
	ref = strings.TrimSpace(ref)
	var id int64
	if _, err := fmt.Sscanf(ref, "%d", &id); err == nil && fmt.Sprint(id) == ref {
		return c.File(id)
	}
	cur, err := c.File(RootID)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.Trim(ref, "/"), "/") {
		if part == "" {
			continue
		}
		if !cur.IsDir() {
			return nil, errorf("%q is a file, not a folder", cur.Name)
		}
		kids, err := c.Children(cur.ID)
		if err != nil {
			return nil, err
		}
		var match *File
		for i := range kids {
			if kids[i].Name == part {
				match = &kids[i]
				break
			}
		}
		if match == nil {
			for i := range kids {
				if strings.EqualFold(kids[i].Name, part) {
					match = &kids[i]
					break
				}
			}
		}
		if match == nil {
			var names []string
			for _, k := range kids {
				names = append(names, k.Name)
			}
			where := cur.Path
			if where == "" {
				where = "/"
			}
			listing := strings.Join(names, ", ")
			if listing == "" {
				listing = "(nothing)"
			}
			return nil, errorf("no %q in %s; it contains: %s", part, where, listing)
		}
		cur = match
	}
	return cur, nil
}

// Search finds files by name.
func (c *Client) Search(text string, limit int) ([]File, error) {
	base, err := c.drv(3)
	if err != nil {
		return nil, err
	}
	var files []File
	q := url.Values{"query": {text}, "limit": {fmt.Sprint(limit)}, "with": {"path"}}
	return files, c.get(base+"/files/search", q, &files)
}

// Download writes a file's content to w.
func (c *Client) Download(f *File, w io.Writer) error {
	base, err := c.drv(2)
	if err != nil {
		return err
	}
	_, err = c.download(fmt.Sprintf("%s/files/%d/download", base, f.ID), w)
	return err
}

// Upload stores r (size bytes) as name in dirID. replace stores a new version of a same-named file.
func (c *Client) Upload(dirID int64, name string, r io.Reader, size int64, replace bool) (*File, error) {
	base, err := c.drv(3)
	if err != nil {
		return nil, err
	}
	conflict := "error"
	if replace {
		conflict = "version"
	}
	q := url.Values{"directory_id": {fmt.Sprint(dirID)}, "file_name": {name}, "total_size": {fmt.Sprint(size)},
		"conflict": {conflict}}
	f := &File{}
	_, err = c.call(request{method: http.MethodPost, url: base + "/upload", query: q, body: r, size: size,
		headers: map[string]string{"Content-Type": "application/octet-stream"}}, f)
	return f, err
}

// Mkdir creates a folder in parentID.
func (c *Client) Mkdir(parentID int64, name string) (*File, error) {
	base, err := c.drv(3)
	if err != nil {
		return nil, err
	}
	f := &File{}
	_, err = c.call(request{method: http.MethodPost, url: fmt.Sprintf("%s/files/%d/directory", base, parentID),
		body: map[string]string{"name": name}}, f)
	return f, err
}

// Move moves a file or folder into destID.
func (c *Client) Move(f *File, destID int64) error {
	base, err := c.drv(3)
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodPost, url: fmt.Sprintf("%s/files/%d/move/%d", base, f.ID, destID)}, nil)
	return err
}

// Rename renames a file or folder.
func (c *Client) Rename(f *File, name string) error {
	base, err := c.drv(2)
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodPost, url: fmt.Sprintf("%s/files/%d/rename", base, f.ID),
		body: map[string]string{"name": name}}, nil)
	return err
}

// Trash moves a file or folder to the kDrive trash. Top-level folders are refused:
// they hold everything else and trashing one by mistake is too costly.
// Top-level folders (Private, Common documents) are refused unless allowTopLevel; the root never.
func (c *Client) Trash(f *File, allowTopLevel bool) error {
	if f.ID == RootID {
		return errorf("refusing to trash the kDrive root")
	}
	if f.ParentID == RootID && !allowTopLevel {
		return errorf("refusing to trash the top-level folder %q", f.Name)
	}
	base, err := c.drv(2)
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodDelete, url: fmt.Sprintf("%s/files/%d", base, f.ID)}, nil)
	return err
}

// Trashed lists the kDrive trash.
func (c *Client) Trashed(limit int) ([]File, error) {
	base, err := c.drv(3)
	if err != nil {
		return nil, err
	}
	var files []File
	return files, c.get(base+"/trash", url.Values{"limit": {fmt.Sprint(limit)}}, &files)
}

// Restore restores a trashed item, to destID if non-zero, else where it was.
func (c *Client) Restore(id int64, destID int64) error {
	base, err := c.drv(2)
	if err != nil {
		return err
	}
	body := map[string]any{}
	if destID != 0 {
		body["destination_directory_id"] = destID
	}
	_, err = c.call(request{method: http.MethodPost, url: fmt.Sprintf("%s/trash/%d/restore", base, id), body: body}, nil)
	return err
}

// --- contacts ---------------------------------------------------------------

// Contact is an address-book entry.
type Contact struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Firstname string `json:"firstname"`
	Lastname  string `json:"lastname"`
	Emails    []any  `json:"emails"`
	Phones    []any  `json:"phones"`
}

// Contacts returns the whole address book (needs the workspace:contact scope).
func (c *Client) Contacts() ([]Contact, error) {
	var out []Contact
	return out, c.get(c.ContactsBase+"/contact/all", url.Values{"with": {"emails,phones"}}, &out)
}

// --- permanent deletion and share links (policy level full) ----------------

// DeleteFromTrash permanently deletes an item that is in the kDrive trash. It cannot be undone.
func (c *Client) DeleteFromTrash(id int64) error {
	base, err := c.drv(2)
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodDelete, url: fmt.Sprintf("%s/trash/%d", base, id)}, nil)
	return err
}

// EmptyTrash permanently deletes everything in the kDrive trash. It cannot be undone.
func (c *Client) EmptyTrash() error {
	base, err := c.drv(2)
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodDelete, url: base + "/trash"}, nil)
	return err
}

// LinkOptions are the settings of a share link.
type LinkOptions struct {
	Password   string // empty: anyone with the link
	ValidUntil int64  // unix time; 0: no expiry
}

// ShareLink is a kDrive share link.
type ShareLink struct {
	URL        string `json:"url"`
	Right      string `json:"right"`
	ValidUntil *int64 `json:"valid_until"`
}

// CreateLink creates a share link for a file or folder: anyone with the URL can open it.
func (c *Client) CreateLink(f *File, o LinkOptions) (*ShareLink, error) {
	base, err := c.drv(2)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"right": "public", "can_download": true, "can_edit": false, "can_comment": false}
	if o.Password != "" {
		body["right"], body["password"] = "password", o.Password
	}
	if o.ValidUntil > 0 {
		body["valid_until"] = o.ValidUntil
	}
	var link ShareLink
	_, err = c.call(request{method: http.MethodPost, url: fmt.Sprintf("%s/files/%d/link", base, f.ID), body: body}, &link)
	return &link, err
}

// Link returns the share link of a file, or nil if it has none.
func (c *Client) Link(f *File) (*ShareLink, error) {
	base, err := c.drv(2)
	if err != nil {
		return nil, err
	}
	var link *ShareLink
	err = c.get(fmt.Sprintf("%s/files/%d/link", base, f.ID), nil, &link)
	var apiErr *Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return nil, nil
	}
	return link, err
}

// PublicFolder returns the folder whose share link makes dir public: dir itself or the nearest
// folder above it. It returns nil if there is none.
func (c *Client) PublicFolder(dir *File) (*File, error) {
	for f, depth := dir, 0; f.ID != RootID; depth++ {
		if depth > 100 {
			return nil, errorf("folder %d is nested too deeply to check for share links", dir.ID)
		}
		link, err := c.Link(f)
		var apiErr *Error
		switch {
		case errors.As(err, &apiErr) && f.ParentID == RootID && apiErr.Code == "permission_denied":
			// Top-level folders (Private) cannot be shared: this is how the API says so.
		case err != nil:
			return nil, err
		case link.Public():
			return f, nil
		}
		if f.ParentID == 0 {
			return nil, errorf("kDrive did not say which folder holds %d", f.ID)
		}
		if f.ParentID == RootID {
			return nil, nil
		}
		if f, err = c.File(f.ParentID); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// Public reports whether the link opens the file to people who had no access. A link with right
// "inherit" works only for those who already do.
func (l *ShareLink) Public() bool { return l != nil && l.Right != "inherit" }

// RemoveLink deletes the share link of a file, so the URL stops working.
func (c *Client) RemoveLink(f *File) error {
	base, err := c.drv(2)
	if err != nil {
		return err
	}
	_, err = c.call(request{method: http.MethodDelete, url: fmt.Sprintf("%s/files/%d/link", base, f.ID)}, nil)
	return err
}
