package cli

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bart1208/ksuite-cli/internal/api"
	"github.com/bart1208/ksuite-cli/internal/policy"
)

// eventRow is the stable --json shape of an event. All-day events show their last day (inclusive).
type eventRow struct {
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	Start       string   `json:"start"`
	End         string   `json:"end"`
	AllDay      bool     `json:"all_day"`
	LastDay     string   `json:"last_day,omitempty"`
	Location    string   `json:"location,omitempty"`
	Description string   `json:"description,omitempty"`
	CalendarID  int64    `json:"calendar_id"`
	RRule       string   `json:"rrule,omitempty"`
	Attendees   []string `json:"attendees"`
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func eventRowOf(e *api.Event) eventRow {
	r := eventRow{ID: e.ID, Title: e.Title, Start: e.Start, End: e.End, AllDay: e.Fullday, Location: deref(e.Location),
		Description: deref(e.Description), CalendarID: e.CalendarID, RRule: deref(e.RRule), Attendees: []string{}}
	for _, att := range e.Attendees {
		r.Attendees = append(r.Attendees, fmt.Sprint(att["address"]))
	}
	if e.Fullday && len(e.End) >= 10 {
		if end, err := time.Parse("2006-01-02", e.End[:10]); err == nil {
			r.LastDay = end.AddDate(0, 0, -1).Format("2006-01-02")
		}
	}
	return r
}

func whenText(r eventRow) string {
	if r.AllDay {
		s := r.Start[:min(10, len(r.Start))]
		if r.LastDay > s {
			s += " -> " + r.LastDay
		}
		return s + "  all day"
	}
	start, end := shortDate(r.Start), shortDate(r.End)
	if len(start) >= 10 && len(end) >= 16 && start[:10] == end[:10] {
		end = end[11:16]
	}
	return start + "-" + end
}

func (a *App) printEvent(r eventRow) {
	line := whenText(r) + "  " + r.Title
	if r.Location != "" {
		line += "  @ " + r.Location
	}
	if r.RRule != "" {
		line += "  (repeats)"
	}
	a.printf("%s  id %d\n", line, r.ID)
}

func calCmd(a *App) *cobra.Command {
	cal := &cobra.Command{Use: "cal", Short: "Calendar: events and invitations"}
	cal.AddCommand(
		need(policy.Read, calendarsCmd(a)), need(policy.Read, calListCmd(a)), need(policy.Read, calShowCmd(a)),
		need(policy.Organize, calAddCmd(a)), need(policy.Organize, calUpdateCmd(a)), need(policy.Organize, calDeleteCmd(a)),
		need(policy.Send, calInviteCmd(a)),
	)
	return cal
}

func calendarsCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "calendars", Short: "Calendars the token can use", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			cals, err := c.Calendars()
			if err != nil {
				return err
			}
			return a.emit(cals, func() {
				for _, x := range cals {
					def := ""
					if x.Default {
						def = "  (default)"
					}
					a.printf("%10d  %s%s\n", x.ID, x.Name, def)
				}
			})
		},
	}
}

func calListCmd(a *App) *cobra.Command {
	var from, to, calendar string
	var days int
	var all bool
	cmd := &cobra.Command{
		Use: "list", Short: "Events in a period (default: the next 7 days)", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			now := a.Now()
			start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
			if from != "" {
				if start, err = api.ParseWhen(from, false, now); err != nil {
					return err
				}
			}
			end := start.AddDate(0, 0, days)
			if to != "" {
				if end, err = api.ParseWhen(to, false, now); err != nil {
					return err
				}
			}
			var cals []api.Calendar
			if all {
				if cals, err = c.Calendars(); err != nil {
					return err
				}
			} else {
				cal, err := c.Calendar(calendar)
				if err != nil {
					return err
				}
				cals = []api.Calendar{*cal}
			}
			rows := []eventRow{}
			for _, cal := range cals {
				events, err := c.Events(cal.ID, start, end)
				if err != nil {
					if !all {
						return err
					}
					a.note("ksuite: skipped calendar %q: %v", cal.Name, err)
					continue
				}
				for i := range events {
					rows = append(rows, eventRowOf(&events[i]))
				}
			}
			sort.SliceStable(rows, func(i, j int) bool { return rows[i].Start < rows[j].Start })
			return a.emit(rows, func() {
				if len(rows) == 0 {
					a.printf("(no events %s -> %s)\n", start.Format("2006-01-02"), end.Format("2006-01-02"))
				}
				for _, r := range rows {
					a.printEvent(r)
				}
			})
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "start DATE (default: today)")
	cmd.Flags().StringVar(&to, "to", "", "end DATE (default: --days after the start)")
	cmd.Flags().IntVar(&days, "days", 7, "length of the period")
	cmd.Flags().StringVar(&calendar, "calendar", "", "name or id (default: the default calendar)")
	cmd.Flags().BoolVar(&all, "all", false, "every calendar")
	return cmd
}

