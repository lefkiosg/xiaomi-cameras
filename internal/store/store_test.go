package store

import (
	"os"
	"strings"
	"testing"
)

func TestLogKeepsEarlierRuns(t *testing.T) {
	d := Dir(t.TempDir())
	for _, line := range []string{"first\n", "second\n", "third\n"} {
		l, err := OpenLog(d, "a.log", 14)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = l.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		_ = l.f.Close()
	}
	now, _ := os.ReadFile(d.Path("a.log"))
	old, _ := os.ReadFile(d.Path("old.a.log"))
	if string(now) != "third\n" || string(old) != "first\nsecond\n" {
		t.Fatalf("%q %q", now, old)
	}
}

func TestWriteFileReplaces(t *testing.T) {
	d := Dir(t.TempDir())
	for _, s := range []string{strings.Repeat("x", 100), "short"} {
		if err := WriteFile(d.Path("sub", "f"), []byte(s)); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(d.Path("sub", "f")); string(b) != s {
			t.Fatalf("%q", b)
		}
	}
}
