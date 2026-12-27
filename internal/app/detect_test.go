package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"xiaomi-cameras/internal/miss"
)

func TestDetectLogKeepsHistory(t *testing.T) {
	c := testCamera(t)
	in := []detection{{Time: 200, Kind: pet, Name: "pet"}, {Time: 100, Kind: person, Name: "person"}, {Time: 200, Kind: person, Name: "person"}}
	added, err := c.detect.add(in)
	if err != nil || len(added) != 3 || added[0].Time != 100 {
		t.Fatal(added, err)
	}
	if added, err = c.detect.add(in); err != nil || len(added) != 0 {
		t.Fatal("stored twice", added, err)
	}
	again := &detectLog{cam: c}
	list, _ := again.all()
	if len(list) != 3 || list[1].Name != "person" || list[2].Name != "pet" || again.last(person) != 200 || again.last(vehicle) != 0 {
		t.Fatalf("%+v", list)
	}
}

func TestClipKinds(t *testing.T) {
	list := []detection{{Time: 97, Kind: pet}, {Time: 98, Kind: person}, {Time: 123, Kind: vehicle}, {Time: 124, Kind: parcel}}
	if k := clipKinds(list, 100, 20); k != person|vehicle {
		t.Fatal(k.names())
	}
	if clipKinds(list, 200, 20) != 0 || clipKinds(nil, 1, 1) != 0 {
		t.Fatal("expected nothing")
	}
	b, _ := json.Marshal(Clip{Kinds: person | parcel})
	var back Clip
	if !strings.Contains(string(b), `"kinds":["person","package"]`) || json.Unmarshal(b, &back) != nil || back.Kinds != person|parcel {
		t.Fatal(string(b))
	}
}

func TestUnusual(t *testing.T) {
	day := func(d, h int) int64 { return time.Date(2026, 11, d, h, 30, 0, 0, time.Local).Unix() }
	var list []detection
	add := func(at int64, k kindSet) { list = append(list, detection{Time: at, Kind: k}) }
	for d := 1; d <= 20; d++ {
		add(day(d, 9), person)
		if d == 5 {
			add(day(d, 10), pet)
		}
	}
	add(day(21, 3), person)  // never at night before
	add(day(21, 4), person)  // same visit: still unusual
	add(day(21, 10), person) // within an hour of the usual time
	add(day(21, 10), pet)    // once before
	markUnusual(list, 0)
	n := len(list)
	if !list[n-4].Unusual || !list[n-3].Unusual || list[n-2].Unusual || !list[n-1].Unusual {
		t.Fatalf("%+v", list[n-4:])
	}
	for _, x := range list[:n-4] {
		if x.Unusual && x.Kind == person {
			t.Fatal("daily visits, or too little history, are not unusual")
		}
	}
	around := []detection{{Time: day(1, 0), Kind: person}}
	for d := 2; d < 20; d++ {
		around = append(around, detection{Time: time.Date(2026, 11, d, 23, 50, 0, 0, time.Local).Unix(), Kind: person})
	}
	around = append(around, detection{Time: day(21, 0), Kind: person}) // 00:30, 40 minutes from 23:50
	markUnusual(around, 0)
	if around[len(around)-1].Unusual {
		t.Fatal("midnight must not split the day")
	}
}