func (a *App) event(id string) (*api.Client, *api.Event, error) {
	c, err := a.Client()
	if err != nil {
		return nil, nil, err
	}
	e, err := c.Event(id)
	return c, e, err
}

func calShowCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "show ID", Short: "One event", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			_, e, err := a.event(args[0])
			if err != nil {
				return err
			}
			r := eventRowOf(e)
			return a.emit(r, func() {
				a.printEvent(r)
				if r.Description != "" {
					a.printText(r.Description)
				}
				if r.RRule != "" {
					a.printf("repeats: %s\n", r.RRule)
				}
				if len(r.Attendees) > 0 {
					a.printf("attendees: %s\n", strings.Join(r.Attendees, ", "))
				}
			})
		},
	}
}

func calAddCmd(a *App) *cobra.Command {
	var n api.NewEvent
	var start, end, calendar string
	var duration int
	cmd := &cobra.Command{
		Use: "add TITLE", Short: "Create an event (no attendees: see invite)", Args: cobra.ExactArgs(1),
		Example: `  ksuite cal add "Dentist" --start "2026-12-20 10:00" --duration 45 --location "Via Roma 1"
  ksuite cal add "Holidays" --start 2026-12-24 --end 2026-12-26 --all-day
  ksuite cal add "Standup" --start "2027-01-04 09:00" --duration 15 --rrule "FREQ=WEEKLY;BYDAY=MO,WE,FR"`,
		RunE: func(_ *cobra.Command, args []string) error {
			c, err := a.Client()
			if err != nil {
				return err
			}
			n.Title = args[0]
			now := a.Now()
			if n.Start, err = api.ParseWhen(start, n.AllDay, now); err != nil {
				return err
			}
			switch {
			case n.AllDay && end != "":
				last, err := api.ParseWhen(end, true, now)
				if err != nil {
					return err
				}
				n.End = last.AddDate(0, 0, 1)
			case n.AllDay:
				n.End = n.Start.AddDate(0, 0, 1)
			case end != "":
				if n.End, err = api.ParseWhen(end, false, now); err != nil {
					return err
				}
			default:
				n.End = n.Start.Add(time.Duration(duration) * time.Minute)
			}
			if !n.End.After(n.Start) {
				return errors.New("the end must come after the start")
			}
			cal, err := c.Calendar(calendar)
			if err != nil {
				return err
			}
			n.CalendarID = cal.ID
			e, err := c.CreateEvent(n)
			if err != nil {
				return err
			}
			r := eventRowOf(e)
			return a.emit(r, func() { a.printf("created: "); a.printEvent(r) })
		},
	}
	cmd.Flags().StringVar(&start, "start", "", "'YYYY-MM-DD HH:MM', or YYYY-MM-DD with --all-day")
	cmd.Flags().StringVar(&end, "end", "", "end time; for all-day events the last day (inclusive)")
	cmd.Flags().IntVar(&duration, "duration", 60, "minutes, when --end is absent")
	cmd.Flags().BoolVar(&n.AllDay, "all-day", false, "all-day event")
	cmd.Flags().StringVar(&n.Location, "location", "", "where")
	cmd.Flags().StringVar(&n.Description, "description", "", "notes")
	cmd.Flags().StringVar(&n.RRule, "rrule", "", "RFC 5545 rule, e.g. FREQ=WEEKLY;BYDAY=MO;COUNT=10")
	cmd.Flags().StringVar(&calendar, "calendar", "", "name or id (default: the default calendar)")
	_ = cmd.MarkFlagRequired("start")
	return cmd
}

