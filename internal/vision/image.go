package vision

import (
	"image"
	"image/draw"
	"math"
)

const side = 224

// crops covers a wide picture with overlapping squares, because small things
// would vanish if only the whole picture were scaled down.
func crops(b image.Rectangle) []image.Rectangle {
	out := []image.Rectangle{b}
	w, h := b.Dx(), b.Dy()
	if h < side/2 || w*3 < h*4 {
		return out
	}
	n := int(math.Ceil(float64(w)/float64(h) - .05))
	for i := range n {
		x := b.Min.X + (w-h)*i/(n-1)
		out = append(out, image.Rect(x, b.Min.Y, x+h, b.Max.Y))
	}
	return out
}

func toRGBA(src image.Image) *image.RGBA {
	if m, ok := src.(*image.RGBA); ok {
		return m
	}
	m := image.NewRGBA(src.Bounds())
	draw.Draw(m, m.Rect, src, src.Bounds().Min, draw.Src)
	return m
}

// weights lists, for each output pixel, the input pixels it averages.
func weights(from, to int) (first []int, w [][]float32) {
	scale := float64(from) / float64(to)
	reach := max(scale, 1)
	for i := range to {
		mid := (float64(i)+.5)*scale - .5
		lo, hi := max(0, int(math.Ceil(mid-reach))), min(from-1, int(math.Floor(mid+reach)))
		var row []float32
		var sum float32
		for x := lo; x <= hi; x++ {
			v := float32(max(0, 1-math.Abs(float64(x)-mid)/reach))
			row, sum = append(row, v), sum+v
		}
		for k := range row {
			row[k] /= sum
		}
		first, w = append(first, lo), append(w, row)
	}
	return first, w
}

// pixels scales a part of a picture to the model's input: three planes of
// side x side values between -1 and 1.
func pixels(m *image.RGBA, r image.Rectangle) []float32 {
	fx, wx := weights(r.Dx(), side)
	fy, wy := weights(r.Dy(), side)
	rows := make([]float32, r.Dy()*side*3)
	for y := range r.Dy() {
		line := m.Pix[m.PixOffset(r.Min.X, r.Min.Y+y):]
		for x := range side {
			var c [3]float32
			for k, w := range wx[x] {
				p := line[(fx[x]+k)*4:]
				c[0] += w * float32(p[0])
				c[1] += w * float32(p[1])
				c[2] += w * float32(p[2])
			}
			copy(rows[(y*side+x)*3:], c[:])
		}
	}
	out := make([]float32, 3*side*side)
	for y := range side {
		for x := range side {
			for c := range 3 {
				var v float32
				for k, w := range wy[y] {
					v += w * rows[((fy[y]+k)*side+x)*3+c]
				}
				out[(c*side+y)*side+x] = v/127.5 - 1
			}
		}
	}
	return out
}
