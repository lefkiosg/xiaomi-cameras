package app

import (
	"fmt"
	"log"
	"slices"
	"sort"
	"time"
)

const (
	healthEvery  = 5 * time.Minute
	offlineAfter = 9 * time.Minute // seen offline in checks this far apart
	darkDays     = 3
)

// problem is something about a camera that needs attention.
type problem struct {
	Did   string `json:"did"`
	Kind  string `json:"kind"` // offline, battery, sun, card
	Text  string `json:"text"`
	Since int64  `json:"since"`
	Told  bool   `json:"told"` // the user was notified
}

func (p problem) key() string { return p.Did + "/" + p.Kind }

// watchHealth checks the cameras until the program ends.
func (a *App) watchHealth() {
	tick := time.NewTicker(healthEvery)
	defer tick.Stop()
	for {
		a.checkHealth(time.Now())
		select {
		case <-a.quit:
			return
		case <-tick.C:
		}
		ok := a.refreshCameras()
		a.reached(ok)
		if !ok {
			continue // an internet problem says nothing about the cameras
		}
	}
}

// reached notes whether Xiaomi answered. Without it there are no alerts, so
// somebody who relies on them should know.
func (a *App) reached(ok bool) {
	refused := a.acc.refused()
	p := a.prefs()
	a.mu.Lock()
	var title, body string
	if ok {
		if a.told {
			title, body = "Connected to Xiaomi again", "Alerts and copying go on."
		}
		a.misses, a.told = 0, false
	} else if a.misses++; !a.told && (refused || a.misses >= 4) {
		a.told = true
		title, body = "No connection to Xiaomi", "There are no camera alerts until it is back."
		if refused {
			title, body = "Sign in to Xiaomi again", "Your sign-in is no longer accepted, so there are no camera alerts."
		}
	}
	a.mu.Unlock()
	if title != "" && (p.Health || p.Notify || p.Archive) {
		a.alert(title, body, "live")
	}
}

func (a *App) checkHealth(now time.Time) {
	cams := a.cameras()
	if len(cams) == 0 {
		return
	}
	p := a.prefs()
	a.mu.Lock()
	old := map[string]problem{}
	for _, x := range a.problems {
		old[x.key()] = x
	}
	a.mu.Unlock()
	var next []problem
	type note struct{ title, body, did string }
	var notes []note
	for _, c := range cams {
		a.mu.Lock()
		name, self, online, status := c.Name, c.Online, c.Online && c.baseOnline, a.status[c.Did]
		a.mu.Unlock()
		found := map[string]string{}
		if !online {
			found["offline"] = "Offline"
			if self {
				found["offline"] = "Its base station is offline"
			}
		}
		if status != nil && status.Battery != nil {
			limit := p.LowBattery
			if _, was := old[c.Did+"/battery"]; was {
				limit += 5 // do not go back and forth
			}
			if *status.Battery <= limit && status.Charging == "" {
				found["battery"] = fmt.Sprintf("Battery at %d%%", *status.Battery)
			}
		}
		if status != nil && status.CardOK != nil && !*status.CardOK {
			found["card"] = "The memory card has a problem, so clips may be missing"
		}
		v := c.power.view()
		if littleSun(v.Days, v.Logged, now) {
			found["sun"] = fmt.Sprintf("Much less sun than usual for %d days", darkDays)
		}
		for kind, text := range found {
			x := problem{Did: c.Did, Kind: kind, Text: text, Since: now.Unix()}
			if o, ok := old[x.key()]; ok {
				x.Since, x.Told = o.Since, o.Told
			}
			sure := kind != "offline" || now.Sub(time.Unix(x.Since, 0)) >= offlineAfter
			if p.Health && sure && !x.Told {
				x.Told = true
				notes = append(notes, note{name, text + ".", c.Did})
			}
			next = append(next, x)
		}
		if o, was := old[c.Did+"/offline"]; was && o.Told && online && p.Health {
			notes = append(notes, note{name, "Back online.", c.Did})
		}
	}
	sort.Slice(next, func(i, j int) bool { return next[i].key() < next[j].key() })
	a.mu.Lock()
	changed := !slices.Equal(a.problems, next)
	a.problems = next
	a.mu.Unlock()
	if changed {
		if err := a.dir.SaveJSON("problems.json", next); err != nil {
			log.Print(err)
		}
		a.publish("state", nil)
	}
	for _, n := range notes {
		a.alert(n.title, n.body, "power/"+n.did)
	}
}

// littleSun reports whether each of the last days before today brought less
// than a third of the usual charge, while the battery had room for more.
func littleSun(days []powerDay, logged bool, now time.Time) bool {
	by := map[string]powerDay{}
	for _, d := range days {
		by[d.Day] = d
	}
	gain := func(d powerDay) float64 {
		if logged {
			return d.Wh
		}
		return float64(d.Minutes)
	}
	// Without a charge a day is missing from the BW300's log, but only days
	// after its first entry count.
	day := func(back int) (powerDay, bool) {
		k := now.AddDate(0, 0, -back).Format("2006-01-02")
		d, ok := by[k]
		if logged {
			return d, len(days) > 0 && k >= days[0].Day
		}
		return d, ok && d.Covered >= 600
	}
	var usual []float64
	for back := darkDays + 1; back <= darkDays+30; back++ {
		if d, ok := day(back); ok {
			usual = append(usual, gain(d))
		}
	}
	if len(usual) < 7 {
		return false
	}
	sort.Float64s(usual)
	median := usual[len(usual)/2]
	if median <= 0 {
		return false
	}
	for back := 1; back <= darkDays; back++ {
		if d, ok := day(back); !ok || gain(d) >= median/3 || d.High >= 90 {
			return false
		}
	}
	// A full battery takes no charge either. Without readings from the dark
	// days, the last known level decides.
	first := now.AddDate(0, 0, -darkDays).Format("2006-01-02")
	for i := len(days) - 1; i >= 0; i-- {
		if days[i].High > 0 {
			return days[i].Day >= first || days[i].High < 90
		}
	}
	return false
}
