package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	powerEvery   = 15 * time.Minute    // the cameras log at the same pace
	cloudKeeps   = 90 * 24 * time.Hour // Xiaomi deletes older history
	historyPage  = 800
	maxSampleGap = 40 * time.Minute // longer gaps between readings are unknown time

	chargeCable = 1
	chargeSolar = 4
)

// solarLog is a camera's own record of what its solar panel delivered during
// about 15 minutes. Mi Home shows the last 29 days of these.
type solarLog struct {
	Time    int64 `json:"t"`
	Level   int   `json:"level"`   // %
	MilliV  int   `json:"mv"`      // battery voltage
	MilliAh int   `json:"mah"`     // charge received
	Minutes int   `json:"minutes"` // time spent charging
}

func (s solarLog) wh() float64 { return float64(s.MilliV) * float64(s.MilliAh) / 1e6 }

// reading is the battery state at one moment. Level is -1 when only the
// charging state is known.
type reading struct {
	Time  int64 `json:"t"`
	Level int   `json:"level"`
	State int   `json:"state"`
}

// powerLog is the permanent battery history of one camera. The file holds one
// entry per line: "S,time,level,mV,mAh,minutes" or "L,time,level,state".
type powerLog struct {
	cam *Camera

	sync   sync.Mutex // one collection at a time
	mu     sync.Mutex
	loaded bool
	solar  []solarLog
	read   []reading
	err    string
}

func (p *powerLog) path() string { return p.cam.app.dir.Path("power", p.cam.Did+".csv") }

func parsePowerLine(line string) (s solarLog, r reading, kind byte) {
	f := strings.Split(strings.TrimSpace(line), ",")
	n := make([]int64, len(f))
	for i := 1; i < len(f); i++ {
		v, err := strconv.ParseInt(f[i], 10, 64)
		if err != nil {
			return s, r, 0
		}
		n[i] = v
	}
	switch {
	case f[0] == "S" && len(f) == 6:
		return solarLog{n[1], int(n[2]), int(n[3]), int(n[4]), int(n[5])}, r, 'S'
	case f[0] == "L" && len(f) == 4:
		return s, reading{n[1], int(n[2]), int(n[3])}, 'L'
	}
	return s, r, 0
}

// load reads the file once. Callers hold mu.
func (p *powerLog) load() {
	if p.loaded {
		return
	}
	p.loaded = true
	f, err := os.Open(p.path())
	if err != nil {
		return
	}
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		switch s, r, kind := parsePowerLine(sc.Text()); kind {
		case 'S':
			p.solar = append(p.solar, s)
		case 'L':
			p.read = append(p.read, r)
		}
	}
	p.sort()
}

func (p *powerLog) sort() {
	sort.Slice(p.solar, func(i, j int) bool { return p.solar[i].Time < p.solar[j].Time })
	sort.Slice(p.read, func(i, j int) bool { return p.read[i].Time < p.read[j].Time })
	// two running copies of the app may both have stored an entry
	p.solar = slices.CompactFunc(p.solar, func(a, b solarLog) bool { return a.Time == b.Time })
	p.read = slices.CompactFunc(p.read, func(a, b reading) bool { return a.Time == b.Time })
}

// add stores the entries that are new.
func (p *powerLog) add(solar []solarLog, read []reading) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	haveS, haveL := map[int64]bool{}, map[int64]bool{}
	for _, s := range p.solar {
		haveS[s.Time] = true
	}
	for _, r := range p.read {
		haveL[r.Time] = true
	}
	var out strings.Builder
	var newS []solarLog
	var newL []reading
	for _, s := range solar {
		if !haveS[s.Time] {
			haveS[s.Time] = true
			newS = append(newS, s)
			fmt.Fprintf(&out, "S,%d,%d,%d,%d,%d\n", s.Time, s.Level, s.MilliV, s.MilliAh, s.Minutes)
		}
	}
	for _, r := range read {
		if !haveL[r.Time] {
			haveL[r.Time] = true
			newL = append(newL, r)
			fmt.Fprintf(&out, "L,%d,%d,%d\n", r.Time, r.Level, r.State)
		}
	}
	if out.Len() == 0 {
		return nil
	}
	if err := os.MkdirAll(p.cam.app.dir.Path("power"), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p.path(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(out.String())
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		p.solar, p.read = append(p.solar, newS...), append(p.read, newL...)
		p.sort()
	}
	return err
}

