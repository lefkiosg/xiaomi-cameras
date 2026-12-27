// Package app is the Xiaomi Cameras desktop application: camera sessions, live
// video, recordings, settings, and the local web interface.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"xiaomi-cameras/internal/micloud"
	"xiaomi-cameras/internal/miss"
	"xiaomi-cameras/internal/store"
)

const (
	pollEvery = 3 * time.Minute
	busyTries = 12
)

// busyWait is the pause before trying a base station again that was not free.
var busyWait = 15 * time.Second

type Prefs struct {
	Library      string `json:"library"`      // folder for clips, recordings and snapshots
	Archive      bool   `json:"archive"`      // copy new clips to the library
	ArchiveSince int64  `json:"archiveSince"` // unix time archiving was enabled
	Collect      bool   `json:"collect"`      // keep reading the batteries without a window
	Autostart    bool   `json:"autostart"`

	Notify      bool              `json:"notify"`              // alert about detections
	Kinds       []string          `json:"kinds"`               // of these kinds
	UnusualOnly bool              `json:"unusualOnly"`         // only at unusual times
	Health      bool              `json:"health"`              // alert about problems
	LowBattery  int               `json:"lowBattery"`          // %
	Addresses   map[string]string `json:"addresses,omitempty"` // by home, where the name in Mi Home is not the address
	Search      bool              `json:"search"`              // describe-and-find is set up

	Muted     []string `json:"muted"`  // cameras without detection alerts
	Snooze    int64    `json:"snooze"` // no detection alerts before this unix time
	Quiet     bool     `json:"quiet"`  // no detection alerts between these minutes of the day
	QuietFrom int      `json:"quietFrom"`
	QuietTo   int      `json:"quietTo"`
	KeepDays  int      `json:"keepDays"` // delete copied clips after this many days; 0 keeps them
}

type Camera struct {
	Did      string `json:"did"`
	Name     string `json:"name"`
	Model    string `json:"model"`
	Product  string `json:"product"`
	Online   bool   `json:"online"`
	Firmware string `json:"firmware"`
	BaseDid  string `json:"-"`
	BaseName string `json:"baseName,omitempty"`

	app       *App
	model     *model
	region    string
	channel   int           // on the base station's memory card
	channelOf *miss.Session // the session that told the channel
	gone      chan struct{} // closed when the camera was removed or paired anew
	liveLink  *link
	cardLink  *link
	live      *live
	clips     *clipStore
	rec       recorder
	saver     saver
	power     *powerLog
	detect    *detectLog
	vectors   *vectorStore
	soon      delayed
	place     place

	baseOnline bool // also true without a base station
	alertMu    sync.Mutex
	alerted    map[kindSet]int64 // when each kind last caused an alert
}

type App struct {
	dir    store.Dir // settings and the session
	cache  store.Dir
	acc    *account
	search *searcher
	marks  *marks
	films  *filmMaker
	rules  *ruler
	alert  func(title, body, to string) // shows a notification

	finding sync.Mutex // one search for cameras at a time

	mu       sync.Mutex
	pref     Prefs
	cams     []*Camera
	links    map[string]*link // by device, so that nothing connects to it twice
	looked   time.Time        // last search for cameras
	status   map[string]*Status
	listErr  string
	problems []problem
	routes   map[string]route
	folders  map[string]string // of each camera in the library
	shown    map[string]string // names in Mi Home; guarded by finding
	misses   int               // failed tries to reach Xiaomi in a row
	told     bool              // the user knows about it
	subs     map[chan event]struct{}

	quit chan struct{}
	once sync.Once
}

type event struct {
	Type string `json:"type"`
	Data any    `json:"data,omitempty"`
}

type route struct {
	Name string    `json:"name"`
	When time.Time `json:"when"`
}

