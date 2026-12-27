package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"xiaomi-cameras/internal/micloud"
	"xiaomi-cameras/internal/store"
)

func testApp(t *testing.T) *App {
	d := t.TempDir()
	return New(store.Dir(filepath.Join(d, "cfg")), store.Dir(filepath.Join(d, "cache")), filepath.Join(d, "lib"))
}

func TestResetCameraIsFoundAgain(t *testing.T) {
	a := testApp(t)
	base := func(did, ip string) *micloud.Device {
		return &micloud.Device{Did: did, Name: "Base " + did, Model: "midr.camera.bw400b", IP: ip, Region: "de", Online: true}
	}
	cam := func(did, parent string) *micloud.Device {
		return &micloud.Device{Did: did, Name: "Cam " + did, Model: "midr.camera.bw400p", ParentID: parent, Region: "de", Online: true}
	}
	a.setDevices([]*micloud.Device{cam("1", "b1"), cam("2", "b1"), base("b1", "10.0.0.1")}, nil)
	one, two := a.camera("1"), a.camera("2")
	if one.liveLink != two.liveLink {
		t.Fatal("cameras of one base station must share its only session")
	}

	// The base station got another address and name: nothing is torn down.
	moved := base("b1", "10.0.0.9")
	moved.Name = "New name"
	f := a.setDevices([]*micloud.Device{cam("1", "b1"), cam("2", "b1"), moved}, nil)
	if a.camera("1") != one || one.liveLink.host != "10.0.0.9" || one.BaseName != "New name" || len(f.Added)+len(f.Removed) != 0 {
		t.Fatal("a new address must be picked up", f, one.liveLink.host)
	}

	// Camera 1 moves to a new base station; its neighbour is not disturbed.
	f = a.setDevices([]*micloud.Device{cam("1", "b2"), cam("2", "b1"), base("b1", ""), base("b2", "10.0.0.2")}, nil)
	now := a.camera("1")
	if now == one || now.liveLink.did != "b2" || !one.removed() || a.camera("2") != two || two.liveLink.gone.Load() || len(f.Added) != 1 {
		t.Fatal("pairing with another base station", f)
	}

	// Camera 2 was reset and came back with another number.
	f = a.setDevices([]*micloud.Device{cam("1", "b2"), cam("3", "b3"), base("b2", ""), base("b3", "")}, nil)
	if a.camera("2") != nil || a.camera("3") == nil || !two.removed() || len(f.Added) != 1 || len(f.Removed) != 1 || f.Count != 2 {
		t.Fatal("replaced camera", f)
	}
	if _, _, err := two.liveLink.acquire(context.Background()); !errors.Is(err, errGone) {
		t.Fatal("the old camera must not be tried any more:", err)
	}

	// A region that does not answer says nothing about its cameras.
	f = a.setDevices(nil, []string{"de"})
	if f.Count != 2 || a.camera("1") != now || now.removed() {
		t.Fatal("cameras lost with their region", f)
	}
}

func TestRemovedCameraEndsLiveView(t *testing.T) {
	a := testApp(t)
	a.setDevices([]*micloud.Device{{Did: "1", Name: "x", Model: "midr.camera.bw400p", Region: "de"}}, nil)
	c := a.camera("1")
	c.live.join()
	a.setDevices(nil, nil)
	c.live.running.Lock() // blocks for as long as the old camera is being tried
	c.live.running.Unlock()
	if !c.removed() || len(a.links) != 0 {
		t.Fatal("still connected to a camera that does not exist")
	}
}
