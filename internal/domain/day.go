package domain

import (
	"strings"
	"time"
)

const dayLayout = "2006-01-02"

// Day is a calendar date such as "2026-03-09", or "" for no date. A date has
// no time zone, so it is kept as text. Text in this layout sorts by date.
type Day string

// DayOf returns the local calendar date of a moment.
func DayOf(t time.Time) Day {
	if t.IsZero() {
		return ""
	}
	return Day(t.Local().Format(dayLayout))
}

// Today is the current local date.
func Today() Day { return DayOf(time.Now()) }

// ParseDay reads a date and returns false for anything that is not one.
func ParseDay(s string) (Day, bool) {
	t, err := time.Parse(dayLayout, strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return Day(t.Format(dayLayout)), true
}

// utc is midnight UTC of the date. Days in UTC always have 24 hours, which
// keeps the arithmetic right when the clocks change.
func (d Day) utc() time.Time {
	t, err := time.Parse(dayLayout, string(d))
	if err != nil {
		return time.Time{}
	}
	return t
}

// Add returns the date n days later.
func (d Day) Add(n int) Day {
	if d == "" {
		return ""
	}
	return Day(d.utc().AddDate(0, 0, n).Format(dayLayout))
}

// Since returns the number of days from e to d.
func (d Day) Since(e Day) int { return int(d.utc().Sub(e.utc()).Hours() / 24) }

// Weekday is 1 for Monday up to 7 for Sunday.
func (d Day) Weekday() int { return (int(d.utc().Weekday())+6)%7 + 1 }

// Monday is the first day of the week of the date.
func (d Day) Monday() Day { return d.Add(1 - d.Weekday()) }

// Text is the date for people, for example "9 Mar 2026".
func (d Day) Text() string {
	if d == "" {
		return "–"
	}
	return d.utc().Format("2 Jan 2006")
}

// Long is the date with its weekday.
func (d Day) Long() string {
	if d == "" {
		return "–"
	}
	return d.utc().Format("Mon 2 Jan 2006")
}
