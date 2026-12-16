package audio

import (
	"bytes"
	"encoding/binary"
	"hash/fnv"
	"math"
	"strings"
	"testing"
)

// judgeSaying is a judge of one unit a layer whose stages give the odds said
// whatever the row
func judgeSaying(odds [judgeStages]float64) *RipJudge { return judgeSized(RipRowSize, 1, 1, odds) }

// judgeSized is a judge of a row's first size values and of layers h1 and h2
// wide whose stages give the odds said whatever the row
func judgeSized(size, h1, h2 int, odds [judgeStages]float64) *RipJudge {
	j := &RipJudge{}
	for s := range j.stages {
		n := &j.stages[s]
		n.mean, n.spread = make([]float32, size), make([]float32, size)
		for k := range n.spread {
			n.spread[k] = 1
		}
		n.w = [3][]float32{make([]float32, h1*size), make([]float32, h2*h1), make([]float32, h2)}
		n.b = [3][]float32{make([]float32, h1), make([]float32, h2), {float32(math.Log(odds[s] / (1 - odds[s])))}}
	}
	return j
}

// judgeFile is j as the trainer writes it, naming the row and the weights it is
// read through as version names them
func judgeFile(j *RipJudge, version, row, size int, w RipWeights) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	b.WriteString(judgeMagic)
	binary.Write(&b, le, []uint32{uint32(version), uint32(row), uint32(size), uint32(len(j.stages[0].b[0])), uint32(len(j.stages[0].b[1]))})
	if version == 1 {
		binary.Write(&b, le, w.NotesSum)
	} else {
		binary.Write(&b, le, []uint64{w.Notes, w.Frame})
	}
	for _, n := range j.stages {
		for _, v := range [][]float32{n.mean, n.spread, n.w[0], n.b[0], n.w[1], n.b[1], n.w[2], n.b[2]} {
			binary.Write(&b, le, v)
		}
	}
	h := fnv.New64a()
	h.Write(b.Bytes())
	binary.Write(&b, le, h.Sum64())
	return b.Bytes()
}

// TestAJudgeIsRefusedThroughOtherWeightsOrARowItDoesNotKnow: a judge's file
// loads for the weights it names and gives its networks' odds, a row
// standardized, through two ReLU layers and a sigmoid, over the first values of
// the row this rip builds that its row version holds; read through other heads
// of the notes or the frame model, refused by the model's name, as a version 1
// file is with other notes weights, and with a row of a version this rip does
// not build or of another size than its version's, or a file changed.
func TestAJudgeIsRefusedThroughOtherWeightsOrARowItDoesNotKnow(t *testing.T) {
	w := RipWeights{Notes: 0x1122334455667788, Frame: 0x99aabbccddeeff00, NotesSum: 0x0123456789abcdef}
	// the dropped stage's two units read the fourth value, standardized, and its
	// negative, the first unit the last value of the row version too
	two := func(version int) *RipJudge {
		size := ripRowSizes[version]
		j := judgeSized(size, 2, 1, [judgeStages]float64{0.5, 0.5})
		n := &j.stages[judgeDropped]
		n.mean[3], n.spread[3] = 1, 2
		n.b[0][0], n.w[0][3], n.w[0][size+3], n.w[0][size-1] = 0.5, 1, -1, 1
		n.w[1], n.b[1] = []float32{2, 3}, []float32{-1}
		n.w[2], n.b[2] = []float32{0.5}, []float32{0.25}
		return j
	}
	for row := 1; row <= RipRowVersion; row++ {
		size := ripRowSizes[row]
		loaded, err := LoadRipJudge(bytes.NewReader(judgeFile(two(row), judgeVersion, row, size, w)), w)
		if err != nil {
			t.Fatalf("a judge of row version %d: %v", row, err)
		}
		if _, err := LoadRipJudge(bytes.NewReader(judgeFile(two(row), 1, row, size, w)), w); err != nil {
			t.Errorf("a version 1 judge of row version %d for the notes weights loaded: %v", row, err)
		}
		values := make([]float32, RipRowSize)
		for _, c := range []struct{ v, last, want float64 }{{5, 0, 0.5*(2*(2+0.5)-1) + 0.25}, {-5, 0, 0.5*(3*3-1) + 0.25}, {1, 0, 0.25}, {1, 2, 0.5*(2*(2+0.5)-1) + 0.25}} {
			values[3], values[size-1] = float32(c.v), float32(c.last)
			for k := size; k < RipRowSize; k++ { // past what its version holds
				values[k] = float32(k)
			}
			if got, want := loaded.odds(judgeDropped, values), 1/(1+math.Exp(-c.want)); math.Abs(got-want) > 1e-6 {
				t.Errorf("row version %d: a row of %v and its version's last value %v gives odds %.6f, want %.6f", row, c.v, c.last, got, want)
			}
		}
		if got := loaded.odds(judgeReported, values); got != 0.5 {
			t.Errorf("row version %d: the reported stage gives %.6f, want its own network's 0.5", row, got)
		}
	}
	j := two(RipRowVersion)
	cut := judgeFile(j, judgeVersion, RipRowVersion, RipRowSize, w)
	cut[len(cut)/2] ^= 1
	notes, frame, sum := w, w, w
	notes.Notes, frame.Frame, sum.NotesSum = w.Notes+1, w.Frame+1, w.NotesSum+1
	for name, c := range map[string]struct {
		file []byte
		says string
	}{
		"through the notes model's heads of other weights": {judgeFile(j, judgeVersion, RipRowVersion, RipRowSize, notes), "notes model"},
		"through the frame model's heads of other weights": {judgeFile(j, judgeVersion, RipRowVersion, RipRowSize, frame), "frame model"},
		"of version 1 on other notes weights":              {judgeFile(j, 1, RipRowVersion, RipRowSize, sum), "notes weights"},
		"of a row version to come":                         {judgeFile(j, judgeVersion, RipRowVersion+1, RipRowSize, w), "row version"},
		"of row version 0":                                 {judgeFile(j, judgeVersion, 0, RipRowSize, w), "row version"},
		"of another row size":                              {judgeFile(j, judgeVersion, RipRowVersion, RipRowSize+1, w), "row version"},
		"of an earlier version's row size":                 {judgeFile(j, judgeVersion, RipRowVersion, ripRowSizes[1], w), "row version"},
		"of row version 1 at this version's size":          {judgeFile(j, judgeVersion, 1, RipRowSize, w), "row version"},
		"changed after it was written":                     {cut, "checksum"},
	} {
		if _, err := LoadRipJudge(bytes.NewReader(c.file), w); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("a judge %s: %v", name, err)
		}
	}
}
