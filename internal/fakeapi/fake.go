// Package fakeapi is an in-memory Infomaniak for tests: canned JSON routes, every request recorded.
package fakeapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bart1208/ksuite-cli/internal/api"
)

// Fake is an in-memory Infomaniak: routes answer canned JSON and every request is recorded.
type Fake struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	routes map[string]func(r *http.Request, body []byte) (int, any)
	calls  []Call
}

type Call struct {
	Method, Path, Query string
	Body                []byte
	Header              http.Header
}

func New(t *testing.T) *Fake {
	f := &Fake{t: t, routes: map[string]func(*http.Request, []byte) (int, any){}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, Call{r.Method, r.URL.Path, r.URL.RawQuery, body, r.Header.Clone()})
		h, ok := f.routes[r.Method+" "+r.URL.Path]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"result":"error","error":{"code":"not_found","description":"no fake route ` + r.Method + " " + r.URL.Path + `"}}`))
			return
		}
		status, out := h(r, body)
		if f, ok := out.(File); ok {
			w.Header().Set("Content-Disposition", f.Disposition)
			w.WriteHeader(status)
			_, _ = w.Write(f.Content)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		switch v := out.(type) {
		case string:
			_, _ = w.Write([]byte(v))
		case []byte:
			_, _ = w.Write(v)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "data": v})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// File is a download response: raw content with a Content-Disposition header.
type File struct {
	Disposition string
	Content     []byte
}

func (f *Fake) On(methodPath string, data any) {
	f.routes[methodPath] = func(*http.Request, []byte) (int, any) { return 200, data }
}

func (f *Fake) Handle(methodPath string, h func(r *http.Request, body []byte) (int, any)) {
	f.routes[methodPath] = h
}

func (f *Fake) Client() *api.Client {
	c := api.New("test-token")
	c.APIBase, c.MailBase, c.ContactsBase = f.srv.URL+"/api", f.srv.URL+"/mail", f.srv.URL+"/contacts"
	return c
}

// Find returns the recorded calls whose "METHOD path" contains sub.
func (f *Fake) Find(sub string) []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Call
	for _, c := range f.calls {
		if strings.Contains(c.Method+" "+c.Path, sub) {
			out = append(out, c)
		}
	}
	return out
}

func (f *Fake) Last(sub string) map[string]any {
	calls := f.Find(sub)
	if len(calls) == 0 {
		f.t.Fatalf("no request matching %q", sub)
	}
	var body map[string]any
	if err := json.Unmarshal(calls[len(calls)-1].Body, &body); err != nil {
		f.t.Fatalf("request %q body is not JSON: %v", sub, err)
	}
	return body
}

const MailboxUUID = "mb-uuid"

// WithMailbox installs a mailbox and a typical folder tree.
func (f *Fake) WithMailbox() {
	f.On("GET /mail/mailbox", []map[string]any{
		{"uuid": "other", "email": "other@example.ch", "is_primary": false},
		{"uuid": MailboxUUID, "email": "me@example.ch", "is_primary": true, "aliases": []string{"alias@example.ch"}},
	})
	f.On("GET /mail/mail/"+MailboxUUID+"/folder", []map[string]any{
		{"id": "INBOXID", "name": "INBOX", "role": "INBOX", "unread_count": 2, "total_count": 5,
			"children": []map[string]any{{"id": "SUBID", "name": "Receipts", "separator": "/"}}},
		{"id": "TRASHID", "name": "Trash", "role": "TRASH"},
		{"id": "ARCHID", "name": "Archives", "role": "ARCHIVE"},
		{"id": "DRAFTID", "name": "Drafts", "role": "DRAFT"},
	})
}