type historyItem struct {
	Time  int64  `json:"time"`
	Value string `json:"value"`
}

// history reads what Xiaomi stored about a property or event, newest first.
func (a *App) history(c *Camera, kind, key string, since int64) (all []historyItem, err error) {
	for end := time.Now().Unix(); end > since; {
		res, err := a.acc.call(c.region, "/user/get_user_device_data", map[string]any{
			"did": c.Did, "type": kind, "key": key, "time_start": since, "time_end": end, "limit": historyPage,
		})
		if err != nil {
			return nil, err
		}
		var page []historyItem
		if err = json.Unmarshal(res, &page); err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < historyPage {
			break
		}
		end = page[len(page)-1].Time - 1
	}
	return all, nil
}

// parseSolar decodes a solar-statistics event:
// [{"piid":23,"value":"time,level,mV,design mAh,charged mAh,minutes"}].
func parseSolar(value string) (out []solarLog) {
	var args []struct {
		Value string `json:"value"`
	}
	if json.Unmarshal([]byte(value), &args) != nil {
		return nil
	}
	for _, a := range args {
		f := strings.Split(a.Value, ",")
		if len(f) != 6 {
			continue
		}
		var n [6]int64
		ok := true
		for i := range f {
			v, err := strconv.ParseInt(strings.TrimSpace(f[i]), 10, 64)
			ok = ok && err == nil && v >= 0
			n[i] = v
		}
		if ok && n[0] > 0 {
			out = append(out, solarLog{n[0], int(n[1]), int(n[2]), int(n[4]), int(n[5])})
		}
	}
	return out
}

// collect fetches the camera's solar log and takes a battery reading.
func (p *powerLog) collect() error {
	c := p.cam
	if c.model == nil || !p.sync.TryLock() {
		return nil
	}
	defer p.sync.Unlock()
	oldest := time.Now().Add(-cloudKeeps).Unix()
	p.mu.Lock()
	p.load()
	since := oldest
	if n := len(p.solar); n > 0 {
		since = max(since, p.solar[n-1].Time-3600)
	}
	p.mu.Unlock()

	var solar []solarLog
	var read []reading
	var errs []error
	if c.model.solarEvent != "" {
		list, err := c.app.history(c, "event", c.model.solarEvent, since)
		errs = append(errs, err)
		for _, x := range list {
			solar = append(solar, parseSolar(x.Value)...)
		}
		// Changes of the charging state, for time spent on a cable.
		list, err = c.app.history(c, "prop", fmt.Sprintf("%d.%d", c.model.charging[0], c.model.charging[1]), since)
		errs = append(errs, err)
		for _, x := range list {
			var v []int
			if json.Unmarshal([]byte(x.Value), &v) == nil && len(v) == 1 {
				read = append(read, reading{x.Time, -1, v[0]})
			}
		}
	}
	level := prop{Did: c.Did, Siid: c.model.battery[0], Piid: c.model.battery[1]}
	state := prop{Did: c.Did, Siid: c.model.charging[0], Piid: c.model.charging[1]}
	got, err := c.app.readProps(c.region, []prop{level, state})
	errs = append(errs, err)
	if l, ok := got[level].(float64); ok {
		s, _ := got[state].(float64)
		read = append(read, reading{time.Now().Unix(), int(l), int(s)})
	}
	errs = append(errs, p.add(solar, read))
	err = errors.Join(errs...)
	p.mu.Lock()
	p.err = ""
	if err != nil {
		p.err = err.Error()
	}
	p.mu.Unlock()
	return err
}

// collectPower keeps the battery history going while the program runs.
func (a *App) collectPower() {
	tick := time.NewTicker(powerEvery)
	defer tick.Stop()
	for {
		a.collectAll()
		select {
		case <-tick.C:
		case <-a.quit:
			return
		}
	}
}