func New(dir, cache store.Dir, defaultLibrary string) *App {
	a := &App{
		dir: dir, cache: cache, acc: &account{dir: dir},
		status: map[string]*Status{}, routes: map[string]route{}, links: map[string]*link{},
		folders: map[string]string{}, shown: map[string]string{},
		subs: map[chan event]struct{}{}, quit: make(chan struct{}),
	}
	a.alert, a.marks = a.notify, &marks{app: a}
	if full {
		a.search = newSearcher(a)
	}
	a.films, a.rules = &filmMaker{app: a}, newRuler(a)
	_ = dir.LoadJSON("settings.json", &a.pref)
	_ = dir.LoadJSON("routes.json", &a.routes)
	_ = dir.LoadJSON("problems.json", &a.problems)
	_ = dir.LoadJSON("folders.json", &a.folders)
	if a.folders == nil {
		a.folders = map[string]string{}
	}
	if a.pref.Library == "" {
		a.pref.Library = defaultLibrary
	}
	if a.pref.Kinds == nil {
		a.pref.Kinds = slices.Clone(kindNames)
	}
	if a.pref.LowBattery == 0 {
		a.pref.LowBattery = 20
	}
	if a.pref.Muted == nil {
		a.pref.Muted = []string{}
	}
	if a.pref.QuietFrom == a.pref.QuietTo { // a useful start
		a.pref.QuietFrom, a.pref.QuietTo = 8*60, 18*60
	}
	return a
}

// Run signs in with the saved session and then watches for new clips.
func (a *App) Run() {
	go trimCache(a.cache.Path("thumbs"), maxThumbCache)
	for wait := 5 * time.Second; ; wait = min(wait*2, 2*time.Minute) {
		err := a.acc.restore()
		if err == nil {
			a.refreshCameras()
			break
		}
		if errors.Is(err, errSignedOut) {
			break
		}
		if a.acc.refused() {
			a.reached(false)
		}
		a.setListErr("Could not sign in to Xiaomi: " + err.Error())
		select {
		case <-a.quit:
			return
		case <-time.After(wait):
		}
		if _, err = a.acc.get(); err == nil {
			break // signed in from the window meanwhile
		}
	}
	a.publish("state", nil)
	go a.collectPower()
	go a.watch()
	go a.watchHealth()
	if full {
		go a.search.index()
	}
	go a.tidy()
	go a.rules.loop()
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for {
		if p := a.prefs(); p.Archive {
			a.pollClips(p)
		}
		select {
		case <-a.quit:
			return
		case <-tick.C:
		}
	}
}

// Quit finishes recordings and ends the program.
func (a *App) Quit() {
	a.once.Do(func() {
		a.films.stop()
		off := make(chan struct{})
		go func() {
			a.rules.end(true) // a light must not stay on
			close(off)
		}()
		select {
		case <-off:
		case <-time.After(6 * time.Second):
		}
		for _, c := range a.cameras() {
			_, _ = c.stopRecording()
		}
		a.disconnect(a.cameras())
		close(a.quit)
	})
}

// disconnect stops all streams and closes the sessions, within a few seconds.
func (a *App) disconnect(cams []*Camera) {
	used := map[*link]bool{} // by the cameras that stay
	for _, c := range a.cameras() {
		if !slices.Contains(cams, c) {
			used[c.liveLink], used[c.cardLink] = true, true
		}
	}
	a.mu.Lock()
	for _, c := range cams {
		for _, l := range []*link{c.liveLink, c.cardLink} {
			if !used[l] {
				l.gone.Store(true)
				if a.links[l.key()] == l {
					delete(a.links, l.key())
				}
			}
		}
	}
	a.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for _, c := range cams {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c.saver.clear()
				c.live.shutdown()
				for _, l := range []*link{c.liveLink, c.cardLink} {
					l.forget(c.live)
					if !used[l] {
						l.close()
					}
				}
			}()
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

func (a *App) Done() <-chan struct{} { return a.quit }

// Busy reports work that should go on without a window.
func (a *App) Busy() bool {
	if p := a.prefs(); p.Archive || p.Collect || p.Notify || p.Health || a.rules.active() || a.films.state().Busy {
		return true
	}
	for _, c := range a.cameras() {
		if c.rec.active() || c.saver.pending() > 0 {
			return true
		}
	}
	return false
}

// streaming reports whether somebody watches live or clips are being copied.
func (a *App) streaming() bool {
	for _, c := range a.cameras() {
		if c.live.active() || c.saver.pending() > 0 {
			return true
		}
	}
	return false
}

// sleep waits, and reports false when the program ends.
func (a *App) sleep(d time.Duration) bool {
	select {
	case <-a.quit:
		return false
	case <-time.After(d):
		return true
	}
}

func (a *App) Watched() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.subs) > 0
}

