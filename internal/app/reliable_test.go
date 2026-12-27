package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xiaomi-cameras/internal/micloud"
	"xiaomi-cameras/internal/miss"
)

func TestFolderSurvivesRenameAndIsNotShared(t *testing.T) {
	a := testApp(t)
	dev := func(did, name string) *micloud.Device {
		return &micloud.Device{Did: did, Name: name, Model: "midr.camera.bw400p", Region: "de"}
	}
	a.setDevices([]*micloud.Device{dev("1", "Gate"), dev("2", "gate")}, nil)
	one, two := a.folder(a.camera("1")), a.folder(a.camera("2"))
	if strings.EqualFold(one, two) {
		t.Fatal("two cameras share", one)
	}
	a.setDevices([]*micloud.Device{dev("1", "Garden"), dev("2", "gate")}, nil)
	if got := a.folder(a.camera("1")); got != one || a.camera("1").name() != "Garden" {
		t.Fatal("renaming lost the saved clips:", got)
	}
	// After a reset the same camera may come back with another number.
	a.setDevices([]*micloud.Device{dev("9", filepath.Base(one)), dev("2", "gate")}, nil)
	if got := a.folder(a.camera("9")); got != one {
		t.Fatal("not continued:", got)
	}
	// The choice is remembered.
	b := New(a.dir, a.cache, a.pref.Library)
	b.setDevices([]*micloud.Device{dev("2", "New")}, nil)
	if got := b.folder(b.camera("2")); got != two {
		t.Fatal("forgotten:", got)
	}
}

func TestLongRecordingIsSplit(t *testing.T) {
	w := &partWriter{dir: t.TempDir(), every: time.Hour}
	if err := w.next(); err != nil {
		t.Fatal(err)
	}
	push := func(fs ...frame) {
		for _, f := range fs {
			if err := w.push(f); err != nil {
				t.Fatal(err)
			}
		}
	}
	push(key(0), delta(66))
	w.began = w.began.Add(-2 * time.Hour)
	time.Sleep(2 * time.Millisecond) // names have milliseconds
	push(delta(133))                 // a file can only start with a keyframe
	if len(w.files) != 1 {
		t.Fatal("split too early")
	}
	push(key(200), delta(266))
	if _, err := os.Stat(w.files[0]); err != nil || len(w.files) != 2 {
		t.Fatal("the first part must be finished by now", err, w.files)
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.files[1]); err != nil || w.path() != w.dir {
		t.Fatal(err)
	}
}

func TestRecordingThatFailsEndsAndTells(t *testing.T) {
	a := testApp(t)
	told := make(chan string, 1)
	a.alert = func(title, body, _ string) { told <- title + ": " + body }
	c := a.newCamera(&micloud.Device{Did: "1", Name: "Gate", Model: "midr.camera.bw400p"}, nil)
	if err := c.startRecording(); err != nil {
		t.Fatal(err)
	}
	if !c.rec.active() {
		t.Fatal("not recording")
	}
	c.live.say("failed: the camera is gone")
	select {
	case s := <-told:
		if s != "Recording stopped at Gate: The camera is gone." || c.rec.active() {
			t.Fatal(s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still pretends to record")
	}
	if err := c.startRecording(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.stopRecording(); err == nil { // no frames came
		t.Fatal("must say that nothing was recorded")
	}
}

func TestBusyStationDoesNotBlacklistClips(t *testing.T) {
	old := busyWait
	busyWait = time.Millisecond
	defer func() { busyWait = old }()
	a := testApp(t) // signed out, so no camera can be reached
	c := a.newCamera(&micloud.Device{Did: "1", Name: "Gate", Model: "midr.camera.bw400p"}, nil)
	c.clips.card = []miss.Clip{{Start: 10, Duration: 5}, {Start: 20, Duration: 5}}
	for range 4 {
		c.saver.add([]int64{10, 20})
		for end := time.Now().Add(5 * time.Second); c.saver.pending() > 0; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("never gives up")
			}
		}
	}
	if c.saver.gaveUp(10) || c.saver.gaveUp(20) {
		t.Fatal("clips must be tried again later")
	}
	if err := error(unreachable{errBusy}); !errors.Is(err, errBusy) || !errors.As(err, new(unreachable)) {
		t.Fatal("error wrapping")
	}
}

func TestTellsWhenAlertsCannotWork(t *testing.T) {
	a := testApp(t)
	var told []string
	a.alert = func(title, _, _ string) { told = append(told, title) }
	a.pref.Notify = true
	for range 3 {
		a.reached(false)
	}
	if len(told) != 0 {
		t.Fatal("too early", told)
	}
	a.reached(false)
	a.reached(false)
	a.reached(true)
	a.reached(true)
	if len(told) != 2 {
		t.Fatal(told)
	}
	a.acc.refusals = 2
	a.reached(false)
	if len(told) != 3 || told[2] != "Sign in to Xiaomi again" || a.state()["signedIn"] != false || a.state()["restoring"] != false {
		t.Fatal(told)
	}
}
