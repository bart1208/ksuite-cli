package api

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/bart1208/ksuite-cli/internal/address"
)

// Calendar is one calendar the token can use.
type Calendar struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

// Event is a calendar event. Fields the CLI does not edit are kept so an update can send them back.
type Event struct {
	ID                 int64            `json:"id"`
	CalendarID         int64            `json:"calendar_id"`
	Title              string           `json:"title"`
	Description        *string          `json:"description"`
	Location           *string          `json:"location"`
	Start              string           `json:"start"`
	End                string           `json:"end"`
	Fullday            bool             `json:"fullday"`
	TimezoneStart      string           `json:"timezone_start"`
	TimezoneEnd        string           `json:"timezone_end"`
	RRule              *string          `json:"rrule"`
	Freebusy           string           `json:"freebusy"`
	Type               string           `json:"type"`
	Private            bool             `json:"private"`
	Color              any              `json:"color"`
	Attendees          []map[string]any `json:"attendees"`
	Alarms             []any            `json:"alarms"`
	Attachments        []any            `json:"attachments"`
	MeetRoomURL        string           `json:"meet_room_url"`
	BookableResourceID any              `json:"bookable_resource_id"`
}

func (c *Client) cal() string { return c.APIBase + "/1/calendar/pim" }

func (c *Client) Calendars() ([]Calendar, error) {
	if c.calendars == nil {
		var data struct {
			Calendars []Calendar `json:"calendars"`
		}
		if err := c.get(c.cal()+"/calendar", nil, &data); err != nil {
			return nil, err
		}
		if len(data.Calendars) == 0 {
			return nil, errorf("the token sees no calendar (does it have the workspace:calendar scope?)")
		}
		c.calendars = data.Calendars
	}
	return c.calendars, nil
}

// Calendar finds a calendar by id or name; empty means the default one.
func (c *Client) Calendar(ref string) (*Calendar, error) {
	cals, err := c.Calendars()
	if err != nil {
		return nil, err
	}
	if ref == "" {
		for i := range cals {
			if cals[i].Default {
				return &cals[i], nil
			}
		}
		return &cals[0], nil
	}
	var names []string
	for i, cal := range cals {
		if fmt.Sprint(cal.ID) == ref || strings.EqualFold(cal.Name, ref) {
			return &cals[i], nil
		}
		names = append(names, fmt.Sprintf("%s (%d)", cal.Name, cal.ID))
	}
	return nil, errorf("no calendar %q; calendars: %s", ref, strings.Join(names, ", "))
}

// WallClock is how the calendar API takes times: local time in the event's timezone.
const WallClock = "2006-01-02 15:04:05"