func calUpdateCmd(a *App) *cobra.Command {
	var title, description, location, rrule, start, end string
	cmd := &cobra.Command{
		Use: "update ID", Short: "Change an event; attendees are not notified", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, e, err := a.event(args[0])
			if err != nil {
				return err
			}
			changed := cmd.Flags().Changed
			var ch api.EventChanges
			for _, f := range []struct {
				name string
				val  *string
				dest **string
			}{{"title", &title, &ch.Title}, {"description", &description, &ch.Description},
				{"location", &location, &ch.Location}, {"rrule", &rrule, &ch.RRule}} {
				if changed(f.name) {
					*f.dest = f.val
				}
			}
			now := a.Now()
			if start != "" {
				t, err := api.ParseWhen(start, e.Fullday, now)
				if err != nil {
					return err
				}
				ch.Start = &t
			}
			if end != "" {
				t, err := api.ParseWhen(end, e.Fullday, now)
				if err != nil {
					return err
				}
				if e.Fullday {
					t = t.AddDate(0, 0, 1)
				}
				ch.End = &t
			}
			if ch.Title == nil && ch.Description == nil && ch.Location == nil && ch.RRule == nil && ch.Start == nil && ch.End == nil {
				return errors.New("nothing to change")
			}
			if err := c.UpdateEvent(e, ch, false); err != nil {
				return err
			}
			if e, err = c.Event(args[0]); err != nil {
				return err
			}
			r := eventRowOf(e)
			return a.emit(r, func() { a.printf("updated: "); a.printEvent(r) })
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "new title")
	cmd.Flags().StringVar(&start, "start", "", "new start (keeps the duration unless --end)")
	cmd.Flags().StringVar(&end, "end", "", "new end; for all-day events the last day")
	cmd.Flags().StringVar(&location, "location", "", "new location")
	cmd.Flags().StringVar(&description, "description", "", "new notes")
	cmd.Flags().StringVar(&rrule, "rrule", "", "new recurrence rule (empty string removes it)")
	return cmd
}

func calDeleteCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use: "delete ID", Short: "Delete an event; attendees are not notified", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			c, e, err := a.event(args[0])
			if err != nil {
				return err
			}
			if err := c.DeleteEvent(e); err != nil {
				return err
			}
			r := eventRowOf(e)
			return a.emit(r, func() { a.printf("deleted: "); a.printEvent(r) })
		},
	}
}

func calInviteCmd(a *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "invite ID EMAIL...",
		Short: "Add attendees and e-mail an invitation to every attendee",
		Long: `Add attendees and e-mail an invitation. Infomaniak notifies every attendee of the event,
those it already had included. This sends mail: it needs level send, [policy] send_to applies
to all of them, and on a terminal it asks for confirmation unless --yes.`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := a.Settings.Policy.CheckRecipients("`cal invite`", args[1:]); err != nil {
				return err
			}
			if err := api.CheckAddresses(args[1:]); err != nil {
				return err
			}
			c, e, err := a.event(args[0])
			if err != nil {
				return err
			}
			notified, err := c.Notified(e, args[1:])
			if err != nil {
				return err
			}
			if err := a.Settings.Policy.CheckRecipients("`cal invite` (it notifies every attendee of the event)", notified); err != nil {
				return err
			}
			a.note("inviting %s to %q; e-mail goes to every attendee: %s", strings.Join(args[1:], ", "), e.Title,
				strings.Join(notified, ", "))
			if err := a.confirm("Send it?", yes); err != nil {
				return err
			}
			if err := c.Invite(e, args[1:]); err != nil {
				return err
			}
			if e, err = c.Event(args[0]); err != nil {
				return err
			}
			r := eventRowOf(e)
			return a.emit(r, func() { a.printf("invited; attendees: %s\n", strings.Join(r.Attendees, ", ")) })
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask on a terminal")
	return cmd
}