func TestLittleSun(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 0, 0, 0, time.Local)
	build := func(dark float64, high int) (out []powerDay) {
		for back := 20; back >= 1; back-- {
			d := powerDay{Day: now.AddDate(0, 0, -back).Format("2006-01-02"), Wh: 3, High: 80}
			if back <= darkDays {
				d.Wh, d.High = dark, high
			}
			out = append(out, d)
		}
		return out
	}
	for name, c := range map[string]struct {
		days []powerDay
		want bool
	}{
		"dark":             {build(.4, 60), true},
		"normal":           {build(2, 60), false},
		"full battery":     {build(.1, 98), false},
		"short history":    {build(.4, 60)[14:], false},
		"no charge at all": {build(.4, 60)[:17], true},
	} {
		if got := littleSun(c.days, true, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	full := build(.4, 60)[:17]
	full[16].High = 100
	if littleSun(full, true, now) {
		t.Error("a battery that was full before the gap may still be")
	}
}

func TestHealthProblems(t *testing.T) {
	c := testCamera(t)
	a := c.app
	a.cams = []*Camera{c}
	n, bad := 15, false
	a.status[c.Did] = &Status{Battery: &n, CardOK: &bad}
	now := time.Now()
	a.checkHealth(now)
	if len(a.problems) != 3 || a.problems[0].Kind != "battery" || a.problems[1].Kind != "card" || a.problems[2].Kind != "offline" {
		t.Fatalf("%+v", a.problems)
	}
	c.Online, n = true, 24 // a little above the limit: still low
	a.checkHealth(now.Add(time.Minute))
	if len(a.problems) != 2 || a.problems[0].Since != now.Unix() {
		t.Fatalf("%+v", a.problems)
	}
	n = 26
	a.checkHealth(now.Add(2 * time.Minute))
	if len(a.problems) != 1 {
		t.Fatalf("%+v", a.problems)
	}
}

func TestToast(t *testing.T) {
	x := toastXML(`A & "B"`, "<b>", "clips/1/2")
	if !strings.Contains(x, "A &amp; &#34;B&#34;") || !strings.Contains(x, "&lt;b&gt;") || !strings.Contains(x, `launch="xiaomi-cameras:clips/1/2"`) {
		t.Fatal(x)
	}
	for _, to := range []string{"clips/1/2", "live/1", PauseHour} {
		if !strings.Contains(x, `arguments="xiaomi-cameras:`+to+`"`) || !goodTarget(to) {
			t.Error("no button for", to, x)
		}
	}
	if strings.Contains(toastXML("a", "b", "power/1"), "<action") {
		t.Error("a camera problem has no clip to play")
	}
	title, body := alertText("Gate", person|pet, 0, true)
	if title != "Person and pet at Gate" || !strings.Contains(body, "Unusual") {
		t.Fatal(title, body)
	}
	for s, ok := range map[string]bool{"live": true, "live/12": true, "live/x": false, "pause/600": false, "clips/12/34": true, "power/5": true, "": false, "//evil.example": false, "clips/1/2\n": false, "clips/../2": false} {
		if goodTarget(s) != ok {
			t.Error(s)
		}
	}
}

func TestAlerts(t *testing.T) {
	c := testCamera(t)
	a := c.app
	var got []string
	a.alert = func(title, body, to string) { got = append(got, title+"|"+body+"|"+to) }
	see := func(ago time.Duration, k kindSet) {
		added, err := c.detect.add([]detection{{Time: time.Now().Add(-ago).Unix(), Kind: k, Name: k.names()[0]}})
		if err != nil {
			t.Fatal(err)
		}
		a.detected(c, added)
	}
	expect := func(what string, n int) {
		t.Helper()
		if len(got) != n {
			t.Fatalf("%s: %q", what, got)
		}
	}
	see(9*time.Minute, person)
	expect("alerts are off", 0)
	a.pref.Notify, a.pref.Kinds = true, []string{"person"}
	see(11*time.Minute, person)
	expect("old news", 0)
	see(5*time.Minute, pet)
	expect("not wanted", 0)
	see(5*time.Minute, person)
	expect("a person", 1)
	see(4*time.Minute, person)
	expect("the same visit", 1)
	see(time.Minute, person)
	expect("later", 2)
	if !strings.HasPrefix(got[0], "Person at Gate") || !strings.Contains(got[0], "|clips/1/") {
		t.Fatal(got[0])
	}
	a.pref.UnusualOnly = true
	see(0, vehicle)
	expect("too little history to call it unusual", 2)
}

func TestOfflineAlert(t *testing.T) {
	c := testCamera(t)
	a := c.app
	a.cams, a.pref.Health = []*Camera{c}, true
	var got []string
	a.alert = func(title, body, to string) { got = append(got, body) }
	now := time.Now()
	for _, m := range []int{0, 5, 10, 15} {
		a.checkHealth(now.Add(time.Duration(m) * time.Minute))
		if want := m / 10; len(got) != min(want, 1) {
			t.Fatal(m, got)
		}
	}
	c.Online = true
	a.checkHealth(now.Add(20 * time.Minute))
	a.checkHealth(now.Add(25 * time.Minute))
	if strings.Join(got, " ") != "Offline. Back online." {
		t.Fatal(got)
	}
}

func TestSplitRecordingKeepsLabel(t *testing.T) {
	c := testCamera(t)
	c.clips.card = []miss.Clip{{Start: 1000, Duration: 60}, {Start: 1060, Duration: 60}, {Start: 1140, Duration: 10}}
	if _, err := c.detect.add([]detection{{Time: 1005, Kind: pet, Name: "pet"}}); err != nil {
		t.Fatal(err)
	}
	if l := c.clips.list(); l[0].Kinds != pet || l[1].Kinds != pet || l[2].Kinds != 0 {
		t.Fatalf("%+v", l)
	}
}
