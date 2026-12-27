package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"math/bits"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	watchEvery = 20 * time.Second // one small request for all cameras; does not wake them
	idleEvery  = 10 * time.Minute // when nobody waits for alerts
	freshFor   = 10 * time.Minute // older detections are history, not news
	quietFor   = 2 * time.Minute  // one alert per camera and kind in this time

	unusualDays  = 28 // days to compare a detection with
	unusualNeeds = 14 // days of history needed before calling anything unusual
)

// kindSet holds what the camera recognised, one bit per entry of kindNames.
type kindSet uint8

const (
	person kindSet = 1 << iota
	vehicle
	pet
	parcel
)

var kindNames = []string{"person", "vehicle", "pet", "package"}

func (k kindSet) names() []string {
	out := []string{}
	for i, n := range kindNames {
		if k&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return out
}

func (k kindSet) MarshalJSON() ([]byte, error) { return json.Marshal(k.names()) }

func (k *kindSet) UnmarshalJSON(b []byte) error {
	var names []string
	if err := json.Unmarshal(b, &names); err != nil {
		return err
	}
	*k = 0
	for _, n := range names {
		if i := slices.Index(kindNames, n); i >= 0 {
			*k |= 1 << i
		}
	}
	return nil
}

type detection struct {
	Time    int64   `json:"t"`
	Kind    kindSet `json:"-"` // exactly one
	Name    string  `json:"k"`
	Unusual bool    `json:"u,omitempty"`
}

// detectLog is the permanent record of what one camera recognised. Xiaomi
// deletes its own after about 90 days. The file holds "time,kind" lines.
type detectLog struct {
	cam *Camera

	sync   sync.Mutex // one collection at a time
	mu     sync.Mutex
	loaded bool
	list   []detection
	done   kindSet // kinds whose history has been fetched since the start
	err    string
}

func (d *detectLog) path() string { return d.cam.app.dir.Path("detections", d.cam.Did+".csv") }

// load reads the file once. Callers hold mu.
func (d *detectLog) load() {
	if d.loaded {
		return
	}
	d.loaded = true
	f, err := os.Open(d.path())
	if err != nil {
		return
	}
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		at, name, _ := strings.Cut(strings.TrimSpace(sc.Text()), ",")
		t, err := strconv.ParseInt(at, 10, 64)
		if i := slices.Index(kindNames, name); err == nil && i >= 0 {
			d.list = append(d.list, detection{Time: t, Kind: 1 << i, Name: name})
		}
	}
	d.sort()
}

func (d *detectLog) sort() {
	sort.Slice(d.list, func(i, j int) bool {
		a, b := d.list[i], d.list[j]
		return a.Time < b.Time || a.Time == b.Time && a.Kind < b.Kind
	})
	d.list = slices.Compact(d.list)
}

