package app

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"xiaomi-cameras/internal/miss"
	"xiaomi-cameras/internal/store"
)

// cameraClip builds a fragmented file like those on the memory cards: 15
// pictures a second with a keyframe every 2 seconds, and sound at 25 Hz.
// Every sample is its own text, so that a mix-up shows.
func cameraClip(name, format string, seconds int) []byte {
	desc := func(k string) []byte { return append(nums(0, 1), box(k, make([]byte, 70), []byte(format))...) }
	full := func(id, clock uint32, kind string, d []byte) []byte {
		return box("trak", box("tkhd", nums(3, 0, 0, id, 0, 0, 0, 0, 0, 0), unity, nums(1920<<16, 1080<<16)),
			box("mdia", box("mdhd", nums(0, 0, 0, clock, 0, 0)), box("hdlr", nums(0, 0), []byte(kind), nums(0, 0, 0), []byte{0}),
				box("minf", box("stbl", box("stsd", d), box("stts", nums(0, 0)), box("stsz", nums(0, 0, 0)), box("stsc", nums(0, 0)), box("stco", nums(0, 0))))))
	}
	out := append(box("ftyp", []byte("iso5\x00\x00\x02\x00")), box("moov", box("mvhd", make([]byte, 100)), full(1, 90000, "vide", desc("hvc1")), full(2, 16000, "soun", desc("Opus")),
		box("mvex", box("trex", nums(0, 1, 1, 6000, 0, 0x10000)), box("trex", nums(0, 2, 1, 640, 0, 0))))...)
	for s := range seconds {
		var v, a [][]byte
		for i := range 15 {
			v = append(v, []byte(name+"v"+strings.Repeat("x", i)+string(rune('A'+s))))
		}
		for i := range 25 {
			a = append(a, []byte(name+"a"+strings.Repeat("y", i%3)+string(rune('A'+s))))
		}
		moof := func(at uint32) []byte {
			first := uint32(0x10000)
			if s%2 == 0 {
				first = 0
			}
			vr, ar := nums(0x205, 15, at, first), nums(0x201, 25, at+uint32(len(bytes.Join(v, nil))))
			for _, x := range v {
				vr = binary.BigEndian.AppendUint32(vr, uint32(len(x)))
			}
			for _, x := range a {
				ar = binary.BigEndian.AppendUint32(ar, uint32(len(x)))
			}
			return box("moof", box("mfhd", nums(0, uint32(s+1))), box("traf", box("tfhd", nums(0x20000, 1)), box("trun", vr)), box("traf", box("tfhd", nums(0x20000, 2)), box("trun", ar)))
		}
		out = append(append(out, moof(uint32(len(moof(0))+8))...), box("mdat", bytes.Join(v, nil), bytes.Join(a, nil))...)
	}
	return out
}

func texts(b []byte, t *mp4Track) (out []string) {
	for _, s := range t.list {
		out = append(out, string(b[s.off:s.off+uint64(s.size)]))
	}
	return out
}

