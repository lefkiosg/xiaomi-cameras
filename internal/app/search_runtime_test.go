package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"xiaomi-cameras/internal/vision"
)

// With an old C++ runtime the model would crash the program, so nothing may
// load it, and nothing large is downloaded for it.
func TestSearchNeedsRuntime(t *testing.T) {
	a := listed(t).app
	s := newSearcher(a)
	a.search = s
	a.pref.Search = true
	for _, name := range []string{vision.RuntimeFile, vision.PictureFile, vision.TextFile, vision.TokenizerFile} {
		if err := os.MkdirAll(s.model.Dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.model.Dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.check = func() error { return vision.ErrOldRuntime }
	if x := s.state(); x.Ready || !x.Old {
		t.Fatalf("%+v", x)
	}
	if err := s.setup(); !errors.Is(err, vision.ErrOldRuntime) || s.state().Percent != -1 {
		t.Fatal("started the download", err)
	}
	if _, err := s.find("a car", "", 0); !errors.Is(err, vision.ErrOldRuntime) {
		t.Fatal(err)
	}
	s.check = func() error { return nil } // installed meanwhile
	if x := s.state(); !x.Ready || x.Old {
		t.Fatalf("%+v", x)
	}
}