// add stores the detections that are new and returns them, oldest first.
func (d *detectLog) add(list []detection) ([]detection, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.load()
	have := map[detection]bool{}
	for _, x := range d.list {
		have[x] = true
	}
	var added []detection
	var out strings.Builder
	for _, x := range list {
		if !have[x] {
			have[x] = true
			added = append(added, x)
			fmt.Fprintf(&out, "%d,%s\n", x.Time, x.Name)
		}
	}
	if len(added) == 0 {
		return nil, nil
	}
	if err := os.MkdirAll(d.cam.app.dir.Path("detections"), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(d.path(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.WriteString(out.String())
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, err
	}
	d.list = append(d.list, added...)
	d.sort()
	sort.Slice(added, func(i, j int) bool { return added[i].Time < added[j].Time })
	return added, nil
}

// last is the time of the newest known detection of a kind.
func (d *detectLog) last(k kindSet) int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.load()
	for i := len(d.list) - 1; i >= 0; i-- {
		if d.list[i].Kind == k {
			return d.list[i].Time
		}
	}
	return 0
}

func (d *detectLog) all() ([]detection, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.load()
	return append([]detection{}, d.list...), d.err
}

// fetch copies new entries of Xiaomi's log. latest holds the time of the
// newest entry per kind, so that kinds without news need no request.
func (d *detectLog) fetch(latest map[kindSet]int64) ([]detection, error) {
	d.sync.Lock()
	defer d.sync.Unlock()
	oldest := time.Now().Add(-cloudKeeps).Unix()
	var got []detection
	var failed error
	for key, k := range d.cam.model.detect {
		last := d.last(k)
		d.mu.Lock()
		first := d.done&k == 0
		d.mu.Unlock()
		if latest[k] <= last || latest[k] < oldest {
			continue
		}
		since := max(oldest, last+1)
		if first { // an earlier run may have missed late entries
			since = max(oldest, last-24*3600)
		}
		list, err := d.cam.app.history(d.cam, "event", key, since)
		if err != nil {
			failed = err
			continue
		}
		for _, x := range list {
			got = append(got, detection{Time: x.Time, Kind: k, Name: k.names()[0]})
		}
		d.mu.Lock()
		d.done |= k
		d.mu.Unlock()
	}
	added, err := d.add(got)
	if err == nil {
		err = failed
	}
	d.mu.Lock()
	if d.err = ""; err != nil {
		d.err = err.Error()
	}
	d.mu.Unlock()
	return added, err
}

// clipKinds tells what was recognised during a clip. The entry usually comes a
// few seconds after the clip begins. list is sorted by time.
func clipKinds(list []detection, start int64, duration int) (k kindSet) {
	i := sort.Search(len(list), func(i int) bool { return list[i].Time >= start-2 })
	for ; i < len(list) && list[i].Time <= start+int64(duration)+3; i++ {
		k |= list[i].Kind
	}
	return k
}

// markUnusual flags detections at a time of day when the same kind was seen,
// within an hour either way, on at most one of the 28 days before.
func markUnusual(list []detection, from int) {
	if len(list) == 0 {
		return
	}
	for i := max(0, from); i < len(list); i++ {
		x := &list[i]
		if x.Time-list[0].Time < unusualNeeds*86400 {
			continue
		}
		at := time.Unix(x.Time, 0)
		var days uint32
		for j := i - 1; j >= 0; j-- {
			o := list[j]
			ago := x.Time - o.Time
			if ago > unusualDays*86400+3600 {
				break
			}
			if o.Kind != x.Kind || ago < 12*3600 { // the same visit does not count
				continue
			}
			t := time.Unix(o.Time, 0)
			diff := (at.Hour()-t.Hour())*60 + at.Minute() - t.Minute()
			if diff < 0 {
				diff = -diff
			}
			if min(diff, 24*60-diff) <= 60 {
				days |= 1 << uint((ago+12*3600)/86400)
			}
		}
		x.Unusual = bits.OnesCount32(days) <= 1
	}
}

// watch looks for detections until the program ends.
func (a *App) watch() {
	for {
		a.checkDetections()
		p := a.prefs()
		wait := idleEvery
		if p.Notify || p.Archive || a.Watched() || a.rules.active() {
			wait = watchEvery
		}
		for end := time.Now().Add(wait); time.Now().Before(end); {
			select {
			case <-a.quit:
				return
			case <-time.After(min(watchEvery, time.Until(end))):
			}
			if a.Watched() {
				break
			}
		}
	}
}

func (a *App) checkDetections() {
	regions := map[string][]*Camera{}
	for _, c := range a.cameras() {
		if c.model != nil && len(c.model.detect) > 0 {
			regions[c.region] = append(regions[c.region], c)
		}
	}
	for region, cams := range regions {
		latest, err := a.latestDetections(region, cams)
		if err != nil {
			log.Printf("looking for detections: %v", err)
			continue
		}
		for _, c := range cams {
			added, err := c.detect.fetch(latest[c.Did])
			if err != nil {
				log.Printf("%s: detections: %v", c.Did, err)
			}
			if len(added) > 0 {
				a.detected(c, added)
			}
		}
	}
}

// latestDetections asks for the newest entry of every kind, in one request.
func (a *App) latestDetections(region string, cams []*Camera) (map[string]map[kindSet]int64, error) {
	type ask struct {
		Did   string   `json:"did"`
		Props []string `json:"props"`
	}
	var want []ask
	for _, c := range cams {
		q := ask{Did: c.Did}
		for key := range c.model.detect {
			q.Props = append(q.Props, "event."+key)
		}
		want = append(want, q)
	}
	res, err := a.acc.call(region, "/v2/device/batchgetdatas", want)
	if err != nil {
		return nil, err
	}
	var got map[string]map[string]*struct {
		Time int64 `json:"timestamp"`
	}
	if err = json.Unmarshal(res, &got); err != nil {
		return nil, err
	}
	out := map[string]map[kindSet]int64{}
	for _, c := range cams {
		out[c.Did] = map[kindSet]int64{}
		for key, k := range c.model.detect {
			if x := got[c.Did]["event."+key]; x != nil {
				out[c.Did][k] = x.Time
			}
		}
	}
	return out, nil
}

// detected tells the window and, when asked to, the user.
func (a *App) detected(c *Camera, added []detection) {
	last := added[len(added)-1]
	a.publish("detections", map[string]any{"did": c.Did, "count": len(added)})
	if time.Since(time.Unix(last.Time, 0)) > freshFor {
		return
	}
	p := a.prefs()
	if p.Archive || a.Watched() {
		// The clip is complete by then, so list it (and copy it) early.
		c.soon.Do(100*time.Second, func() { a.pollCamera(c, a.prefs()) })
	}
	list, _ := c.detect.all()
	if full {
		markUnusual(list, len(list)-len(added)-50)
	}
	news := []detection{}
	for _, x := range list[max(0, len(list)-len(added)-50):] {
		if slices.ContainsFunc(added, func(y detection) bool { return y.Time == x.Time && y.Kind == x.Kind }) {
			news = append(news, x)
		}
	}
	a.rules.seen(c, news)
	if !p.Notify || p.silent(c.Did, time.Now()) {
		return
	}
	var fresh kindSet
	var at int64
	odd := false
	c.alertMu.Lock()
	for _, x := range news {
		if time.Since(time.Unix(x.Time, 0)) > freshFor || !slices.Contains(p.Kinds, x.Name) || full && p.UnusualOnly && !x.Unusual ||
			x.Time-c.alerted[x.Kind] < int64(quietFor/time.Second) {
			continue
		}
		c.alerted[x.Kind] = x.Time
		fresh, at, odd = fresh|x.Kind, x.Time, odd || x.Unusual
	}
	c.alertMu.Unlock()
	if fresh == 0 {
		return
	}
	title, body := alertText(c.name(), fresh, at, odd)
	log.Printf("%s: %s alert %d s after the detection", c.Did, strings.Join(fresh.names(), ", "), time.Now().Unix()-at)
	a.alert(title, body, fmt.Sprintf("clips/%s/%d", c.Did, at))
}

func alertText(camera string, k kindSet, at int64, unusual bool) (title, body string) {
	what := strings.Join(k.names(), " and ")
	title = strings.ToUpper(what[:1]) + what[1:] + " at " + camera
	body = "Seen at " + time.Unix(at, 0).Format("15:04:05") + "."
	if unusual {
		body += " Unusual for this time of day."
	}
	return title, body
}

// delayed runs a function later, once, however often it is asked to.
type delayed struct {
	mu   sync.Mutex
	busy bool
}

func (d *delayed) Do(wait time.Duration, f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.busy {
		return
	}
	d.busy = true
	time.AfterFunc(wait, func() {
		d.mu.Lock()
		d.busy = false
		d.mu.Unlock()
		f()
	})
}