func TestFilmTrimsAndJoins(t *testing.T) {
	one, two := cameraClip("1", "same", 10), cameraClip("2", "same", 4)
	path := filepath.Join(t.TempDir(), "film.mp4")
	m, err := createFilm(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.add(one, 5, 8); err != nil { // the keyframe before is at 4 s
		t.Fatal(err)
	}
	if err = m.add(cameraClip("3", "other", 2), 0, 0); err != errOtherFormat {
		t.Fatal(err)
	}
	if err = m.add([]byte("rubbish"), 0, 0); err == nil {
		t.Fatal("accepted rubbish")
	}
	if err = m.add(one, 3, 3); err == nil {
		t.Fatal("accepted nothing")
	}
	if err = m.add(two, 0, 0); err != nil {
		t.Fatal(err)
	}
	if m.seconds() != 7 {
		t.Fatal(m.seconds())
	}
	if err = m.close(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	v, a, err := parseMP4(b) // an ordinary file by now
	if err != nil || a == nil {
		t.Fatal(err)
	}
	ov, oa, _ := parseMP4(one)
	tv, ta, _ := parseMP4(two)
	if got, want := strings.Join(texts(b, v), " "), strings.Join(append(texts(one, ov)[60:120], texts(two, tv)...), " "); got != want {
		t.Fatalf("picture:\n%s\n%s", got, want)
	}
	if got, want := strings.Join(texts(b, a), " "), strings.Join(append(texts(one, oa)[100:200], texts(two, ta)...), " "); got != want {
		t.Fatalf("sound:\n%s\n%s", got, want)
	}
	if v.length() != 8*90000 || a.length() != 8*16000 || v.w != 1920<<16 || !bytes.Equal(v.desc, ov.desc) {
		t.Fatal(v.length(), a.length(), v.w)
	}
	for i, s := range v.list {
		if s.key != (i%30 == 0) {
			t.Fatal("keyframe", i)
		}
	}
	// The second between the keyframe and the start is hidden.
	i := bytes.Index(b, []byte("elst"))
	if i < 0 || binary.BigEndian.Uint32(b[i+16:]) != 90000 {
		t.Fatal("no edit list")
	}
	if exists(path + ".part") {
		t.Fatal("left a part behind")
	}
}

func TestParseMP4Damaged(t *testing.T) {
	b := cameraClip("1", "same", 3)
	for n := range len(b) { // cut anywhere: an error or fewer pictures, never a crash
		if v, _, err := parseMP4(b[:n]); err == nil && len(v.list) > 45 {
			t.Fatal(n)
		}
	}
	for i := range len(b) {
		x := bytes.Clone(b)
		x[i] ^= 0xff
		_, _, _ = parseMP4(x)
	}
}

func TestMakeFilm(t *testing.T) {
	c := listed(t)
	a, now := c.app, time.Now().Add(-time.Hour).Unix()
	var parts []filmPart
	for i, x := range [][]byte{cameraClip("1", "same", 2), []byte("damaged"), cameraClip("2", "other", 2), cameraClip("3", "same", 2)} {
		clip := miss.Clip{Start: now + int64(i)*60, Duration: 2}
		if err := store.WriteFile(c.clips.libraryFile(clip), x); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, filmPart{Did: "1", Start: clip.Start})
	}
	made, skipped, err := a.films.make(t.Context(), parts)
	if err != nil || len(made) != 2 || skipped != 1 {
		t.Fatal(made, skipped, err)
	}
	if got := c.media("film"); len(got) != 2 || got[0].Size == 0 {
		t.Fatal(got)
	}
	if _, _, err = a.films.make(t.Context(), parts[1:2]); err == nil {
		t.Fatal("made a film of nothing")
	}
	// A finished film can be trimmed again.
	made, _, err = a.films.make(t.Context(), []filmPart{{Did: "1", Kind: "film", Name: made[0].Name, From: 1, To: 3}})
	if err != nil || len(made) != 1 {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(a.folder(c), "Films", "*.part")); len(left) > 0 {
		t.Fatal(left)
	}
	if a.films.start([]filmPart{{Did: "nobody"}}) == nil || a.films.start([]filmPart{{Did: "1", From: -1}}) == nil || a.films.start(nil) == nil {
		t.Fatal("accepted a bad request")
	}
}

func TestRules(t *testing.T) {
	c := listed(t)
	a := c.app
	r := newRuler(a)
	a.rules = r
	now := time.Date(2026, 12, 20, 23, 30, 0, 0, time.Local)
	r.now = func() time.Time { return now }
	var did []string
	lit := false
	r.lit = func(*Camera) (bool, error) { return lit, nil }
	r.set = func(_ *Camera, on bool) error {
		lit = on
		did = append(did, map[bool]string{true: "on", false: "off"}[on])
		return nil
	}
	var mu sync.Mutex
	a.alert = func(_, body, to string) { mu.Lock(); did = append(did, "alert "+to); mu.Unlock() }
	var called string
	web := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) {
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(q.Body)
		called = q.Method + b.String()
	}))
	defer web.Close()

	night := rule{ID: "a", Name: "Night", On: true, Kinds: []string{"person"}, From: 22 * 60, To: 6 * 60,
		Then: []ruleAction{{Do: "light", Minutes: 5}, {Do: "alert"}, {Do: "web", URL: web.URL}}}
	at := func(k kindSet, t time.Time) detection { return detection{Time: t.Unix(), Kind: k, Name: k.names()[0]} }
	for _, x := range []struct {
		did  string
		d    detection
		want bool
	}{{"1", at(person, now), true}, {"1", at(pet, now), false}, {"1", at(person, now.Add(-10*time.Hour)), false}, {"1", at(person, now.Add(5*time.Hour)), true}} {
		if night.fits(x.did, x.d) != x.want {
			t.Error(x)
		}
	}
	other := night
	other.Dids = []string{"2"}
	if other.fits("1", at(person, now)) {
		t.Error("another camera")
	}
	other = night
	other.Unusual = true
	if other.fits("1", at(person, now)) {
		t.Error("not unusual")
	}

	r.run(night, c, at(person, now))
	if got := strings.Join(did, ","); !strings.HasPrefix(got, "on,alert clips/1/") || !strings.Contains(called, `POST{"camera":`) {
		t.Fatal(got, called)
	}
	// The same visit: the light stays on longer, nothing else happens.
	did, now = nil, now.Add(time.Minute)
	r.run(night, c, at(person, now))
	if strings.Join(did, ",") != "on" || len(r.timed) != 1 || r.timed[0].Until != now.Add(5*time.Minute).Unix() {
		t.Fatal(did, r.timed)
	}
	// A pause holds back the alert of a rule too.
	did, now, a.pref.Snooze = nil, now.Add(3*time.Minute), now.Add(time.Hour).Unix()
	r.run(night, c, at(person, now))
	if strings.Join(did, ",") != "on" {
		t.Fatal(did)
	}
	// Another start of the program still switches it off.
	r2 := newRuler(a)
	r2.now, r2.set, r2.lit = r.now, r.set, r.lit
	did = nil
	r2.end(false)
	if len(did) != 0 {
		t.Fatal("too early")
	}
	now = now.Add(6 * time.Minute)
	r2.end(false)
	r2.end(false)
	if strings.Join(did, ",") != "off" || len(r2.timed) != 0 {
		t.Fatal(did, r2.timed)
	}
	// A light the user switched on is not touched.
	did, lit = nil, true
	if err := r2.begin(c, "light", time.Minute); err != nil || len(did) != 0 || len(r2.timed) != 0 {
		t.Fatal(err, did)
	}

	good := night
	if err := r.save([]rule{good}); err != nil {
		t.Fatal(err)
	}
	if list, _ := newRuler(a).all(); len(list) != 1 || list[0].Then[0].Minutes != 5 {
		t.Fatal(list)
	}
	for name, f := range map[string]func(x *rule){
		"no name":   func(x *rule) { x.Name = " " },
		"no action": func(x *rule) { x.Then = nil },
		"siren":     func(x *rule) { x.Then = []ruleAction{{Do: "warn", Minutes: 1}} },
		"too long":  func(x *rule) { x.Then = []ruleAction{{Do: "light", Minutes: 500}} },
		"address":   func(x *rule) { x.Then = []ruleAction{{Do: "web", URL: "file:///c:/x"}} },
		"kind":      func(x *rule) { x.Kinds = []string{"ghost"} },
		"time":      func(x *rule) { x.To = 1440 },
	} {
		x := good
		f(&x)
		if r.save([]rule{x}) == nil {
			t.Error("accepted", name)
		}
	}
}