func (a *App) prefs() Prefs {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.pref
	p.Kinds, p.Muted = slices.Clone(p.Kinds), slices.Clone(p.Muted)
	p.Addresses = maps.Clone(p.Addresses)
	return p
}

func (a *App) setPrefs(p Prefs) error {
	old := a.prefs()
	p.Library = strings.TrimSpace(p.Library)
	if !filepath.IsAbs(p.Library) {
		return errors.New("choose a full folder path, such as D:\\Cameras")
	}
	if err := os.MkdirAll(p.Library, 0o700); err != nil {
		return err
	}
	if p.LowBattery < 5 || p.LowBattery > 90 {
		return errors.New("choose a battery level between 5 and 90%")
	}
	if err := p.checkNew(); err != nil {
		return err
	}
	p.ArchiveSince = old.ArchiveSince
	if p.Archive && !old.Archive {
		p.ArchiveSince = time.Now().Unix()
	}
	if p.Autostart != old.Autostart {
		if err := setAutostart(p.Autostart); err != nil {
			return err
		}
	}
	if err := a.dir.SaveJSON("settings.json", p); err != nil {
		return err
	}
	a.mu.Lock()
	a.pref = p
	a.mu.Unlock()
	a.publish("state", nil)
	return nil
}

func (a *App) publish(kind string, data any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for ch := range a.subs {
		select {
		case ch <- event{kind, data}:
		default:
		}
	}
}

func (a *App) subscribe() (chan event, func()) {
	ch := make(chan event, 64)
	a.mu.Lock()
	a.subs[ch] = struct{}{}
	stale := time.Since(a.looked) > time.Minute
	a.mu.Unlock()
	if stale { // a window was opened
		a.lookAgain()
	}
	return ch, func() {
		a.mu.Lock()
		delete(a.subs, ch)
		a.mu.Unlock()
	}
}

func (a *App) setListErr(s string) {
	a.mu.Lock()
	a.listErr = s
	a.mu.Unlock()
	a.publish("state", nil)
}

func (a *App) cameras() []*Camera {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]*Camera(nil), a.cams...)
}

func (a *App) camera(did string) *Camera {
	for _, c := range a.cameras() {
		if c.Did == did {
			return c
		}
	}
	return nil
}

func isBase(model string) bool {
	return model == "midr.camera.bw400b" || model == "midr.camera.bw300c"
}

// found is the outcome of a search for cameras.
type found struct {
	Count   int      `json:"count"`
	Added   []string `json:"added"` // also cameras paired with another base station
	Removed []string `json:"removed"`
}

// lookAgain searches for cameras in the background, for example because one
// could not be reached: it may have been reset, replaced or moved.
func (a *App) lookAgain() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Since(a.looked) < 30*time.Second {
		return
	}
	a.looked = time.Now()
	go a.refreshCameras()
}

// refreshCameras reports whether Xiaomi answered.
func (a *App) refreshCameras() bool {
	_, err := a.findCameras()
	return err == nil
}

// findCameras reloads the device list. Only what changed is connected anew.
func (a *App) findCameras() (found, error) {
	a.finding.Lock()
	defer a.finding.Unlock()
	a.mu.Lock()
	a.looked = time.Now()
	a.mu.Unlock()
	var list []*micloud.Device
	var failed []string
	err := a.acc.do(func(c *micloud.Cloud) (e error) {
		list, failed, e = c.Devices()
		return e
	})
	if err != nil {
		if !errors.Is(err, errSignedOut) {
			a.setListErr("Could not load your cameras: " + err.Error())
		}
		return found{}, err
	}
	if len(list) == 0 && len(a.cameras()) > 0 {
		// A hiccup must not end live views and recordings.
		return found{}, errors.New("Xiaomi returned an empty device list. Try again in a moment")
	}
	a.translate(list)
	f := a.setDevices(list, failed)
	a.refreshPlaces()
	a.refreshStatus()
	return f, nil
}

