package miss

import (
	"reflect"
	"testing"
)

func TestParseClips(t *testing.T) {
	got := parseClips([]byte{
		0x20, 0, 0, 0x60, 18, 1, 0, 0, // motion
		0x10, 0, 0, 0x60, 0, 0, 1, 0, // saved, unknown length, out of order
		0x30, 0, 0, 0x60, 9, 1, 0, 1, // being deleted
		0, 0, 0, 0, 9, 0, 0, 0, // empty slot
		1, 2, 3, // cut off
	})
	want := []Clip{
		{Start: 0x60000010, Duration: 60, Saved: true},
		{Start: 0x60000020, Duration: 18, Motion: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseChannels(t *testing.T) {
	got, err := parseChannels([]byte(`{"subdev_info":[{"subdid":"12","channel":1},{"subdid":34,"channel":2}]}` + "\x00\x00"))
	if err != nil || got["12"] != 1 || got["34"] != 2 {
		t.Fatal(got, err)
	}
	if _, err = parseChannels([]byte("nope")); err == nil {
		t.Fatal("expected an error")
	}
}
