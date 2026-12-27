package vision

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	textLength = 64
	endToken   = 1 // also pads
	unkToken   = 2
)

// tokenizer splits text the way SigLIP was trained: SentencePiece, unigram.
type tokenizer struct {
	id      map[string]int
	score   []float64
	longest int // bytes
	unk     float64
}

func loadTokenizer(path string) (*tokenizer, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Model struct {
			Type  string
			Vocab [][2]any
		}
	}
	if err = json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.Model.Type != "Unigram" || len(f.Model.Vocab) == 0 {
		return nil, errors.New("unexpected tokenizer")
	}
	t := &tokenizer{id: map[string]int{}}
	for i, v := range f.Model.Vocab {
		s, _ := v[0].(string)
		x, _ := v[1].(float64)
		t.id[s] = i
		t.score = append(t.score, x)
		t.longest = max(t.longest, len(s))
		t.unk = min(t.unk, x-10)
	}
	return t, nil
}

// encode returns exactly textLength token numbers.
func (t *tokenizer) encode(text string) []int64 {
	text = strings.Map(func(r rune) rune {
		if r < 128 && unicode.IsOneOf([]*unicode.RangeTable{unicode.P, unicode.S}, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
	s := "▁" + strings.Join(strings.Fields(text), "▁")

	// The best split into known pieces, by total score.
	type step struct {
		score    float64
		from, id int
	}
	best := make([]step, len(s)+1)
	for i := 1; i <= len(s); i++ {
		best[i].score = math.Inf(-1)
	}
	for i := 0; i < len(s); {
		_, w := utf8.DecodeRuneInString(s[i:])
		known := false
		for j := i + 1; j <= min(len(s), i+t.longest); j++ {
			if id, ok := t.id[s[i:j]]; ok {
				known = known || j == i+w
				if x := best[i].score + t.score[id]; x > best[j].score {
					best[j] = step{x, i, id}
				}
			}
		}
		if x := best[i].score + t.unk; !known && x > best[i+w].score {
			best[i+w] = step{x, i, unkToken}
		}
		i += w
	}
	var rev []int64
	for i := len(s); i > 0; i = best[i].from {
		rev = append(rev, int64(best[i].id))
	}
	out := make([]int64, textLength)
	for i := range out {
		out[i] = endToken
		if i < len(rev) && i < textLength-1 {
			out[i] = rev[len(rev)-1-i]
		}
	}
	return out
}
