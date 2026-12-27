package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	ruleFresh   = 3 * time.Minute // acting on older detections makes no sense
	ruleAgain   = 2 * time.Minute // alerts and web requests of one rule
	maxRules    = 50
	maxRuleTime = 30 // minutes
)

// ruleAction is something a rule does. The siren is left out on purpose: a
// wrong detection at night must not wake the neighbours.
type ruleAction struct {
	Do      string `json:"do"`            // light, record, alert, web
	Did     string `json:"did,omitempty"` // empty: the camera that saw it
	Minutes int    `json:"minutes,omitempty"`
	URL     string `json:"url,omitempty"`
}

type rule struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	On      bool         `json:"on"`
	Dids    []string     `json:"dids"`  // empty: any camera
	Kinds   []string     `json:"kinds"` // empty: anything
	From    int          `json:"from"`  // minutes of the day; From == To: always
	To      int          `json:"to"`
	Unusual bool         `json:"unusual"`
	Then    []ruleAction `json:"then"`
}

func (r *rule) check() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 80 {
		return errors.New("give the rule a name of up to 80 letters")
	}
	if r.ID == "" || len(r.ID) > 40 {
		return errors.New("the rule has no number")
	}
	if r.From < 0 || r.From >= dayMinutes || r.To < 0 || r.To >= dayMinutes {
		return errors.New("choose a time between 00:00 and 23:59")
	}
	for _, k := range r.Kinds {
		if !slices.Contains(kindNames, k) {
			return errors.New("unknown kind of detection")
		}
	}
	if len(r.Then) == 0 {
		return fmt.Errorf("“%s” does nothing yet: add an action", r.Name)
	}
	for _, x := range r.Then {
		switch x.Do {
		case "alert":
		case "light", "record":
			if x.Minutes < 1 || x.Minutes > maxRuleTime {
				return fmt.Errorf("choose between 1 and %d minutes", maxRuleTime)
			}
		case "web":
			u, err := url.Parse(x.URL)
			if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
				return errors.New("enter a full web address that begins with https:// or http://")
			}
		default:
			return errors.New("unknown action")
		}
	}
	return nil
}

func (r *rule) fits(did string, x detection) bool {
	return r.On && (len(r.Dids) == 0 || slices.Contains(r.Dids, did)) && (len(r.Kinds) == 0 || slices.Contains(r.Kinds, x.Name)) &&
		(!r.Unusual || x.Unusual) && (r.From == r.To || Prefs{Quiet: true, QuietFrom: r.From, QuietTo: r.To}.silent("", time.Unix(x.Time, 0)))
}

// timed is a light or a recording a rule switched on and has to end.
type timed struct {
	Did   string `json:"did"`
	Do    string `json:"do"`
	Until int64  `json:"until"`
	Since int64  `json:"since,omitempty"` // which recording, as the user may have begun another
}

type ruleRun struct {
	Time int64  `json:"time"`
	Text string `json:"text"`
	Bad  bool   `json:"bad"`
}

type ruler struct {
	app *App
	now func() time.Time

	mu     sync.Mutex
	loaded bool
	rules  []rule
	last   map[string]ruleRun   // by rule, for the window
	quiet  map[string]time.Time // when a rule last alerted or called the web
	timed  []timed
	acting sync.Mutex // one change of a light or recording at a time

	set    func(c *Camera, on bool) error // the light
	lit    func(c *Camera) (bool, error)
	record func(c *Camera, on bool) error
}

func newRuler(a *App) *ruler {
	return &ruler{app: a, now: time.Now, last: map[string]ruleRun{}, quiet: map[string]time.Time{},
		set: func(c *Camera, on bool) error { return c.setControl("light", on) },
		lit: func(c *Camera) (bool, error) {
			list, err := c.controls()
			for _, x := range list {
				if on, ok := x.Value.(bool); ok && x.Key == "light" {
					return on, err
				}
			}
			if err == nil {
				err = errors.New("the camera has no light")
			}
			return false, err
		},
		record: func(c *Camera, on bool) error {
			if on {
				return c.startRecording()
			}
			_, err := c.stopRecording()
			return err
		}}
}

// load reads the files once. Callers hold mu.
func (r *ruler) load() {
	if !r.loaded {
		r.loaded = true
		_ = r.app.dir.LoadJSON("rules.json", &r.rules)
		_ = r.app.dir.LoadJSON("rules-running.json", &r.timed)
	}
}

func (r *ruler) all() ([]rule, map[string]ruleRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	last := map[string]ruleRun{}
	for k, v := range r.last {
		last[k] = v
	}
	return append([]rule{}, r.rules...), last
}

func (r *ruler) active() bool {
	list, _ := r.all()
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.timed) > 0 || full && slices.ContainsFunc(list, func(x rule) bool { return x.On })
}