// ParseWhen accepts YYYY-MM-DD, "YYYY-MM-DD HH:MM[:SS]", "today" and "tomorrow".
func ParseWhen(s string, allDay bool, today time.Time) (time.Time, error) {
	v := strings.ReplaceAll(strings.TrimSpace(s), "T", " ")
	switch v {
	case "today":
		v = today.Format("2006-01-02")
	case "tomorrow":
		v = today.AddDate(0, 0, 1).Format("2006-01-02")
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t, nil
	}
	if !allDay {
		if regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{1,2}:\d{2}$`).MatchString(v) {
			v += ":00"
		}
		if t, err := time.Parse("2006-01-02 15:04:05", v); err == nil {
			return t, nil
		}
		if t, err := time.Parse("2006-01-2 15:04:05", v); err == nil {
			return t, nil
		}
		return time.Time{}, errorf("bad date %q: use YYYY-MM-DD or 'YYYY-MM-DD HH:MM'", s)
	}
	return time.Time{}, errorf("bad date %q: use YYYY-MM-DD", s)
}

// apiTime reads "2026-12-20T10:00:00+01:00" or "2026-12-21" as wall-clock time.
func apiTime(s string) (time.Time, error) {
	s = strings.ReplaceAll(s, "T", " ")
	if len(s) >= 19 {
		return time.Parse(WallClock, s[:19])
	}
	return time.Parse("2006-01-02", s)
}

// Events lists events of one calendar between two wall-clock times.
func (c *Client) Events(calendarID int64, from, to time.Time) ([]Event, error) {
	var events []Event
	q := url.Values{"calendar_id": {fmt.Sprint(calendarID)}, "from": {from.Format(WallClock)}, "to": {to.Format(WallClock)}}
	if err := c.get(c.cal()+"/event", q, &events); err != nil {
		return nil, err
	}
	return events, nil
}

func (c *Client) Event(id string) (*Event, error) {
	e := &Event{}
	if err := c.get(c.cal()+"/event/"+url.PathEscape(id), nil, e); err != nil {
		return nil, err
	}
	return e, nil
}

// NewEvent describes an event to create. All-day events end at 00:00 of the day after the last day.
type NewEvent struct {
	Title, Description, Location, RRule string
	Start, End                          time.Time
	AllDay                              bool
	CalendarID                          int64
}

// CreateEvent creates an event without attendees (invitations go through Invite).
func (c *Client) CreateEvent(n NewEvent) (*Event, error) {
	tz, err := c.AccountTimezone()
	if err != nil {
		return nil, err
	}
	body := map[string]any{
		"title": n.Title, "start": n.Start.Format(WallClock), "end": n.End.Format(WallClock),
		"description": n.Description, "freebusy": "busy", "type": "event", "calendar_id": n.CalendarID,
		"fullday": n.AllDay, "timezone_start": tz, "timezone_end": tz, "attendees": []any{}, "notifyAttendees": false,
	}
	if n.Location != "" {
		body["location"] = n.Location
	}
	if n.RRule != "" {
		body["rrule"] = n.RRule
	}
	e := &Event{}
	if _, err := c.call(request{method: http.MethodPost, url: c.cal() + "/event", body: body}, e); err != nil {
		return nil, err
	}
	return e, nil
}

// EventChanges are the fields to change; nil means unchanged.
type EventChanges struct {
	Title, Description, Location, RRule *string
	Start, End                          *time.Time // End is exclusive for all-day events
	Attendees                           []map[string]any
}

// UpdateEvent sends the whole event back with the changes applied. notify e-mails the attendees.
func (c *Client) UpdateEvent(e *Event, ch EventChanges, notify bool) error {
	start, err := apiTime(e.Start)
	if err != nil {
		return errorf("event %d: bad start %q", e.ID, e.Start)
	}
	end, err := apiTime(e.End)
	if err != nil {
		return errorf("event %d: bad end %q", e.ID, e.End)
	}
	if ch.Start != nil {
		length := end.Sub(start)
		start = *ch.Start
		if ch.End == nil {
			end = start.Add(length) // moving an event keeps its duration
		}
	}
	if ch.End != nil {
		end = *ch.End
	}
	if !end.After(start) {
		return errorf("the end must come after the start")
	}
	attendees := e.Attendees
	if ch.Attendees != nil {
		attendees = ch.Attendees
	}
	if attendees == nil {
		attendees = []map[string]any{}
	}
	pick := func(changed, old *string) string {
		if changed != nil {
			return *changed
		}
		return str(old)
	}
	body := map[string]any{
		"id": e.ID, "calendar_id": e.CalendarID, "title": e.Title, "description": pick(ch.Description, e.Description),
		"start": start.Format(WallClock), "end": end.Format(WallClock),
		"timezone_start": e.TimezoneStart, "timezone_end": e.TimezoneEnd,
		"freebusy": orDefault(e.Freebusy, "busy"), "type": orDefault(e.Type, "event"), "fullday": e.Fullday,
		"private": e.Private, "color": e.Color, "attendees": attendees, "alarms": orEmpty(e.Alarms),
		"attachments": orEmpty(e.Attachments), "rrule": pick(ch.RRule, e.RRule), "meet_room_url": e.MeetRoomURL,
		"bookable_resource_id": e.BookableResourceID, "notifyAttendees": notify, "parent_updated": false,
		"imip_request": notify,
	}
	if ch.Title != nil {
		body["title"] = *ch.Title
	}
	if loc := pick(ch.Location, e.Location); loc != "" {
		body["location"] = loc
	}
	_, err = c.call(request{method: http.MethodPut, url: fmt.Sprintf("%s/event/%d", c.cal(), e.ID), body: body}, nil)
	return err
}

// DeleteEvent deletes an event without notifying attendees.
func (c *Client) DeleteEvent(e *Event) error {
	_, err := c.call(request{method: http.MethodDelete, url: fmt.Sprintf("%s/event/%d", c.cal(), e.ID),
		query: url.Values{"calendar_id": {fmt.Sprint(e.CalendarID)}}}, nil)
	return err
}

// Notified returns everyone an invitation to emails would reach: the API notifies all attendees
// of the event, those it already has included. The account's own addresses are left out.
func (c *Client) Notified(e *Event, emails []string) ([]string, error) {
	box, err := c.Mailbox()
	if err != nil {
		return nil, err
	}
	p, err := c.Profile()
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{strings.ToLower(box.Email): true}
	if p.Email != "" {
		skip[strings.ToLower(p.Email)] = true
	}
	for _, alias := range box.Aliases {
		skip[strings.ToLower(alias)] = true
	}
	var all []string
	for _, a := range e.Attendees {
		addr, _ := a["address"].(string) // "" if missing: a send_to list then refuses it
		all = append(all, addr)
	}
	out := []string{}
	for _, addr := range append(all, emails...) {
		if key := strings.ToLower(addr); !skip[key] {
			skip[key] = true
			out = append(out, addr)
		}
	}
	return out, nil
}

// Invite adds attendees to an event and e-mails an invitation to all of its attendees
// (see Notified).
func (c *Client) Invite(e *Event, emails []string) error {
	if err := CheckAddresses(emails); err != nil {
		return err
	}
	box, err := c.Mailbox()
	if err != nil {
		return err
	}
	p, err := c.Profile()
	if err != nil {
		return err
	}
	attendees := append([]map[string]any{}, e.Attendees...)
	have := map[string]bool{}
	hasOrganizer := false
	for _, a := range attendees {
		have[strings.ToLower(fmt.Sprint(a["address"]))] = true
		if org, _ := a["organizer"].(bool); org {
			hasOrganizer = true
		}
	}
	if !hasOrganizer {
		name := p.DisplayName
		if name == "" {
			name = box.Email
		}
		attendees = append(attendees, map[string]any{"className": "Attendee", "address": box.Email, "name": name,
			"organizer": true, "state": "ACCEPTED"})
		have[strings.ToLower(box.Email)] = true
	}
	for _, email := range emails {
		if !have[strings.ToLower(email)] {
			attendees = append(attendees, map[string]any{"className": "Attendee", "address": email, "name": email,
				"organizer": false, "state": "NEEDS-ACTION"})
			have[strings.ToLower(email)] = true
		}
	}
	return c.UpdateEvent(e, EventChanges{Attendees: attendees}, true)
}

// CheckAddresses returns an error naming the first value that is not a single plain address.
func CheckAddresses(emails []string) error {
	for _, email := range emails {
		if !address.Valid(email) {
			return errorf("not an e-mail address: %q", email)
		}
	}
	return nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func orEmpty(v []any) []any {
	if v == nil {
		return []any{}
	}
	return v
}
