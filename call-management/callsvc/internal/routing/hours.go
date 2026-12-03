// Package routing decides where an inbound call goes: which organisation owns the number, whether it is open now, and
// which extensions to ring.
package routing

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// Hours is a weekly timetable ("mon": [["08:00","17:00"]], …) plus closed dates ("2026-12-25"), in the organisation's zone.
type Hours struct {
	Weekly   map[string][][2]string `json:"weekly"`
	Holidays []string               `json:"holidays"`
}

var days = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func (h *Hours) Validate() error {
	for d, spans := range h.Weekly {
		if !slices.Contains(days, d) {
			return errors.New("unknown day " + d)
		}
		if len(spans) > 6 {
			return errors.New("at most 6 opening periods a day")
		}
		for _, s := range spans {
			a, err1 := clock(s[0])
			b, err2 := clock(s[1])
			if err1 != nil || err2 != nil || a >= b {
				return errors.New("opening periods are HH:MM-HH:MM, start before end")
			}
		}
	}
	if len(h.Holidays) > 366 {
		return errors.New("too many closed dates")
	}
	for _, d := range h.Holidays {
		if _, err := time.Parse(time.DateOnly, d); err != nil {
			return errors.New("closed dates are YYYY-MM-DD")
		}
	}
	return nil
}

// Open says whether the timetable is open at t (converted to loc).
func (h *Hours) Open(t time.Time, loc *time.Location) bool {
	t = t.In(loc)
	if slices.Contains(h.Holidays, t.Format(time.DateOnly)) {
		return false
	}
	now := t.Hour()*60 + t.Minute()
	for _, s := range h.Weekly[days[t.Weekday()]] {
		a, _ := clock(s[0])
		b, _ := clock(s[1])
		if now >= a && now < b {
			return true
		}
	}
	return false
}

func clock(s string) (int, error) {
	hh, mm, ok := strings.Cut(s, ":")
	if !ok || len(hh) != 2 || len(mm) != 2 {
		return 0, errors.New("bad time")
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		if s == "24:00" {
			return 24 * 60, nil
		}
		return 0, err
	}
	return t.Hour()*60 + t.Minute(), nil
}