func (r *ruler) save(list []rule) error {
	if len(list) > maxRules {
		return errors.New("that is too many rules")
	}
	for i := range list {
		if err := list[i].check(); err != nil {
			return err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	if err := r.app.dir.SaveJSON("rules.json", list); err != nil {
		return err
	}
	r.rules = list
	return nil
}

// seen runs the rules for new detections of a camera. list is sorted by time
// and has unusual ones marked.
func (r *ruler) seen(c *Camera, list []detection) {
	if !full {
		return
	}
	rules, _ := r.all()
	for _, x := range rules {
		for i := len(list) - 1; i >= 0; i-- { // the newest that fits is enough
			if r.now().Sub(time.Unix(list[i].Time, 0)) <= ruleFresh && x.fits(c.Did, list[i]) {
				go r.run(x, c, list[i])
				break
			}
		}
	}
}

func (r *ruler) run(x rule, c *Camera, d detection) {
	r.mu.Lock()
	again := r.now().Sub(r.quiet[x.ID]) < ruleAgain
	if !again {
		r.quiet[x.ID] = r.now()
	}
	r.mu.Unlock()
	var failed []string
	for _, act := range x.Then {
		to := c
		if act.Did != "" {
			to = r.app.camera(act.Did)
		}
		var err error
		switch {
		case to == nil:
			err = errors.New("a camera in this rule is no longer there")
		case act.Do == "light" || act.Do == "record":
			err = r.begin(to, act.Do, time.Duration(act.Minutes)*time.Minute)
		case again:
		case act.Do == "alert" && r.app.prefs().Snooze > r.now().Unix(): // a pause holds back all alerts, quiet hours do not
		case act.Do == "alert":
			title, body := alertText(c.name(), d.Kind, d.Time, d.Unusual)
			r.app.alert(title, body+" ("+x.Name+")", fmt.Sprintf("clips/%s/%d", c.Did, d.Time))
		case act.Do == "web":
			err = callWeb(act.URL, x, c, d)
		}
		if err != nil {
			log.Printf("rule %q: %s: %v", x.Name, act.Do, err)
			failed = append(failed, err.Error())
		}
	}
	out := ruleRun{Time: r.now().Unix(), Text: d.Name + " at " + c.name()}
	if len(failed) > 0 {
		out.Bad, out.Text = true, strings.Join(failed, ". ")
	}
	r.mu.Lock()
	r.last[x.ID] = out
	r.mu.Unlock()
	r.app.publish("rules", nil)
}

// begin switches something on for a while. What was on already is left alone,
// unless a rule did it: then it lasts longer.
func (r *ruler) begin(c *Camera, do string, d time.Duration) error {
	r.acting.Lock()
	defer r.acting.Unlock()
	until := r.now().Add(d).Unix()
	r.mu.Lock()
	r.load()
	i := slices.IndexFunc(r.timed, func(t timed) bool { return t.Did == c.Did && t.Do == do })
	if i >= 0 && do == "record" && (r.timed[i].Since == 0 || c.rec.since() != r.timed[i].Since) {
		r.timed, i = slices.Delete(r.timed, i, i+1), -1 // the user stopped it
	}
	if i >= 0 {
		r.timed[i].Until = max(r.timed[i].Until, until)
		r.keep()
		r.mu.Unlock()
		if do == "light" {
			return r.set(c, true) // someone may have switched it off
		}
		return nil
	}
	r.mu.Unlock()
	since := int64(0)
	if do == "record" {
		if c.rec.active() {
			return nil
		}
		if err := r.record(c, true); err != nil {
			return err
		}
		since = c.rec.since()
		r.app.publish("state", nil)
	} else if on, err := r.lit(c); err != nil || on {
		return err
	}
	// Written down first: the light must go off again even after a crash.
	r.mu.Lock()
	r.timed = append(r.timed, timed{c.Did, do, until, since})
	r.keep()
	r.mu.Unlock()
	if do == "light" {
		return r.set(c, true) // if this failed only half way, it is still switched off later
	}
	return nil
}

// keep stores what is running. Callers hold mu.
func (r *ruler) keep() {
	if err := r.app.dir.SaveJSON("rules-running.json", r.timed); err != nil {
		log.Print(err)
	}
}

// end switches off what is due, or everything when the program quits.
func (r *ruler) end(everything bool) {
	r.acting.Lock()
	defer r.acting.Unlock()
	r.mu.Lock()
	r.load()
	list := slices.Clone(r.timed)
	r.mu.Unlock()
	for _, t := range list {
		if !everything && t.Until > r.now().Unix() {
			continue
		}
		c := r.app.camera(t.Did)
		if c == nil {
			if len(r.app.cameras()) == 0 || r.now().Unix()-t.Until < 24*3600 {
				continue // not loaded yet, or away for a moment
			}
		} else if t.Do == "record" {
			if t.Since != 0 && c.rec.since() == t.Since {
				if err := r.record(c, false); err != nil {
					log.Printf("%s: recording of a rule: %v", t.Did, err)
				}
				r.app.publish("state", nil)
			}
		} else if err := r.set(c, false); err != nil {
			log.Printf("%s: switching the light off: %v", t.Did, err)
			continue // try again
		}
		r.mu.Lock()
		r.timed = slices.DeleteFunc(r.timed, func(x timed) bool { return x.Did == t.Did && x.Do == t.Do })
		r.keep()
		r.mu.Unlock()
	}
}

func (r *ruler) loop() {
	for r.app.sleep(5 * time.Second) {
		r.mu.Lock()
		r.load()
		due := slices.ContainsFunc(r.timed, func(t timed) bool { return t.Until <= r.now().Unix() })
		r.mu.Unlock()
		if due {
			r.end(false)
		}
	}
}

var webClient = &http.Client{Timeout: 10 * time.Second}

func callWeb(to string, x rule, c *Camera, d detection) error {
	b, _ := json.Marshal(map[string]any{"rule": x.Name, "camera": c.name(), "recognised": d.Name, "time": time.Unix(d.Time, 0).Format(time.RFC3339), "unusual": d.Unusual})
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, to, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := webClient.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) { // without the address, which may hold a key
			err = u.Err
		}
		return fmt.Errorf("the web address did not answer: %w", err)
	}
	_ = res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("the web address answered %s", res.Status)
	}
	return nil
}