// setDevices brings the cameras in line with the account. Cameras of regions
// that failed to answer stay as they are.
func (a *App) setDevices(list []*micloud.Device, failed []string) found {
	bases := map[string]*micloud.Device{}
	for _, d := range list {
		if isBase(d.Model) {
			bases[d.Did] = d
		}
		a.moved(d)
	}
	old := a.cameras()
	out := found{Added: []string{}, Removed: []string{}}
	cams := []*Camera{}
	for _, d := range list {
		if !d.IsCamera() || isBase(d.Model) {
			continue
		}
		c := a.camera(d.Did)
		base := bases[d.ParentID]
		if base == nil && d.Model == "midr.camera.bw300" {
			did, err := a.pairedBase(d)
			if err != nil && c != nil {
				did = c.BaseDid // unknown is not a change
			}
			base = bases[did]
		}
		baseDid := ""
		if base != nil {
			baseDid = base.Did
		}
		if c != nil && c.BaseDid == baseDid && c.region == d.Region {
			a.mu.Lock()
			c.Name, c.Online, c.Firmware = d.Name, d.Online, d.Extra.Firmware
			c.baseOnline = true
			if base != nil {
				c.BaseName, c.baseOnline = base.Name, base.Online
			}
			a.mu.Unlock()
		} else {
			c = a.newCamera(d, base)
			out.Added = append(out.Added, d.Name)
		}
		cams = append(cams, c)
	}
	var gone []*Camera
	for _, c := range old {
		if slices.Contains(cams, c) {
			continue
		}
		same := slices.ContainsFunc(cams, func(x *Camera) bool { return x.Did == c.Did })
		if !same && slices.Contains(failed, c.region) {
			cams = append(cams, c)
			continue
		}
		gone = append(gone, c)
		if !same {
			out.Removed = append(out.Removed, c.Name)
		}
	}
	sort.SliceStable(cams, func(i, j int) bool { return cams[i].Name < cams[j].Name })
	out.Count = len(cams)
	a.mu.Lock()
	a.cams, a.listErr = cams, ""
	for _, c := range gone {
		delete(a.status, c.Did)
	}
	a.mu.Unlock()
	for _, c := range cams {
		a.folder(c) // settle it before anyone renames the camera
	}
	a.retire(gone)
	a.publish("state", nil)
	return out
}

// retire ends everything that still uses cameras which are no longer listed.
// The caller holds a.finding.
func (a *App) retire(cams []*Camera) {
	for _, c := range cams {
		log.Printf("%s: removed", c.Did)
		_, _ = c.stopRecording()
		close(c.gone)
	}
	a.disconnect(cams)
}

// moved notes a device's new address on the local network.
func (a *App) moved(d *micloud.Device) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l := a.links[(&link{did: d.Did}).key()]
	if l != nil && d.IP != "" && l.host != d.IP {
		l.host = d.IP
		delete(a.routes, d.Did) // the local network is worth a try again
	}
}

func (c *Camera) removed() bool {
	select {
	case <-c.gone:
		return true
	default:
		return false
	}
}

// pairedBase asks a BW300 which base station it belongs to; the device list
// does not say.
func (a *App) pairedBase(d *micloud.Device) (string, error) {
	p := prop{Did: d.Did, Siid: 12, Piid: 26}
	got, err := a.readProps(d.Region, []prop{p})
	if err != nil {
		return "", err
	}
	s, ok := got[p].(string) // "midr.camera.bw300c;<did>"
	if !ok {
		return "", errors.New("the camera did not say")
	}
	_, did, _ := strings.Cut(s, ";")
	return did, nil
}

// linkTo returns the one link to a device. These accept a single session, so
// cameras behind the same base station share it.
func (a *App) linkTo(d *micloud.Device, host string, wake bool) *link {
	l := &link{app: a, did: d.Did, region: d.Region, host: host, wake: wake}
	a.mu.Lock()
	defer a.mu.Unlock()
	if have := a.links[l.key()]; have != nil && have.region == d.Region {
		return have
	}
	a.links[l.key()] = l
	return l
}

