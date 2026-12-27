package app

import (
	"testing"
	"time"
)

func TestParseSolar(t *testing.T) {
	got := parseSolar(`[{"piid":23,"value":"1798190099,100,4206,4900,21,15"},{"piid":23,"value":"broken"},{"piid":23,"value":"1,2,3,4,x,6"}]`)
	if len(got) != 1 || got[0] != (solarLog{1798190099, 100, 4206, 21, 15}) {
		t.Fatalf("%+v", got)
	}
	if wh := got[0].wh(); wh < 0.0883 || wh > 0.0884 {
		t.Fatal(wh)
	}
	if parseSolar("nope") != nil {
		t.Fatal("expected nothing")
	}
}

func TestPowerLogKeepsHistory(t *testing.T) {
	c := testCamera(t)
	p := &powerLog{cam: c}
	s := []solarLog{{200, 90, 4100, 5, 10}, {100, 80, 4000, 4, 9}}
	r := []reading{{150, 85, 4}, {160, -1, 2}}
	for range 2 { // the second time everything is known already
		if err := p.add(s, r); err != nil {
			t.Fatal(err)
		}
	}
	again := &powerLog{cam: c}
	v := again.view()
	if len(v.Solar) != 2 || v.Solar[0].Time != 100 || len(again.read) != 2 || len(v.Levels) != 1 || v.Now.Level != 85 || v.Volts != 4.1 {
		t.Fatalf("%+v", v)
	}
}

func TestPowerDays(t *testing.T) {
	noon := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local).Unix()
	days := powerDays([]solarLog{{noon, 90, 4000, 100, 15}, {noon + 900, 95, 4000, 50, 10}, {noon + 86400, 96, 4000, 10, 2}}, nil, true)
	if len(days) != 2 || days[0].Wh != 0.6 || days[0].Minutes != 25 || days[0].Low != 90 || days[0].High != 95 || days[1].MilliAh != 10 {
		t.Fatalf("%+v", days)
	}
	// Without a log: solar time comes from readings; the two hour gap is unknown.
	days = powerDays(nil, []reading{{noon, 80, 4}, {noon + 900, 81, 4}, {noon + 1800, 82, 2}, {noon + 9000, 82, 4}, {noon + 9900, 83, 2}}, false)
	if len(days) != 1 || days[0].Minutes != 45 || days[0].Covered != 45 || days[0].Low != 80 || days[0].High != 83 {
		t.Fatalf("%+v", days)
	}
}

func TestDrain(t *testing.T) {
	now := time.Now().Unix()
	var l []reading
	for i := range 145 { // 36 hours, 1% every 6 hours, charging does not count
		l = append(l, reading{now - int64(144-i)*900, 90 - i/24, 2})
	}
	if d := drain(l); d != 4 {
		t.Fatal(d)
	}
	if drain(l[:50]) != 0 {
		t.Fatal("too little data must give no estimate")
	}
	l[70].State, l[71].State, l[71].Level = chargeSolar, chargeSolar, 95 // a short sunny spell
	if d := drain(l); d < 2 || d > 5 {
		t.Fatal(d)
	}
}
