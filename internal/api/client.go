// Package api talks to the Infomaniak REST APIs behind kSuite: Mail, Calendar, kDrive and Contacts.
//
// The endpoints are the ones used by Infomaniak's official MCP servers
// (github.com/Infomaniak, npm @infomaniak/mcp-server-*); several are not in the public API reference.
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Default base URLs. Tests point them at an httptest.Server.
const (
	DefaultAPIBase      = "https://api.infomaniak.com"
	DefaultMailBase     = "https://mail.infomaniak.com/api"
	DefaultContactsBase = "https://contacts.infomaniak.com/api/pim"
)

// Client holds the token and caches lookups (profile, mailbox, folders, drive, calendars)
// for the lifetime of one command.
type Client struct {
	Token        string
	HTTP         *http.Client
	APIBase      string
	MailBase     string
	ContactsBase string
	UserAgent    string

	MailboxRef string // e-mail, alias or uuid; empty means the primary mailbox
	DriveID    string // empty means the first kDrive the token sees

	profile   *Profile
	mailboxes []Mailbox
	mailbox   *Mailbox
	folders   []Folder
	calendars []Calendar
}

// New returns a client for the production APIs.
func New(token string) *Client {
	return &Client{
		Token:        token,
		HTTP:         &http.Client{Timeout: 5 * time.Minute},
		APIBase:      DefaultAPIBase,
		MailBase:     DefaultMailBase,
		ContactsBase: DefaultContactsBase,
		UserAgent:    "ksuite-cli",
	}
}

// Error is an API or usage error with a message meant for the user. Status is the HTTP
// status for API errors, 0 otherwise; Code is the API's own error code, if it sent one.
type Error struct {
	Msg    string
	Status int
	Code   string
}

func (e *Error) Error() string { return e.Msg }

func errorf(format string, a ...any) error { return &Error{Msg: fmt.Sprintf(format, a...)} }

// envelope is the common Infomaniak response wrapper.
type envelope struct {
	Result  string          `json:"result"`
	Data    json.RawMessage `json:"data"`
	Error   *apiError       `json:"error"`
	Cursor  string          `json:"cursor"`
	HasMore bool            `json:"has_more"`
}

type apiError struct {
	Code        string          `json:"code"`
	Description string          `json:"description"`
	Context     json.RawMessage `json:"context"`
	Errors      []struct {
		Code        string `json:"code"`
		Description string `json:"description"`
	} `json:"errors"`
}

func (e *apiError) String() string {
	text := e.Description
	if text == "" {
		text = e.Code
	}
	var parts []string
	for _, sub := range e.Errors {
		if sub.Description != "" {
			parts = append(parts, sub.Description)
		} else {
			parts = append(parts, sub.Code)
		}
	}
	if len(parts) > 0 {
		text += ": " + strings.Join(parts, "; ")
	}
	if len(e.Context) > 0 && string(e.Context) != "null" && string(e.Context) != "[]" && string(e.Context) != "{}" {
		text += " " + string(e.Context)
	}
	return text
}

// describe turns an error body into one line.
func describe(body []byte) string {
	var env envelope
	if json.Unmarshal(body, &env) == nil && env.Error != nil {
		return env.Error.String()
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// errorCode returns the API's error code from an error body, or "".
func errorCode(body []byte) string {
	var env envelope
	if json.Unmarshal(body, &env) == nil && env.Error != nil {
		return env.Error.Code
	}
	return ""
}

func (c *Client) short(u string) string {
	if i := strings.IndexByte(u, '?'); i >= 0 {
		u = u[:i]
	}
	u = strings.Replace(u, c.MailBase, "mail:", 1)
	u = strings.Replace(u, c.ContactsBase, "contacts:", 1)
	return strings.Replace(u, c.APIBase, "", 1)
}

// request is one HTTP call. body is JSON-encoded unless it is an io.Reader.
type request struct {
	method  string
	url     string
	query   url.Values
	body    any
	headers map[string]string
	size    int64 // Content-Length for io.Reader bodies
}

func (c *Client) send(r request) (*http.Response, error) {
	u := r.url
	if len(r.query) > 0 {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + r.query.Encode()
	}
	var body io.Reader
	contentType := ""
	switch b := r.body.(type) {
	case nil:
	case io.Reader:
		body = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
		contentType = "application/json"
	}
	req, err := http.NewRequest(r.method, u, body)
	if err != nil {
		return nil, err
	}
	if r.size > 0 {
		req.ContentLength = r.size
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range r.headers {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, errorf("cannot reach %s: %v", req.URL.Host, err)
	}
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		return nil, &Error{Status: resp.StatusCode, Code: errorCode(data),
			Msg: fmt.Sprintf("%s %s: HTTP %d: %s", r.method, c.short(u), resp.StatusCode, describe(data))}
	}
	return resp, nil
}

// call sends a request and decodes the envelope's data into out (which may be nil).
func (c *Client) call(r request, out any) (*envelope, error) {
	resp, err := c.send(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	env := &envelope{}
	if len(bytes.TrimSpace(data)) == 0 {
		return env, nil
	}
	if err := json.Unmarshal(data, env); err != nil {
		return nil, errorf("%s %s: response is not JSON", r.method, c.short(r.url))
	}
	if env.Result == "error" {
		msg := "unknown error"
		if env.Error != nil {
			msg = env.Error.String()
		}
		return nil, errorf("%s %s: %s", r.method, c.short(r.url), msg)
	}
	if out != nil && len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return nil, errorf("%s %s: unexpected response: %v", r.method, c.short(r.url), err)
		}
	}
	return env, nil
}

func (c *Client) get(u string, q url.Values, out any) error {
	_, err := c.call(request{method: http.MethodGet, url: u, query: q}, out)
	return err
}

// download streams a response body to w and returns the response headers.
func (c *Client) download(u string, w io.Writer) (http.Header, error) {
	resp, err := c.send(request{method: http.MethodGet, url: u})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(w, resp.Body); err != nil {
		return nil, err
	}
	return resp.Header, nil
}

// --- account ----------------------------------------------------------------

// Profile is the account behind the token (needs the user_info scope).
type Profile struct {
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Preferences struct {
		Timezone struct {
			Name string `json:"name"`
		} `json:"timezone"`
	} `json:"preferences"`
}

func (c *Client) Profile() (*Profile, error) {
	if c.profile == nil {
		p := &Profile{}
		if err := c.get(c.APIBase+"/2/profile", nil, p); err != nil {
			return nil, err
		}
		c.profile = p
	}
	return c.profile, nil
}

// AccountTimezone is the timezone of the account, used for calendar wall-clock times. There is
// no fallback: a guess would put events at the wrong hour without anyone noticing.
func (c *Client) AccountTimezone() (string, error) {
	p, err := c.Profile()
	if err != nil {
		return "", fmt.Errorf("cannot read the account's timezone: %w", err)
	}
	if p.Preferences.Timezone.Name == "" {
		return "", errorf("the Infomaniak account has no timezone: set it in the profile settings of the Infomaniak Manager")
	}
	return p.Preferences.Timezone.Name, nil
}
