package vision

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func TestTokenizer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.json")
	if err := os.WriteFile(path, []byte(`{"model":{"type":"Unigram","vocab":[["<pad>",0],["</s>",0],["<unk>",0],["▁a",-1],["▁",-5],["▁red",-2],["▁re",-1.5],["d",-3],["▁car",-2],["c",-9]]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tok, err := loadTokenizer(path)
	if err != nil {
		t.Fatal(err)
	}
	got := tok.encode("  A RED, car! ж")
	want := []int64{3, 5, 8, 4, 2, 1, 1}
	if len(got) != textLength {
		t.Fatal(len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatal(got[:8])
		}
	}
}

func TestPixels(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 832, 480))
	for y := range 480 {
		for x := range 832 {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 416 {
				c = color.RGBA{0, 0, 255, 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	parts := crops(m.Rect)
	if len(parts) != 3 || parts[1] != image.Rect(0, 0, 480, 480) || parts[2] != image.Rect(352, 0, 832, 480) {
		t.Fatal(parts)
	}
	p := pixels(m, m.Rect)
	red, blue := func(x, y int) float32 { return p[y*side+x] }, func(x, y int) float32 { return p[(2*side+y)*side+x] }
	if len(p) != 3*side*side || red(0, 0) < .99 || blue(0, 0) > -.99 || red(223, 223) > -.99 || blue(223, 100) < .99 {
		t.Fatal(red(0, 0), blue(0, 0), red(223, 223), blue(223, 100))
	}
	if n := len(crops(image.Rect(0, 0, 50, 50))); n != 1 {
		t.Fatal(n)
	}
}