// Rules act even when alerts are off, and only on what just happened.
func TestRulesSeeDetections(t *testing.T) {
	if !full {
		t.Skip("the light edition has no rules")
	}
	c := listed(t)
	a := c.app
	a.rules = newRuler(a)
	got := make(chan string, 9)
	a.alert = func(title, _, _ string) { got <- title }
	if err := a.rules.save([]rule{{ID: "a", Name: "All", On: true, Then: []ruleAction{{Do: "alert"}}}, {ID: "b", Name: "Off", Then: []ruleAction{{Do: "alert"}}}}); err != nil {
		t.Fatal(err)
	}
	for _, ago := range []time.Duration{8 * time.Minute, time.Minute} {
		added, err := c.detect.add([]detection{{Time: time.Now().Add(-ago).Unix(), Kind: person, Name: "person"}})
		if err != nil {
			t.Fatal(err)
		}
		a.detected(c, added)
	}
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("no alert")
	}
	time.Sleep(50 * time.Millisecond)
	if len(got) != 0 {
		t.Fatal("more than one alert")
	}
}

func TestPause(t *testing.T) {
	c := listed(t)
	a := c.app
	a.pref.Library, a.pref.LowBattery = t.TempDir(), 20
	opened := ""
	a.Go("live/1", func(to string) { opened = to })
	if opened != "live/1" {
		t.Fatal(opened)
	}
	a.Go(PauseHour, func(string) { t.Fatal("opened a window") })
	if s := time.Until(time.Unix(a.prefs().Snooze, 0)); s < 59*time.Minute || s > time.Hour {
		t.Fatal(s)
	}
	items := a.trayMenu(func(string) {})
	a.pref.Notify = true
	if with := a.trayMenu(func(string) {}); len(with) != len(items)+1 || !strings.HasPrefix(with[1].name, "Resume") {
		t.Fatal(with)
	}
	a.pause(0)
	if a.prefs().Snooze != 0 {
		t.Fatal("still paused")
	}
	if h, err := trayIcon(); err != nil || h == 0 {
		t.Fatal(err)
	}
}