func (a *App) collectAll() {
	var wg sync.WaitGroup
	for _, c := range a.cameras() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.power.collect(); err != nil {
				log.Printf("%s: battery history: %v", c.Did, err)
			}
		}()
	}
	wg.Wait()
	a.publish("power", nil)
}

// powerDay sums up one day. Minutes is time spent charging from the sun.
type powerDay struct {
	Day     string  `json:"day"`
	Wh      float64 `json:"wh"`
	MilliAh int     `json:"mah"`
	Minutes int     `json:"minutes"`
	Low     int     `json:"low"` // battery range, -1 when unknown
	High    int     `json:"high"`
	Covered int     `json:"covered"` // minutes for which the state is known
}

type powerView struct {
	Logged bool       `json:"logged"` // the camera keeps its own solar log
	Now    *reading   `json:"now"`
	Volts  float64    `json:"volts,omitempty"`
	Days   []powerDay `json:"days"`
	Solar  []solarLog `json:"solar"`
	Levels []reading  `json:"levels"`
	Drain  float64    `json:"drain,omitempty"` // % per day while not charging
	Error  string     `json:"error,omitempty"`
}

func (p *powerLog) view() powerView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	v := powerView{
		Logged: p.cam.model != nil && p.cam.model.solarEvent != "",
		Solar:  append([]solarLog{}, p.solar...), Levels: []reading{}, Error: p.err,
	}
	for _, r := range p.read {
		if r.Level >= 0 {
			v.Levels = append(v.Levels, r)
		}
	}
	if n := len(v.Levels); n > 0 {
		v.Now = &v.Levels[n-1]
	}
	if n := len(p.solar); n > 0 {
		v.Volts = float64(p.solar[n-1].MilliV) / 1000
	}
	v.Days = powerDays(p.solar, v.Levels, v.Logged)
	v.Drain = drain(v.Levels)
	return v
}

func powerDays(solar []solarLog, levels []reading, logged bool) []powerDay {
	days := map[string]*powerDay{}
	at := func(t int64) *powerDay {
		k := time.Unix(t, 0).Format("2006-01-02")
		if days[k] == nil {
			days[k] = &powerDay{Day: k, Low: -1, High: -1}
		}
		return days[k]
	}
	level := func(t int64, l int) {
		d := at(t)
		if d.Low < 0 || l < d.Low {
			d.Low = l
		}
		d.High = max(d.High, l)
	}
	for _, s := range solar {
		d := at(s.Time)
		d.Wh += s.wh()
		d.MilliAh += s.MilliAh
		d.Minutes += s.Minutes
		level(s.Time, s.Level)
	}
	covered, sun := map[string]float64{}, map[string]float64{}
	for i, r := range levels {
		level(r.Time, r.Level)
		if i == 0 {
			continue
		}
		prev := levels[i-1]
		gap := r.Time - prev.Time
		if gap > int64(maxSampleGap/time.Second) {
			continue
		}
		k := time.Unix(prev.Time, 0).Format("2006-01-02")
		covered[k] += float64(gap) / 60
		if prev.State == chargeSolar {
			sun[k] += float64(gap) / 60
		}
	}
	out := []powerDay{}
	for k, d := range days {
		d.Wh = math.Round(d.Wh*1000) / 1000
		if logged {
			d.Covered = 24 * 60
		} else {
			d.Minutes, d.Covered = int(math.Round(sun[k])), int(math.Round(covered[k]))
		}
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out
}

// drain estimates the battery use per day from the last two weeks of readings
// taken while nothing charged the camera. 0 means not enough is known.
func drain(levels []reading) float64 {
	var used, hours float64
	since := time.Now().Add(-14 * 24 * time.Hour).Unix()
	for i := 1; i < len(levels); i++ {
		a, b := levels[i-1], levels[i]
		gap := b.Time - a.Time
		if a.Time < since || a.State == chargeSolar || a.State == chargeCable || b.State == chargeSolar ||
			b.State == chargeCable || b.Level > a.Level || gap > int64(maxSampleGap/time.Second) {
			continue
		}
		used += float64(a.Level - b.Level)
		hours += float64(gap) / 3600
	}
	if hours < 24 || used < 2 {
		return 0
	}
	return math.Round(used/hours*24*10) / 10
}