func (a *App) newCamera(d, base *micloud.Device) *Camera {
	c := &Camera{
		Did: d.Did, Name: d.Name, Model: d.Model, Product: d.Model, Online: d.Online, Firmware: d.Extra.Firmware,
		app: a, model: models[d.Model], region: d.Region, gone: make(chan struct{}),
	}
	c.live, c.clips = newLive(c), &clipStore{cam: c, busy: make(chan struct{}, 1)}
	c.rec.cam, c.saver.cam, c.power = c, c, &powerLog{cam: c}
	c.vectors = &vectorStore{cam: c}
	c.detect, c.alerted, c.baseOnline = &detectLog{cam: c}, map[kindSet]int64{}, base == nil || base.Online
	if c.model != nil {
		c.Product = c.model.name
	}
	switch {
	case base == nil:
		c.liveLink = a.linkTo(d, d.IP, false)
		c.cardLink = c.liveLink
	case c.model != nil && c.model.direct:
		c.liveLink = a.linkTo(d, "", true) // on the base station's private network
		c.cardLink = a.linkTo(base, base.IP, false)
	default:
		c.liveLink = a.linkTo(base, base.IP, false)
		c.cardLink = c.liveLink
	}
	if base != nil {
		c.BaseDid, c.BaseName = base.Did, base.Name
	}
	c.liveLink.handle(c.live)
	c.clips.load()
	return c
}

func (a *App) refreshStatus() {
	var wg sync.WaitGroup
	for _, c := range a.cameras() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := c.readStatus()
			if err != nil {
				log.Printf("%s: status: %v", c.Did, err)
				return
			}
			a.mu.Lock()
			if old := a.status[c.Did]; old != nil && s.Battery == nil {
				s.Battery, s.Charging = old.Battery, old.Charging // sleeping cameras do not always report it
			}
			a.status[c.Did] = s
			a.mu.Unlock()
		}()
	}
	wg.Wait()
	a.publish("state", nil)
}

// pollClips looks for new clips, announces them and archives them.
func (a *App) pollClips(p Prefs) {
	var wg sync.WaitGroup
	for _, c := range a.cameras() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.pollCamera(c, p)
		}()
	}
	wg.Wait()
}

func (a *App) pollCamera(c *Camera, p Prefs) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := c.clips.refresh(ctx, true); err != nil {
		log.Printf("%s: looking for new clips: %v", c.Did, err)
		return
	}
	if p.Archive {
		c.archive(max(p.ArchiveSince, p.keepSince(time.Now())))
	}
}

func (c *Camera) archive(since int64) {
	if diskFree(c.app.prefs().Library) < copyReserve {
		return // the window says so
	}
	saved := c.clips.library()
	var want []int64
	for _, x := range c.clips.onCard() {
		if _, ok := saved[x.Start]; !ok && x.Start+int64(x.Duration) >= since && !c.saver.gaveUp(x.Start) &&
			!c.app.marks.get(c.Did, x.Start).Dropped {
			want = append(want, x.Start)
		}
	}
	c.saver.add(want)
}

func (m *model) has(key string) bool {
	return slices.ContainsFunc(m.controls, func(x control) bool { return x.Key == key })
}

type cameraView struct {
	*Camera
	Place     place   `json:"place"`
	Status    *Status `json:"status,omitempty"`
	Recording int64   `json:"recording,omitempty"` // unix time it began
	Saving    int     `json:"saving,omitempty"`
	Light     bool    `json:"light"` // has one
}

func (a *App) state() map[string]any {
	_, err := a.acc.get()
	refused := a.acc.refused()
	saving := 0
	cams := []json.RawMessage{}
	for _, c := range a.cameras() {
		rec, left := c.rec.since(), c.saver.pending()
		saving += left
		a.mu.Lock()
		b, _ := json.Marshal(cameraView{c, c.place, a.status[c.Did], rec, left, c.model.has("light")})
		a.mu.Unlock()
		cams = append(cams, b)
	}
	var search searchState
	if full {
		search = a.search.state()
	}
	p := a.prefs()
	full := (p.Archive || saving > 0) && diskFree(p.Library) < copyReserve
	a.mu.Lock()
	defer a.mu.Unlock()
	trouble := a.listErr
	if trouble == "" && full {
		trouble = "Not copying clips, because the disk is almost full"
	}
	return map[string]any{"edition": Edition, "film": a.films.state(), "search": search, "signedIn": err == nil && !refused, "looking": a.cams == nil, "restoring": err != nil && a.listErr != "" && !refused, "cameras": cams, "prefs": a.pref, "problems": append([]problem{}, a.problems...), "error": trouble}
}

