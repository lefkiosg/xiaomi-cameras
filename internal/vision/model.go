package vision

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"sync"
)

// Size is the length of a vector.
const Size = 768

// Names of the files a Model needs in its folder.
const (
	RuntimeFile   = "onnxruntime.dll"
	PictureFile   = "vision_model_quantized.onnx"
	TextFile      = "text_model_quantized.onnx"
	TokenizerFile = "tokenizer.json"
)

// Vector describes a picture or a text. All vectors have length 1.
type Vector []float32

func (v Vector) Dot(w Vector) (sum float32) {
	for i := range v {
		sum += v[i] * w[i]
	}
	return sum
}

// Model loads its two halves when they are first needed.
type Model struct {
	Dir     string
	Threads int

	mu      sync.Mutex
	o       *ort
	tok     *tokenizer
	picture *session
	text    *session
}

func (m *Model) runtime() (err error) {
	if m.o == nil {
		m.o, err = loadORT(filepath.Join(m.Dir, RuntimeFile))
	}
	return err
}

// Unload frees the memory of the models, about 250 MB.
func (m *Model) Unload() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unload()
}

// Delete unloads the models and deletes their files. The runtime library stays
// until the program ends, because Windows does not let go of it earlier.
func (m *Model) Delete() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unload()
	for _, name := range []string{PictureFile, TextFile, TokenizerFile, RuntimeFile} {
		_ = os.Remove(filepath.Join(m.Dir, name))
	}
}

func (m *Model) unload() {
	for _, s := range []**session{&m.picture, &m.text} {
		if *s != nil {
			(*s).close()
			*s = nil
		}
	}
}

// Picture returns one vector for the whole picture and one for each part.
func (m *Model) Picture(img image.Image) ([]Vector, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.runtime(); err != nil {
		return nil, err
	}
	if m.picture == nil {
		s, err := m.o.open(filepath.Join(m.Dir, PictureFile), "pixel_values", "pooler_output", max(1, m.Threads))
		if err != nil {
			return nil, err
		}
		m.picture = s
	}
	rgba := toRGBA(img)
	var out []Vector
	for _, r := range crops(rgba.Rect) {
		v, err := run(m.picture, pixels(rgba, r), []int64{1, 3, side, side}, Size)
		if err != nil {
			return nil, err
		}
		out = append(out, normal(v))
	}
	return out, nil
}

// Text returns the vector of a description, such as "a red car".
func (m *Model) Text(s string) (Vector, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.runtime(); err != nil {
		return nil, err
	}
	if m.text == nil {
		tok, err := loadTokenizer(filepath.Join(m.Dir, TokenizerFile))
		if err != nil {
			return nil, err
		}
		s, err := m.o.open(filepath.Join(m.Dir, TextFile), "input_ids", "pooler_output", max(1, m.Threads))
		if err != nil {
			return nil, err
		}
		m.tok, m.text = tok, s
	}
	v, err := run(m.text, m.tok.encode(s), []int64{1, textLength}, Size)
	return normal(v), err
}

func normal(v []float32) Vector {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	k := float32(1 / max(math.Sqrt(sum), 1e-9))
	for i := range v {
		v[i] *= k
	}
	return v
}
