package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

type option struct {
	Value int    `json:"value"`
	Label string `json:"label"`
}

// control is one setting of a camera or its base station. Property numbers are
// from the public MIoT specification of each model.
type control struct {
	Key     string   `json:"key"`
	Group   string   `json:"group"`
	Label   string   `json:"label"`
	Hint    string   `json:"hint,omitempty"`
	Kind    string   `json:"kind"` // switch, choice, range
	Options []option `json:"options,omitempty"`
	Min     int      `json:"min,omitempty"`
	Max     int      `json:"max,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Confirm string   `json:"confirm,omitempty"` // loud or disruptive

	base       bool
	siid, piid int
}

type controlValue struct {
	control
	Value any `json:"value"`
}

var (
	sensitivity = []option{{0, "Low"}, {1, "Medium"}, {2, "High"}}
	nightModes  = []option{{0, "Off"}, {1, "Infrared"}, {2, "White light"}}
)

const (
	gPicture = "Picture"
	gDetect  = "Detection"
	gRecord  = "Recording"
	gAlarm   = "Light and alarm"
	gDevice  = "Device"

	confirmSiren = "This sounds the siren and flashes the light at the camera. Continue?"
	confirmOff   = "The camera will stop detecting and recording while it is off. Turn it off?"
)

func sw(key, group, label string, siid, piid int) control {
	return control{Key: key, Group: group, Label: label, Kind: "switch", siid: siid, piid: piid}
}

func (c control) hint(s string) control    { c.Hint = s; return c }
func (c control) confirm(s string) control { c.Confirm = s; return c }
func (c control) onBase() control          { c.base = true; return c }
func (c control) choice(o ...option) control {
	c.Kind, c.Options = "choice", o
	return c
}
func (c control) between(lo, hi int, unit string) control {
	c.Kind, c.Min, c.Max, c.Unit = "range", lo, hi, unit
	return c
}

// model describes what the app knows about a camera model.
type model struct {
	name       string
	controls   []control
	battery    [2]int // property holding the charge
	charging   [2]int
	charge     map[int]string
	card       [2]int // service of the memory card status, on the base station
	signal     [2]int
	detect     map[string]kindSet // events that say what was recognised
	solarEvent string             // event with the solar charging log, if the camera has one
	direct     bool               // live video comes from the camera itself, not its base station
}

var models = map[string]*model{
	"midr.camera.bw400p": {
		name: "Solar Outdoor Camera BW400 Pro",
		controls: []control{
			sw("power", gDevice, "Camera on", 2, 1).confirm(confirmOff),
			sw("night", gPicture, "Night vision", 2, 3).choice(nightModes...),
			sw("watermark", gPicture, "Time stamp in video", 2, 4),
			sw("hdr", gPicture, "HDR", 2, 10),
			sw("motion", gDetect, "Motion detection", 5, 1).hint("The camera only records clips while this is on."),
			sw("sensitivity", gDetect, "Sensitivity", 5, 3).choice(sensitivity...),
			sw("human", gDetect, "People", 6, 8),
			sw("car", gDetect, "Vehicles", 6, 16),
			sw("pet", gDetect, "Pets", 6, 5),
			sw("goods", gDetect, "Packages", 6, 15),
			sw("maxrec", gRecord, "Longest clip", 5, 7).between(10, 120, "s"),
			sw("storage", gRecord, "Save clips to memory card", 2, 9),
			sw("light", gAlarm, "White light", 16, 1),
			sw("brightness", gAlarm, "Light brightness", 16, 2).between(1, 100, "%"),
			sw("autowarn", gAlarm, "Warn intruders automatically", 2, 11).hint("Sounds and flashes by itself when it detects someone."),
			sw("warn", gAlarm, "Sound and light warning now", 2, 12).confirm(confirmSiren),
			sw("volume", gAlarm, "Alarm volume", 17, 2).between(0, 100, "%"),
			sw("led", gDevice, "Status light", 3, 1),
			sw("baseled", gDevice, "Base station status light", 3, 9).onBase(),
		},
		battery: [2]int{10, 1}, charging: [2]int{10, 2}, card: [2]int{4, 1},
		charge: map[int]string{1: "charging", 4: "solar"},
		detect: map[string]kindSet{"28.2": person, "28.12": vehicle, "28.6": pet, "28.3": parcel},
	},
	"midr.camera.bw300": {
		name: "Outdoor Camera BW300",
		controls: []control{
			sw("power", gDevice, "Camera on", 2, 1).confirm(confirmOff),
			sw("rotate", gPicture, "Rotate picture", 2, 2).choice(option{0, "None"}, option{90, "90°"}, option{180, "180°"}, option{270, "270°"}),
			sw("night", gPicture, "Night vision", 12, 1).choice(nightModes...),
			sw("watermark", gPicture, "Time stamp in video", 2, 3),
			sw("wdr", gPicture, "Wide dynamic range", 2, 4),
			sw("hdr", gPicture, "HDR", 2, 5),
			sw("motion", gDetect, "Motion detection", 5, 1).hint("The camera only records clips while this is on."),
			sw("sensitivity", gDetect, "Sensitivity", 5, 3).choice(sensitivity...),
			sw("human", gDetect, "People", 7, 4),
			sw("car", gDetect, "Vehicles", 7, 6),
			sw("pet", gDetect, "Pets", 7, 3),
			sw("goods", gDetect, "Packages", 7, 5),
			sw("interval", gDetect, "Pause between detections", 12, 22).choice(option{0, "None"}, option{1, "10 s"}, option{2, "30 s"}, option{3, "1 min"}, option{4, "3 min"}),
			sw("maxrec", gRecord, "Longest clip", 12, 3).choice(option{0, "10 s"}, option{1, "30 s"}, option{2, "1 min"}, option{3, "2 min"}),
			sw("storage", gRecord, "Save clips to memory card", 2, 7),
			sw("light", gAlarm, "White light", 8, 1),
			sw("brightness", gAlarm, "Light brightness", 12, 2).between(1, 100, "%"),
			sw("autowarn", gAlarm, "Warn intruders automatically", 2, 8).hint("Sounds and flashes by itself when it detects someone."),
			sw("warn", gAlarm, "Sound and light warning now", 2, 9).confirm(confirmSiren),
			sw("volume", gAlarm, "Speaker volume", 6, 2).between(0, 100, "%"),
			sw("basealarm", gAlarm, "Base station chime on detection", 9, 1).onBase(),
			sw("basevolume", gAlarm, "Base station chime volume", 9, 3).onBase().between(0, 100, "%"),
			sw("led", gDevice, "Status light", 3, 1),
			sw("baseled", gDevice, "Base station status light", 4, 1).onBase(),
		},
		battery: [2]int{9, 1}, charging: [2]int{9, 2}, card: [2]int{3, 1}, signal: [2]int{12, 24},
		charge: map[int]string{1: "charging", 4: "solar"}, direct: true, solarEvent: "12.6",
		detect: map[string]kindSet{"7.2": person, "7.3": vehicle, "7.5": pet, "7.4": parcel},
	},
}

// check validates a value from the user interface.
func (c *control) check(v any) (any, error) {
	bad := fmt.Errorf("invalid value for %q", c.Label)
	if c.Kind == "switch" {
		if b, ok := v.(bool); ok {
			return b, nil
		}
		return nil, bad
	}
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) {
		return nil, bad
	}
	n := int(f)
	if c.Kind == "range" {
		if n < c.Min || n > c.Max {
			return nil, bad
		}
		return n, nil
	}
	for _, o := range c.Options {
		if o.Value == n {
			return n, nil
		}
	}
	return nil, bad
}

type prop struct {
	Did   string `json:"did"`
	Siid  int    `json:"siid"`
	Piid  int    `json:"piid"`
	Value any    `json:"value,omitempty"`
	Code  int    `json:"code,omitempty"`
}

// readProps returns the readable ones among the requested properties.
func (a *App) readProps(region string, want []prop) (map[prop]any, error) {
	out := map[prop]any{}
	for len(want) > 0 {
		n := min(15, len(want))
		res, err := a.acc.call(region, "/miotspec/prop/get", map[string]any{"params": want[:n]})
		want = want[n:]
		if err != nil {
			return nil, err
		}
		var got []prop
		if err = json.Unmarshal(res, &got); err != nil {
			return nil, err
		}
		for _, p := range got {
			if p.Code == 0 && p.Value != nil {
				out[prop{Did: p.Did, Siid: p.Siid, Piid: p.Piid}] = p.Value
			}
		}
	}
	return out, nil
}

func (c *Camera) prop(x *control) prop {
	did := c.Did
	if x.base {
		did = c.BaseDid
	}
	return prop{Did: did, Siid: x.siid, Piid: x.piid}
}

func (c *Camera) controls() ([]controlValue, error) {
	out := []controlValue{}
	if c.model == nil {
		return out, nil
	}
	var want []prop
	for i := range c.model.controls {
		want = append(want, c.prop(&c.model.controls[i]))
	}
	got, err := c.app.readProps(c.region, want)
	if err != nil {
		return nil, err
	}
	for i, x := range c.model.controls {
		if v, ok := got[want[i]]; ok {
			out = append(out, controlValue{x, v})
		}
	}
	return out, nil
}

func (c *Camera) setControl(key string, value any) error {
	if c.model == nil {
		return errors.New("this camera has no known settings")
	}
	for i := range c.model.controls {
		x := &c.model.controls[i]
		if x.Key != key {
			continue
		}
		v, err := x.check(value)
		if err != nil {
			return err
		}
		p := c.prop(x)
		p.Value = v
		// spelled out, because prop omits false and 0
		res, err := c.app.acc.call(c.region, "/miotspec/prop/set", map[string]any{"params": []map[string]any{
			{"did": p.Did, "siid": p.Siid, "piid": p.Piid, "value": v},
		}})
		if err != nil {
			return err
		}
		var got []prop
		if err = json.Unmarshal(res, &got); err != nil {
			return err
		}
		if len(got) == 0 || got[0].Code != 0 && got[0].Code != 1 { // 1: accepted, not confirmed yet
			code := "none"
			if len(got) > 0 {
				code = fmt.Sprint(got[0].Code)
			}
			return fmt.Errorf("the camera did not accept the change (code %s)", code)
		}
		return nil
	}
	return errors.New("unknown setting")
}

// Status is the health summary shown next to a camera.
type Status struct {
	Battery  *int   `json:"battery,omitempty"`
	Charging string `json:"charging,omitempty"`
	Signal   *int   `json:"signal,omitempty"`
	CardOK   *bool  `json:"cardOk,omitempty"`
	Total    int64  `json:"total,omitempty"` // bytes
	Free     int64  `json:"free,omitempty"`
	Motion   *bool  `json:"motion,omitempty"`
}

func (c *Camera) readStatus() (*Status, error) {
	m := c.model
	if m == nil {
		return &Status{}, nil
	}
	did := c.BaseDid
	if did == "" {
		did = c.Did
	}
	at := func(did string, p [2]int) prop { return prop{Did: did, Siid: p[0], Piid: p[1]} }
	var motion prop
	for i := range m.controls {
		if m.controls[i].Key == "motion" {
			motion = c.prop(&m.controls[i])
		}
	}
	card := at(did, m.card)
	free, size := card, card
	size.Piid, free.Piid = 2, 3
	want := []prop{at(c.Did, m.battery), at(c.Did, m.charging), motion, card, size, free}
	if m.signal[0] != 0 {
		want = append(want, at(c.Did, m.signal))
	}
	got, err := c.app.readProps(c.region, want)
	if err != nil {
		return nil, err
	}
	num := func(p prop) *int {
		if f, ok := got[p].(float64); ok {
			n := int(f)
			return &n
		}
		return nil
	}
	s := &Status{Battery: num(want[0])}
	if n := num(want[1]); n != nil {
		s.Charging = m.charge[*n]
	}
	if b, ok := got[motion].(bool); ok {
		s.Motion = &b
	}
	if n := num(card); n != nil {
		ok := *n == 0
		s.CardOK = &ok
	}
	if n := num(size); n != nil {
		s.Total = int64(*n) << 10
	}
	if n := num(free); n != nil {
		s.Free = int64(*n) << 10
	}
	if m.signal[0] != 0 {
		s.Signal = num(at(c.Did, m.signal))
	}
	return s, nil
}
