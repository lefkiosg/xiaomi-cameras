package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"xiaomi-cameras/internal/miss"
	"xiaomi-cameras/internal/vision"
)

func unit(at int) vision.Vector {
	v := make(vision.Vector, vision.Size)
	v[at] = 1
	return v
}

func TestVectorStore(t *testing.T) {
	c := testCamera(t)
	c.clips.card = []miss.Clip{{Start: 10, Duration: 5}, {Start: 20, Duration: 5}}
	if err := c.vectors.add(10, []vision.Vector{unit(0), unit(1)}); err != nil {
		t.Fatal(err)
	}
	if err := c.vectors.add(20, []vision.Vector{unit(2)}); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(c.vectors.path(), os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.Write(make([]byte, 7)) // cut off while writing
	_ = f.Close()

	again := &vectorStore{cam: c}
	if s := again.scores(unit(1)); len(s) != 2 || s[10] != 1 || s[20] != 0 {
		t.Fatal(s)
	}
	if err := again.add(30, []vision.Vector{unit(3)}); err != nil {
		t.Fatal(err)
	}
	if got := (&vectorStore{cam: c}).starts(); len(got) != 3 || !got[30] {
		t.Fatal("the damaged end must not hide what follows", got)
	}
}

func TestFetchFileChecksContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("model")) }))
	defer srv.Close()
	sum := sha256.Sum256([]byte("model"))
	target := filepath.Join(t.TempDir(), "x", "m.onnx")
	d := download{"m.onnx", srv.URL, hex.EncodeToString(sum[:]), 5}
	for _, bad := range []download{{d.name, d.url, "00", 5}, {d.name, d.url, d.sum, 4}} {
		if fetchFile(context.Background(), bad, target, func(int64) {}) == nil {
			t.Fatal("accepted a wrong file")
		}
		if left, _ := os.ReadDir(filepath.Dir(target)); len(left) != 0 {
			t.Fatal("left something behind", left)
		}
	}
	if err := fetchFile(context.Background(), d, target, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "model" {
		t.Fatal(string(b))
	}
}