// saver copies clips to the library one after another.
type saver struct {
	cam    *Camera
	mu     sync.Mutex
	queue  []int64
	cancel context.CancelFunc
	failed map[int64]int
}

func (s *saver) pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue)
}

func (s *saver) gaveUp(start int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed[start] >= 3
}

func (s *saver) add(starts []int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	have := map[int64]bool{}
	for _, x := range s.queue {
		have[x] = true
	}
	for _, x := range starts {
		if !have[x] {
			have[x] = true
			s.queue = append(s.queue, x)
		}
	}
	if s.cancel == nil && len(s.queue) > 0 {
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel = cancel
		go s.run(ctx)
	}
}

func (s *saver) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue = nil
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *saver) run(ctx context.Context) {
	var failures, waits int
	var full error
	for {
		s.mu.Lock()
		if len(s.queue) == 0 || ctx.Err() != nil {
			s.cancel = nil
			again := len(s.queue) > 0 // added right after a cancel
			rest := s.queue
			if again {
				s.queue = nil
			}
			s.mu.Unlock()
			if again {
				s.add(rest)
			}
			s.cam.app.publish("saving", map[string]any{"did": s.cam.Did, "left": s.pending(), "failed": failures, "full": full != nil})
			return
		}
		start := s.queue[0]
		s.mu.Unlock()

		_, err := s.cam.clips.video(ctx, start, true)
		// A base station that is busy or out of reach says nothing about the clip.
		away := errors.As(err, new(unreachable))
		if away && waits < busyTries && ctx.Err() == nil {
			waits++
			log.Printf("%s: saving waits: %v", s.cam.Did, err)
			select {
			case <-ctx.Done():
			case <-time.After(busyWait):
			}
			continue
		}

		s.mu.Lock()
		if errors.Is(err, errDiskFull) || away && ctx.Err() == nil {
			if errors.Is(err, errDiskFull) {
				full = err
			}
			log.Printf("%s: %d clips not saved: %v", s.cam.Did, len(s.queue), err)
			failures += len(s.queue)
			s.queue = nil
			s.mu.Unlock()
			continue
		}
		if err == nil {
			waits = 0
		}
		if len(s.queue) > 0 && s.queue[0] == start {
			s.queue = s.queue[1:]
		}
		if err != nil && ctx.Err() == nil {
			failures++
			if s.failed == nil {
				s.failed = map[int64]int{}
			}
			s.failed[start]++
			log.Printf("%s: saving clip %d: %v", s.cam.Did, start, err)
		}
		left := len(s.queue)
		s.mu.Unlock()
		s.cam.app.publish("saving", map[string]any{"did": s.cam.Did, "left": left, "failed": failures})
	}
}

func (a *App) saveSnapshot(c *Camera, jpeg []byte) (string, error) {
	if len(jpeg) < 4 || jpeg[0] != 0xff || jpeg[1] != 0xd8 {
		return "", errors.New("not a JPEG picture")
	}
	path := filepath.Join(a.folder(c), "Snapshots",
		fmt.Sprintf("%s.jpg", time.Now().Format("2006-01-02 15-04-05.000")))
	return path, store.WriteFile(path, jpeg)
}

// lastRoute is how a device was last reached, if that is recent enough to skip
// trying the local network again.
func (a *App) lastRoute(did string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r := a.routes[did]; time.Since(r.When) < 24*time.Hour {
		return r.Name
	}
	return ""
}

func (a *App) setRoute(did, name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r := a.routes[did]; r.Name == name && time.Since(r.When) < 24*time.Hour {
		return
	}
	a.routes[did] = route{name, time.Now()}
	_ = a.dir.SaveJSON("routes.json", a.routes)
}
