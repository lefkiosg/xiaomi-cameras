package app

import (
	"errors"
	"slices"
	"time"
)

const dayMinutes = 24 * 60

// silent reports whether a detection of a camera should cause no alert now.
func (p Prefs) silent(did string, now time.Time) bool {
	if now.Unix() < p.Snooze || slices.Contains(p.Muted, did) {
		return true
	}
	if !p.Quiet || p.QuietFrom == p.QuietTo {
		return false
	}
	m := now.Hour()*60 + now.Minute()
	if p.QuietFrom < p.QuietTo {
		return m >= p.QuietFrom && m < p.QuietTo
	}
	return m >= p.QuietFrom || m < p.QuietTo // past midnight
}

func (p Prefs) checkNew() error {
	for _, m := range []int{p.QuietFrom, p.QuietTo} {
		if m < 0 || m >= dayMinutes {
			return errors.New("choose a time between 00:00 and 23:59")
		}
	}
	if p.KeepDays < 0 || p.KeepDays > 3650 {
		return errors.New("choose how many days to keep clips, up to 3650")
	}
	return nil
}
