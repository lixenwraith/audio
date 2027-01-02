package ripmodels

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/lixenwraith/audio"
	"github.com/lixenwraith/transformer"
)

// TestAnUntrainedModelHearsFramesTheRipReads is the contract between the models
// and the decoders: FrameSpec's yields frames of the piano's keys the rip runs on,
// every field read, in two channels or four; a notes model gives the notes, each
// pitch's cents unless it is a probe's, and what plays a frame's most salient.
func TestAnUntrainedModelHearsFramesTheRipReads(t *testing.T) {
	r := audio.RipPiano
	cfg, notes := FrameSpec(), NotesSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8 // a small one for the test's sake
	m, err := transformer.NewRandom(cfg, 1)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := m.Save(&b); err != nil {
		t.Fatal(err)
	}
	sum := binary.LittleEndian.Uint64(b.Bytes()[b.Len()-8:])
	fe, err := Load(&b)
	if err != nil {
		t.Fatal(err)
	}
	if fe.Weights.NotesSum != sum {
		t.Errorf("the notes weights' checksum %x, want the frame model's file's %x", fe.Weights.NotesSum, sum)
	}
	x := make([]float64, 5*audio.AudioSampleRate)
	for i := range x {
		x[i] = 0.3 * math.Sin(float64(i)*2*math.Pi*220/audio.AudioSampleRate)
	}
	f, err := fe.Hear(x, audio.AudioSampleRate, audio.DefaultRipParams())
	if err != nil {
		t.Fatal(err)
	}
	n, pitches := len(f.Flux), r.Len()
	per := n * pitches
	if n < 400 || f.Range != r || len(f.Salience) != per || len(f.Strike) != per || len(f.Release) != per || len(f.Velocity) != per ||
		len(f.Voice) != n*audio.VoiceGeneCount || len(f.Wave) != n*len(audio.VoiceWaves) || len(f.Onset[2]) != n ||
		len(f.Family) != n*len(audio.RipFamilies) || len(f.Beat) != n || len(f.Downbeat) != n {
		t.Fatalf("frames %d of %v, salience %d, strikes %d, releases %d, velocities %d, voice %d, wave %d, family %d, beat %d, downbeat %d",
			n, f.Range, len(f.Salience), len(f.Strike), len(f.Release), len(f.Velocity), len(f.Voice), len(f.Wave), len(f.Family), len(f.Beat), len(f.Downbeat))
	}
	if out := m.Forward(planes(m, inputs(audio.BandFrames(x, audio.AudioSampleRate), false))); f.Beat[n/2] != sigmoid(m.Slice(out[n/2], HeadBeat)[0]) ||
		f.Downbeat[n/2] != sigmoid(m.Slice(out[n/2], HeadDownbeat)[0]) {
		t.Errorf("frame %d's beat %g and downbeat %g are not the heads' sigmoids", n/2, f.Beat[n/2], f.Downbeat[n/2])
	}
	for at := 0; at < len(f.Family); at += len(audio.RipFamilies) {
		var sum float64
		for _, v := range f.Family[at : at+len(audio.RipFamilies)] {
			sum += float64(v)
		}
		if math.Abs(sum-1) > 1e-5 {
			t.Fatalf("frame %d's family shares sum to %g", at/len(audio.RipFamilies), sum)
		}
	}
	if _, err := (audio.Ripper{Params: audio.DefaultRipParams(), FrontEnd: fe}).Samples(x, audio.AudioSampleRate); err != nil {
		t.Errorf("the rip refused the frame model's frames: %v", err)
	}
	planes := cfg
	planes.Channels = 4
	p, _ := transformer.NewRandom(planes, 1)
	pfe, err := New(p)
	if err != nil {
		t.Fatalf("a frame model of four channels: %v", err)
	}
	if pf, err := pfe.Hear(x, audio.AudioSampleRate, audio.DefaultRipParams()); err != nil {
		t.Errorf("a frame model of four channels: %v", err)
	} else if len(pf.Flux) != n {
		t.Errorf("a frame model of four channels heard %d frames of %d", len(pf.Flux), n)
	}
	planes.Channels = 3
	p, _ = transformer.NewRandom(planes, 1)
	if _, err := New(p); err == nil {
		t.Error("a frame model of three channels passed")
	}
	wrong := cfg
	wrong.Outputs = wrong.Outputs[:len(wrong.Outputs)-1]
	w, _ := transformer.NewRandom(wrong, 1)
	if _, err := New(w); err == nil {
		t.Error("a frame model without the downbeat head passed")
	}

	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	nm := exported(t, notes, 2, 0.7)
	var nb bytes.Buffer
	nm.Save(&nb)
	m.Save(&b)
	sum = binary.LittleEndian.Uint64(nb.Bytes()[nb.Len()-8:])
	nfe, err := Load(&b, &nb)
	if err != nil {
		t.Fatalf("a frame model and a notes model: %v", err)
	}
	if nfe.Weights.NotesSum != sum {
		t.Errorf("the notes weights' checksum %x, want the notes model's file's %x", nfe.Weights.NotesSum, sum)
	}
	nf, err := nfe.Hear(x, audio.AudioSampleRate, audio.DefaultRipParams())
	if err != nil || len(nf.Flux) != n || nf.Range != r {
		t.Fatalf("a frame model and a notes model heard %d frames of %d, of %v: %v", len(nf.Flux), n, nf.Range, err)
	}
	if rip, err := (audio.Ripper{Params: audio.DefaultRipParams(), FrontEnd: nfe}).Samples(x, audio.AudioSampleRate); err != nil || rip.Range != r {
		t.Errorf("the rip of the two models' frames says its pitches are %v: %v", rip.Range, err)
	}
	heard := nm.Forward(stacked(inputs(audio.BandFrames(x, audio.AudioSampleRate), true)))
	for i, v := range nm.Slice(heard[n/2], HeadStrike) {
		if s := float32(sigmoid(v)); nf.Strike[n/2*pitches+i] != s || nf.Salience[n/2*pitches+i] == f.Salience[n/2*pitches+i] {
			t.Fatalf("pitch %d struck at %g, the notes model says %g", i, nf.Strike[n/2*pitches+i], s)
		}
	}
	if !slices.Equal(nf.Voice, f.Voice) || !slices.Equal(nf.Onset[0], f.Onset[0]) || !slices.Equal(nf.Family, f.Family) {
		t.Error("the notes model moved the voice, the kicks or the family")
	}
	at, c := n/2*pitches+7, nm.Slice(heard[n/2], HeadCents)
	if f.Cents != nil || len(nf.Cents) != per || len(nf.CentsError) != per || nf.Cents[at] != 100*c[7] ||
		nf.CentsError[at] != float32(100*math.Exp(float64(c[pitches+7]))) {
		t.Errorf("%d cents and %d errors of %d, the frame model alone %d", len(nf.Cents), len(nf.CentsError), per, len(f.Cents))
	}
	// the pitches told are a frame's most salient, the most salient first, each family's shares and each wave's a whole
	told, row := nf.VoiceAt[n/2*audio.RipVoiceCells:][:audio.RipVoiceCells], nf.Voices[n/2*audio.RipVoiceCells*audio.RipVoiceSize:]
	sal, names, waves := nf.Salience[n/2*pitches:][:pitches], len(audio.RipFamilies)-1, len(audio.VoiceWaves)
	rest := slices.DeleteFunc(slices.Clone(sal), func(v float32) bool {
		return slices.ContainsFunc(told, func(c uint8) bool { return sal[c] == v })
	})
	total := func(b []uint8) (n int) {
		for _, v := range b {
			n += int(v)
		}
		return n
	}
	gene := nm.Slice(heard[n/2], HeadPitchVoice)[3*pitches+int(told[0])]
	if len(nf.VoiceAt) != n*audio.RipVoiceCells || len(nf.Voices) != n*audio.RipVoiceCells*audio.RipVoiceSize || f.Voices != nil ||
		!slices.IsSortedFunc(told, func(a, b uint8) int { return cmp.Compare(sal[b], sal[a]) }) || sal[told[len(told)-1]] < slices.Max(rest) ||
		math.Abs(float64(total(row[:names]))-255) > 4 || math.Abs(float64(total(row[names:names+waves]))-255) > 3 ||
		row[names+waves+3] != uint8(math.Round(255*sigmoid(gene))) || nf.Sure != float64(nm.Slice(heard[0], HeadSure)[0]) {
		t.Errorf("%d pitches told and %d values of %d frames, the frame model alone %d; frame %d tells %v, the first's shares %v, a name sure past %v",
			len(nf.VoiceAt), len(nf.Voices), n, len(f.Voices), n/2, told, row[:names+waves], nf.Sure)
	}
	probe, cells := notes, *notes.Cells
	probe.Outputs = slices.DeleteFunc(slices.Clone(probe.Outputs), func(h transformer.Head) bool { return h.Name == HeadCents })
	cells.Heads--
	probe.Cells = &cells
	if pfe, err := New(m, exported(t, probe, 2, 0.7)); err != nil {
		t.Errorf("a probe's notes model, without the cents head: %v", err)
	} else if pf, _ := pfe.Hear(x, audio.AudioSampleRate, audio.DefaultRipParams()); pf.Strike == nil || pf.Cents != nil || pf.CentsError != nil || pf.Voices == nil {
		t.Error("a probe's notes model heard cents, or no strikes or voices")
	}
	if _, err := New(m, m); err == nil {
		t.Error("a notes model that reads no harmonic stack passed")
	}
	notes.Outputs = slices.DeleteFunc(notes.Outputs, func(h transformer.Head) bool { return h.Name == HeadVoicing })
	nv, _ := transformer.NewRandom(notes, 2)
	if _, err := New(m, nv); err == nil {
		t.Error("a notes model without voicing passed")
	}
}

// TestAModelOfAnotherLayoutIsRefusedByName: a frame or notes model whose file
// states no layout, or one not audio.RipLayout, is refused, the refusal naming
// the layout these frames are
func TestAModelOfAnotherLayoutIsRefusedByName(t *testing.T) {
	cfg, notes := FrameSpec(), NotesSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	m, _ := transformer.NewRandom(cfg, 1)
	for _, stated := range [][]transformer.Constant{nil, {{Name: Layout, Value: audio.RipLayout + 1}}} {
		frame, other := cfg, notes
		frame.Constants, other.Constants = stated, stated
		f, _ := transformer.NewRandom(frame, 1)
		if _, err := New(f); err == nil || !strings.Contains(err.Error(), layoutName) {
			t.Errorf("a frame model stating %v: %v", stated, err)
		}
		if _, err := New(m, exported(t, other, 2, 0.7)); err == nil || !strings.Contains(err.Error(), layoutName) {
			t.Errorf("a notes model stating %v: %v", stated, err)
		}
	}
}

// TestAHeadAfterTheSpecsIsReadByNothing: a frame model with a head after
// FrameSpec's, and a notes model with a frame head before its measure, load, and
// their frames are those the models without the head give
func TestAHeadAfterTheSpecsIsReadByNothing(t *testing.T) {
	cfg, notes := FrameSpec(), NotesSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	more, moreNotes, head := cfg, notes, transformer.Head{Name: "more", Size: 1}
	more.Outputs = append(slices.Clone(cfg.Outputs), head)
	moreNotes.Outputs = slices.Insert(slices.Clone(notes.Outputs), len(notes.Outputs)-1, head)
	x := make([]float64, 5*audio.AudioSampleRate)
	for i := range x {
		x[i] = 0.3 * math.Sin(float64(i)*2*math.Pi*220/audio.AudioSampleRate)
	}
	var heard []*audio.RipFrames
	for _, c := range [][2]transformer.Config{{cfg, notes}, {more, moreNotes}} {
		m, _ := transformer.NewRandom(c[0], 1)
		fe, err := New(m, exported(t, c[1], 2, 0.7))
		if err != nil {
			t.Fatalf("a frame model of %d heads and a notes model of %d: %v", len(c[0].Outputs), len(c[1].Outputs), err)
		}
		f, err := fe.Hear(x, audio.AudioSampleRate, audio.DefaultRipParams())
		if err != nil {
			t.Fatal(err)
		}
		heard = append(heard, f)
	}
	if !reflect.DeepEqual(heard[0], heard[1]) {
		t.Error("a head after the specs' moved the frames")
	}
}

// TestAFrameModelsHeadsAreReadByName: a frame model that lays FrameSpec's heads
// and what is struck in another order hears every field from the head of its
// name; one without one of the twelve, or with one of another size, is refused
// by the head's name
func TestAFrameModelsHeadsAreReadByName(t *testing.T) {
	cfg := withStruck(FrameSpec())
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	slices.Reverse(cfg.Outputs)
	m, _ := transformer.NewRandom(cfg, 1)
	fe, err := New(m)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := struck(2)
	f, err := fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
	if err != nil {
		t.Fatal(err)
	}
	k, pitches, families := audio.RipPiano.Len(), audio.RipPiano.Len(), len(audio.RipFamilies)
	for t0, o := range m.Forward(planes(m, inputs(audio.BandFrames(x, audio.RipRate), false))) {
		sig := func(name string, i int) float64 { return sigmoid(m.Slice(o, name)[i]) }
		family := appendSoftmax(nil, m.Slice(o, HeadFamily))
		same := f.Flux[t0] == sig(HeadOnset, 0) && f.Beat[t0] == sig(HeadBeat, 0) && f.Downbeat[t0] == sig(HeadDownbeat, 0) &&
			f.Struck[t0] == sig(HeadStruck, 0) && f.StruckVel[t0] == sig(HeadStruckVel, 0) && slices.Equal(f.Family[t0*families:][:families], family) &&
			slices.Equal(f.Wave[t0*len(audio.VoiceWaves):][:len(audio.VoiceWaves)], m.Slice(o, HeadWave)) &&
			float64(f.Voice[t0*audio.VoiceGeneCount+5]) == float64(float32(sig(HeadVoice, 5)))
		for d := range f.Onset {
			same = same && f.Onset[d][t0] == sig(HeadDrums, d)
		}
		for i := range k {
			for _, p := range []struct {
				plane []float32
				head  string
			}{{f.Salience, HeadPitch}, {f.Strike, HeadStrike}, {f.Release, HeadRelease}, {f.Velocity, HeadVelocity}} {
				same = same && p.plane[t0*pitches+i] == float32(sig(p.head, i))
			}
		}
		if !same {
			t.Fatalf("frame %d is not read from the heads by their names", t0)
		}
	}
	for _, h := range FrameSpec().Outputs {
		lacking, wide := cfg, cfg
		lacking.Outputs = slices.DeleteFunc(slices.Clone(cfg.Outputs), func(o transformer.Head) bool { return o.Name == h.Name })
		wide.Outputs = slices.Clone(cfg.Outputs)
		wide.Outputs[slices.Index(wide.Outputs, h)].Size++
		for _, c := range []transformer.Config{lacking, wide} {
			m, _ := transformer.NewRandom(c, 1)
			if _, err := New(m); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("no head %q of %d", h.Name, h.Size)) {
				t.Errorf("a frame model of heads %v: %v", c.Outputs, err)
			}
		}
	}
}

// renamed is m's weight file with each of its heads that names holds renamed so,
// a name of the same length, and loaded
func renamed(t *testing.T, m *transformer.Model, names map[string]string) *transformer.Model {
	var b bytes.Buffer
	if err := m.Save(&b); err != nil {
		t.Fatal(err)
	}
	body := b.Bytes()
	for from, to := range names {
		at := bytes.Index(body, append(binary.LittleEndian.AppendUint16(nil, uint16(len(from))), from...)) + 2
		copy(body[at:at+len(from)], to)
	}
	h := fnv.New64a()
	h.Write(body[:len(body)-8])
	binary.LittleEndian.PutUint64(body[len(body)-8:], h.Sum64())
	r, err := transformer.Load(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestAHeadIsReadFromTheOneModelThatGivesIt: a notes model's cents, and the same
// head given by a third file of its own beside a notes model without it, fill
// the same frames, whole and through an ear; two models that give one head are
// refused, the refusal naming the head
func TestAHeadIsReadFromTheOneModelThatGivesIt(t *testing.T) {
	cfg, notes := FrameSpec(), NotesSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	m, _ := transformer.NewRandom(cfg, 1)
	nm := exported(t, notes, 2, 0.7)
	others := map[string]string{} // every head but the cents renamed, so the file gives the cents alone
	for _, h := range notes.Outputs {
		if h.Name != HeadCents {
			others[h.Name] = h.Name[:len(h.Name)-1] + "_"
		}
	}
	two, err := New(m, nm)
	if err != nil {
		t.Fatal(err)
	}
	three, err := New(m, renamed(t, nm, map[string]string{HeadCents: "cent_"}), renamed(t, nm, others))
	if err != nil {
		t.Fatal(err)
	}
	x, _ := struck(4)
	var heard []*audio.RipFrames
	for _, fe := range []*FrontEnd{two, three} {
		f, err := fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
		if err != nil || f.Cents == nil {
			t.Fatalf("no cents heard: %v", err)
		}
		heard = append(heard, f)
	}
	block, wait := func() int { return audio.RipHop }, max(m.Reach(), nm.Reach())
	if !reflect.DeepEqual(heard[0], heard[1]) || !maps.EqualFunc(through(t, two, x, wait, block), through(t, three, x, wait, block), slices.Equal[[]float32]) {
		t.Error("the cents of a file of their own heard other frames than the notes model's")
	}
	if _, err := New(m, nm, renamed(t, nm, others)); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("both give head %q", HeadCents)) {
		t.Errorf("two models that give the cents: %v", err)
	}
}

// TestHalfAHearingIsTheWholes: where one model of a pair is another, the other's
// half taken from the first pair's frames gives the second pair's to the bit, a
// lifted passage's too, and a model prints alike in both
func TestHalfAHearingIsTheWholes(t *testing.T) {
	cfg, notes := withClap(FrameSpec()), NotesSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	var frame [2]*transformer.Model
	for i := range frame {
		var err error
		if frame[i], err = transformer.NewRandom(cfg, uint64(1+i)); err != nil {
			t.Fatal(err)
		}
	}
	said := [2]*transformer.Model{exported(t, notes, 3, 0.7), exported(t, notes, 4, 0.6)}
	pair := func(f, n int) *FrontEnd {
		fe, err := New(frame[f], said[n])
		if err != nil {
			t.Fatal(err)
		}
		return fe
	}
	plain, _ := struck(4)
	lifted, _ := struck(9)
	for i := range lifted[:8*audio.RipRate] { // eight seconds far under the ninth, whose first RipLift lifts
		lifted[i] *= 0.003
	}
	if audio.RipLift(plain) != nil || audio.RipLift(lifted) == nil {
		t.Fatal("want one recording lifted and one not")
	}
	p := audio.DefaultRipParams()
	for _, x := range [][]float64{plain, lifted} {
		kept, _ := pair(0, 0).Hear(x, audio.RipRate, p)
		for own, fe := range []*FrontEnd{pair(1, 0), pair(0, 1)} {
			want, _ := fe.Hear(x, audio.RipRate, p)
			got, err := fe.HearHalf(x, audio.RipRate, own, kept)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("model %d alone beside the other's half, %d samples: not the pair's frames (%v)", own+1, len(x), err)
			}
			if fe.Print(1-own) != pair(0, 0).Print(1-own) || fe.Print(own) == pair(0, 0).Print(own) {
				t.Errorf("model %d: the model shared prints alike and the other does not", own+1)
			}
		}
		if _, err := pair(1, 0).HearHalf(x[:len(x)-4*audio.RipHop], audio.RipRate, 0, kept); err == nil {
			t.Error("frames of another length were taken")
		}
	}
}

// judgeThrough is a judge's file as the trainer writes it, one unit a layer, its
// row read through w
func judgeThrough(w audio.RipWeights) []byte {
	le := binary.LittleEndian
	b := []byte("VIFJ")
	for _, v := range []int{2, audio.RipRowVersion, audio.RipRowSize, 1, 1} {
		b = le.AppendUint32(b, uint32(v))
	}
	b = le.AppendUint64(le.AppendUint64(b, w.Notes), w.Frame)
	for range 2 { // each stage: the row's mean and spread, then three layers' weights and biases
		for i := range 3*audio.RipRowSize + 5 {
			v := float32(0)
			if i >= audio.RipRowSize && i < 2*audio.RipRowSize {
				v = 1
			}
			b = le.AppendUint32(b, math.Float32bits(v))
		}
	}
	h := fnv.New64a()
	h.Write(b)
	return le.AppendUint64(b, h.Sum64())
}

// TestAJudgeOutlivesAHeadsPassAndNotItsTrunk: a judge fitted through a frame
// and a notes model loads after a pass that grew heads on either, every other
// head as it was, and is refused through another frame model's or notes model's
// trunk, the refusal naming which
func TestAJudgeOutlivesAHeadsPassAndNotItsTrunk(t *testing.T) {
	cfg, notes := FrameSpec(), NotesSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	more := notes // a frame head grown before the measure, which the export lays last
	more.Outputs = slices.Insert(slices.Clone(notes.Outputs), len(notes.Outputs)-1, transformer.Head{Name: "more", Size: 1})
	frame, _ := transformer.NewRandom(cfg, 1)
	grown, _ := transformer.NewRandom(withStruck(cfg), 1) // the output layer is drawn last: a head after it leaves the rest
	nm := exported(t, notes, 2, 0.7)
	probe := make([][]float32, 8)
	for i := range probe {
		probe[i] = make([]float32, cfg.Inputs*cfg.Channels)
		probe[i][i] = 1
	}
	for i, o := range frame.Forward(probe) {
		if !slices.Equal(o, grown.Forward(probe)[i][:len(o)]) {
			t.Fatal("the heads grown moved the others")
		}
	}
	fitted, err := New(frame, nm)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := transformer.NewRandom(cfg, 2)
	for _, c := range []struct {
		name  string
		frame *transformer.Model
		notes *transformer.Model
		says  string
	}{
		{"its frame model's heads grown", grown, nm, ""},
		{"its notes model's heads grown", frame, exported(t, more, 2, 0.7), ""},
		{"another frame model", other, nm, "frame model"},
		{"another notes model", frame, exported(t, notes, 3, 0.7), "notes model"},
	} {
		fe, err := New(c.frame, c.notes)
		if err != nil {
			t.Fatal(err)
		}
		_, err = audio.LoadRipJudge(bytes.NewReader(judgeThrough(fitted.Weights)), fe.Weights)
		if c.says == "" && err != nil || c.says != "" && (err == nil || !strings.Contains(err.Error(), c.says)) {
			t.Errorf("through %s: %v", c.name, err)
		}
	}
}

// withStruck is a frame model's config with the trainer's heads of what is struck
// after FrameSpec's
func withStruck(cfg transformer.Config) transformer.Config {
	cfg.Outputs = append(slices.Clone(cfg.Outputs), transformer.Head{Name: HeadStruck, Size: 1}, transformer.Head{Name: HeadStruckVel, Size: 1})
	return cfg
}

// TestWhatIsStruckIsReadIntoTheFrames: a frame model with both heads of what is
// struck gives each frame the sigmoid of each, and the frames of one without them
// hold neither
func TestWhatIsStruckIsReadIntoTheFrames(t *testing.T) {
	cfg := FrameSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	full := withStruck(cfg)
	x, _ := struck(2)
	var heard []*audio.RipFrames
	for _, c := range []transformer.Config{cfg, full} {
		m, _ := transformer.NewRandom(c, 1)
		fe, err := New(m)
		if err != nil {
			t.Fatal(err)
		}
		f, err := fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
		if err != nil {
			t.Fatal(err)
		}
		heard = append(heard, f)
	}
	m, _ := transformer.NewRandom(full, 1)
	out := m.Forward(planes(m, inputs(audio.BandFrames(x, audio.RipRate), false)))
	if f := heard[0]; f.Struck != nil || f.StruckVel != nil {
		t.Errorf("a model without the heads heard %d and %d values", len(f.Struck), len(f.StruckVel))
	}
	f := heard[1]
	if len(f.Struck) != len(out) || len(f.StruckVel) != len(out) {
		t.Fatalf("%d and %d values over %d frames", len(f.Struck), len(f.StruckVel), len(out))
	}
	for i, o := range out {
		if f.Struck[i] != sigmoid(m.Slice(o, HeadStruck)[0]) || f.StruckVel[i] != sigmoid(m.Slice(o, HeadStruckVel)[0]) {
			t.Fatalf("frame %d struck at %g, as hard as %g", i, f.Struck[i], f.StruckVel[i])
		}
	}
}

// withPieces is a frame model's config with the trainer's heads of what is
// struck and of a kit's pieces after FrameSpec's
func withPieces(cfg transformer.Config) transformer.Config {
	cfg = withStruck(cfg)
	for _, name := range pieceHeads {
		cfg.Outputs = append(cfg.Outputs, transformer.Head{Name: name, Size: 1})
	}
	return cfg
}

// withCymbals is a frame model's config with the trainer's heads of which cymbal is
// struck after withPieces'
func withCymbals(cfg transformer.Config) transformer.Config {
	cfg = withPieces(cfg)
	for _, name := range cymbalHeads {
		cfg.Outputs = append(cfg.Outputs, transformer.Head{Name: name, Size: 1})
	}
	return cfg
}

// withClap is a frame model's config with the trainer's head of a clap after
// withCymbals'
func withClap(cfg transformer.Config) transformer.Config {
	cfg = withCymbals(cfg)
	cfg.Outputs = append(cfg.Outputs, transformer.Head{Name: HeadClap, Size: 1})
	return cfg
}

// TestWhichCymbalIsReadIntoTheFrames: a frame model with the three heads of which
// cymbal gives each frame the sigmoid of each, a cymbal's where RipCymbals has it,
// and every other field the frames of the model without them hold, which say none
func TestWhichCymbalIsReadIntoTheFrames(t *testing.T) {
	var heard []*audio.RipFrames
	x, _ := struck(2)
	var full transformer.Config
	for i, c := range []transformer.Config{withPieces(FrameSpec()), withCymbals(FrameSpec())} {
		c.Dim, c.Heads, c.Layers, c.FFN, c.Window = 16, 2, 1, 32, 8
		m, _ := transformer.NewRandom(c, 1)
		fe, err := New(m)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range cymbalHeads {
			if fe.Gives(name) != (i == 1) {
				t.Errorf("a model with the cymbals %v: Gives(%s) %v", i == 1, name, !(i == 1))
			}
		}
		f, err := fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
		if err != nil {
			t.Fatal(err)
		}
		heard, full = append(heard, f), c
	}
	m, _ := transformer.NewRandom(full, 1)
	out := m.Forward(planes(m, inputs(audio.BandFrames(x, audio.RipRate), false)))
	names := map[audio.InstrumentType]string{audio.InstrCrash: "crash", audio.InstrRide: "ride", audio.InstrRideBell: "bell"}
	for k, drum := range audio.RipCymbals {
		name := names[drum]
		if heard[0].Cymbals[k] != nil || len(heard[1].Cymbals[k]) != len(out) {
			t.Fatalf("%s: %d values without the heads, %d with them over %d frames", name, len(heard[0].Cymbals[k]), len(heard[1].Cymbals[k]), len(out))
		}
		for i, o := range out {
			if heard[1].Cymbals[k][i] != sigmoid(m.Slice(o, name)[0]) {
				t.Fatalf("%s at frame %d: %g", name, i, heard[1].Cymbals[k][i])
			}
		}
	}
	rest := *heard[1]
	rest.Cymbals = heard[0].Cymbals
	if !reflect.DeepEqual(&rest, heard[0]) {
		t.Error("which cymbal moved another field of the frames")
	}
}

// TestAKitsPiecesAreReadIntoTheFrames: a frame model with a kit's three pieces
// gives each frame the sigmoid of each, and every other field the frames of the
// model without them hold, which hold no piece
func TestAKitsPiecesAreReadIntoTheFrames(t *testing.T) {
	cfg := withStruck(FrameSpec())
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	full := withPieces(FrameSpec())
	full.Dim, full.Heads, full.Layers, full.FFN, full.Window = cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window
	x, _ := struck(2)
	var heard []*audio.RipFrames
	for i, c := range []transformer.Config{cfg, full} {
		m, _ := transformer.NewRandom(c, 1) // the output layer is drawn last: heads after it leave the rest
		fe, err := New(m)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range pieceHeads {
			if fe.Gives(name) != (i == 1) {
				t.Errorf("a model with the pieces %v: Gives(%s) %v", i == 1, name, !(i == 1))
			}
		}
		f, err := fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
		if err != nil {
			t.Fatal(err)
		}
		heard = append(heard, f)
	}
	for k, v := range heard[0].Pieces {
		if v != nil {
			t.Errorf("a model without the pieces heard %d values of %s", len(v), pieceHeads[k])
		}
	}
	m, _ := transformer.NewRandom(full, 1)
	out := m.Forward(planes(m, inputs(audio.BandFrames(x, audio.RipRate), false)))
	f := heard[1]
	for k, name := range pieceHeads {
		if len(f.Pieces[k]) != len(out) {
			t.Fatalf("%s: %d values over %d frames", name, len(f.Pieces[k]), len(out))
		}
		for i, o := range out {
			if f.Pieces[k][i] != sigmoid(m.Slice(o, name)[0]) {
				t.Fatalf("%s at frame %d: %g", name, i, f.Pieces[k][i])
			}
		}
	}
	rest := *f
	rest.Pieces = heard[0].Pieces
	if !reflect.DeepEqual(&rest, heard[0]) {
		t.Error("the pieces moved another field of the frames")
	}
}

// TestAClapIsReadIntoTheFrames: a frame model with a clap's head gives each frame the
// sigmoid of it and every other field the frames of the model without hold, which hold
// no clap and print as they did before frames had a field for one
func TestAClapIsReadIntoTheFrames(t *testing.T) {
	x, _ := struck(2)
	var heard []*audio.RipFrames
	var full transformer.Config
	for i, c := range []transformer.Config{withCymbals(FrameSpec()), withClap(FrameSpec())} {
		c.Dim, c.Heads, c.Layers, c.FFN, c.Window = 16, 2, 1, 32, 8
		full = c
		m, _ := transformer.NewRandom(c, 1)
		fe, err := New(m)
		if err != nil {
			t.Fatal(err)
		}
		if fe.Gives(HeadClap) != (i == 1) {
			t.Errorf("a model with a clap's head %v gives one %v", i == 1, i != 1)
		}
		f, err := fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
		if err != nil {
			t.Fatal(err)
		}
		heard = append(heard, f)
	}
	m, _ := transformer.NewRandom(full, 1)
	out := m.Forward(planes(m, inputs(audio.BandFrames(x, audio.RipRate), false)))
	if heard[0].Clap != nil || len(heard[1].Clap) != len(out) {
		t.Fatalf("%d values without the head, %d with it over %d frames", len(heard[0].Clap), len(heard[1].Clap), len(out))
	}
	for i, o := range out {
		if heard[1].Clap[i] != sigmoid(m.Slice(o, HeadClap)[0]) {
			t.Fatalf("frame %d: %g", i, heard[1].Clap[i])
		}
	}
	rest := *heard[1]
	rest.Clap = nil
	if !reflect.DeepEqual(&rest, heard[0]) {
		t.Error("the clap moved another field of the frames")
	}
	const before = "&{0 0 [] [[] [] []] [] [] [] [] [] [] [] [] [] [] [] [] [] {0 0} 0 [] [] [] [] [[] [] []] [[] [] []] [] [[] [] []] [0 0 0] map[] 0 []}"
	if got := string(printed(&audio.RipFrames{})); got != before {
		t.Errorf("frames of no clap print %q, want %q", got, before)
	}
	if bytes.Equal(printed(&rest), printed(heard[1])) {
		t.Error("a clap heard is in no print")
	}
}

// TestASetOfHeadsIsReadFromOneModelOrNone: a frame model that gives what is
// struck, a kit's pieces or which cymbal in part, or a head of any of another size,
// is refused by the head it lacks
func TestASetOfHeadsIsReadFromOneModelOrNone(t *testing.T) {
	full := withCymbals(FrameSpec())
	full.Dim, full.Heads, full.Layers, full.FFN, full.Window = 16, 2, 1, 32, 8
	spec := len(FrameSpec().Outputs)
	for i := spec; i < len(full.Outputs); i++ {
		name := full.Outputs[i].Name
		lone, wide := full, full
		lone.Outputs = slices.Delete(slices.Clone(full.Outputs), i, i+1)
		wide.Outputs = slices.Clone(full.Outputs)
		wide.Outputs[i].Size = 2
		for _, c := range []transformer.Config{lone, wide} {
			m, _ := transformer.NewRandom(c, 1)
			if _, err := New(m); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("no head %q of 1", name)) {
				t.Errorf("heads %v: %v", c.Outputs[spec:], err)
			}
		}
	}
}

// exported is a notes model of random weights as stapes' export writes one: its
// sure head's row of frameout's weights zero and its bias the measure, the file's
// checksum (FNV-1a 64 of all before it) written again, and loaded
func exported(t testing.TB, cfg transformer.Config, seed uint64, sure float32) *transformer.Model {
	t.Helper()
	m, err := transformer.NewRandom(cfg, seed)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := m.Save(&b); err != nil {
		t.Fatal(err)
	}
	body := b.Bytes()
	tensor := func(name string) (rows int, data []byte) { // its name, a count of dims, each a uint32, the floats
		at := bytes.Index(body, []byte(name)) + len(name)
		dims, size := int(body[at]), 1
		for i := range dims {
			d := int(binary.LittleEndian.Uint32(body[at+1+4*i:]))
			rows, size = cmp.Or(rows, d), size*d
		}
		at += 1 + 4*dims
		return rows, body[at : at+4*size]
	}
	rows, w := tensor("frameout.weight")
	clear(w[len(w)/rows*(rows-1):])
	_, bias := tensor("frameout.bias")
	binary.LittleEndian.PutUint32(bias[len(bias)-4:], math.Float32bits(sure))
	h := uint64(0xcbf29ce484222325)
	for _, c := range body[:len(body)-8] {
		h = (h ^ uint64(c)) * 0x100000001b3
	}
	binary.LittleEndian.PutUint64(body[len(body)-8:], h)
	if m, err = transformer.Load(bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestANotesModelsMeasureIsOneNumber: a notes model whose sure head has weights
// says another measure at every frame, and is refused; one written as the
// trainer's export writes it, the row zero and the measure its bias, loads
func TestANotesModelsMeasureIsOneNumber(t *testing.T) {
	cfg := FrameSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 1, 32, 8
	m, _ := transformer.NewRandom(cfg, 1)
	notes := NotesSpec()
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	random, _ := transformer.NewRandom(notes, 2)
	if _, err := New(m, random); err == nil {
		t.Error("a notes model whose sure head has weights loaded")
	}
	if _, err := New(m, exported(t, notes, 2, 0.7)); err != nil {
		t.Errorf("a notes model as the export writes it: %v", err)
	}
}

// TestAStreamsFramesCarryTheMeasureWhateverTheBlocks: a stream through a notes
// model whose measure is 0.7 gives frames carrying it after every Write, in
// blocks of a second and of 1,024 samples, many of which complete no step
func TestAStreamsFramesCarryTheMeasureWhateverTheBlocks(t *testing.T) {
	cfg := FrameSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 2, 32, 32
	m, _ := transformer.NewRandom(cfg, 1)
	notes := NotesSpec()
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	fe, err := New(m, exported(t, notes, 2, 0.7))
	if err != nil {
		t.Fatal(err)
	}
	x, _ := struck(10)
	for _, block := range []int{audio.RipRate, 1024} {
		s, err := audio.NewRipStream(audio.Ripper{Params: audio.DefaultRipParams(), FrontEnd: fe})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(x); i += block {
			if err := s.Write(x[i:min(i+block, len(x))], audio.RipRate); err != nil {
				t.Fatal(err)
			}
			if f, _ := s.Frames(0); len(f.Flux) > 0 && f.Sure != float64(float32(0.7)) {
				t.Fatalf("blocks of %d samples: after write %d the frames' measure is %v, want 0.7", block, i/block, f.Sure)
			}
		}
	}
}

// TestTheStackLaysAPitchsHarmonicsOnItsBin: planes reading each band's log
// frequency, times the plane's number, read in the channel of harmonic h at a
// key's bin that key's frequency 2^(shift/36) times, each channel ending in its
// plane's scalar and holding zero past the bands; cell First+i is key 21+i's.
func TestTheStackLaysAPitchsHarmonicsOnItsBin(t *testing.T) {
	const n = audio.RipBands
	frame := make([]float32, stackPlanes*(n+1))
	for p := range stackPlanes {
		for b := range n {
			frame[p*(n+1)+b] = float32(float64(p+1) * math.Log(audio.BandHz(float64(b))))
		}
		frame[p*(n+1)+n] = float32(p+1) / 8
	}
	got := stacked([][]float32{frame})[0]
	for c := range stackChannels {
		p, shift := c/len(stackShifts), stackShifts[c%len(stackShifts)]
		row := got[c*(stackBins+1):][:stackBins+1]
		if row[stackBins] != frame[p*(n+1)+n] {
			t.Fatalf("channel %d ends in %g", c, row[stackBins])
		}
		for k, v := range row[:stackBins] {
			var want float64
			if b := k + shift; b >= 0 && b < n {
				want = float64(p+1) * (math.Log(audio.BandHz(float64(k))) + float64(shift)/36*math.Ln2)
			}
			if math.Abs(float64(v)-want) > 1e-5*math.Abs(want) {
				t.Fatalf("channel %d bin %d reads %g, want %g", c, k, v, want)
			}
		}
	}
	cells := NotesSpec().Cells
	for i := range cells.Read {
		if hz := audio.BandHz(float64(cells.Stride * (cells.First + i))); math.Abs(hz/audio.NoteFreq(audio.RipPiano.Min+i)-1) > 1e-9 {
			t.Fatalf("cell %d lies at %.2f Hz, key %d at %.2f Hz", cells.First+i, hz, audio.RipPiano.Min+i, audio.NoteFreq(audio.RipPiano.Min+i))
		}
	}
	if cells.Read != audio.RipPiano.Len() || cells.Bins != stackBins {
		t.Errorf("the cells read %d keys of %d bins", cells.Read, cells.Bins)
	}
}

// keyChannel is the fine plane's channel of the fundamental in x's stack, at
// each frame whose every window lies within x
func keyChannel(x []float64, rate int) [][]float32 {
	var out [][]float32
	for t, row := range stacked(inputs(audio.BandFrames(x, rate), true)) {
		if c := t * audio.RipHop; c >= audio.RipBandsAhead && c+audio.RipBandsAhead <= len(x)*audio.RipRate/rate {
			out = append(out, row[stackBins+1:][:stackBins])
		}
	}
	return out
}

// keySec is long enough a tone that a few frames' every window lies within it
const keySec = 3.2

// TestEveryKeyReadsItsPeakAtItsOwnBin: a steady sine at each key of the piano,
// and a voice's saw at it, reads at every frame whose windows lie within it its
// stack's fundamental channel highest at the key's own bin; the stream gives
// these frames bit for bit (audio's TestABandStreamGivesBandFramesWhateverTheBlocks)
func TestEveryKeyReadsItsPeakAtItsOwnBin(t *testing.T) {
	saw := &audio.VoiceDef{Name: "v", Wave: "saw", Attack: 0.01, Sustain: 1, Release: 0.1}
	for midi := audio.RipPiano.Min; midi < audio.RipPiano.Max; midi++ {
		t.Run(fmt.Sprint(midi), func(t *testing.T) {
			t.Parallel()
			sine := make([]float64, keySec*audio.RipRate)
			for i := range sine {
				sine[i] = 0.5 * math.Sin(2*math.Pi*audio.NoteFreq(midi)*float64(i)/audio.RipRate)
			}
			for name, x := range map[string][]float64{"sine": sine, "saw": audio.Resample(audio.RenderNote(saw, midi, 0.8, keySec, 0), audio.AudioSampleRate, audio.RipRate)} {
				frames := keyChannel(x, audio.RipRate)
				for f, ch := range frames {
					if at := argmax(ch); at != stackStride*(midi-audio.RipBandsLowest) {
						t.Fatalf("a %s at key %d reads its highest at bin %d at steady frame %d of %d, the key's bin %d", name, midi, at, f, len(frames), stackStride*(midi-audio.RipBandsLowest))
					}
				}
				if len(frames) == 0 {
					t.Fatalf("no frame's windows lie within the %s", name)
				}
			}
		})
	}
}

func argmax(v []float32) int {
	at := 0
	for i, x := range v {
		if x > v[at] {
			at = i
		}
	}
	return at
}

// TestTwoKeysASemitoneApartReadTwoPeaks: two steady sines a semitone apart, at
// every two neighboring keys of the piano, read at every frame whose windows lie
// within them two peaks in the stack's fundamental channel, at their own bins,
// each over its neighbors and both over the bins between; the shallowest dip is logged
func TestTwoKeysASemitoneApartReadTwoPeaks(t *testing.T) {
	dips := make([]float64, audio.RipPiano.Len()-1)
	t.Run("pairs", func(t *testing.T) {
		for midi := audio.RipPiano.Min; midi < audio.RipPiano.Max-1; midi++ {
			t.Run(fmt.Sprint(midi), func(t *testing.T) {
				t.Parallel()
				x := make([]float64, keySec*audio.RipRate)
				for i := range x {
					s := float64(i) / audio.RipRate
					x[i] = 0.4*math.Sin(2*math.Pi*audio.NoteFreq(midi)*s) + 0.4*math.Sin(2*math.Pi*audio.NoteFreq(midi+1)*s+1)
				}
				a := stackStride * (midi - audio.RipBandsLowest)
				dip := math.Inf(1)
				for f, ch := range keyChannel(x, audio.RipRate) {
					between := slices.Max(ch[a+1 : a+stackStride])
					low, high := ch[max(a-1, 0)], ch[a+stackStride+1]
					if a == 0 {
						low = math.MaxFloat32 * -1
					}
					if ch[a] <= low || ch[a] <= between || ch[a+stackStride] <= between || ch[a+stackStride] <= high {
						t.Fatalf("keys %d and %d read %v about their bins at steady frame %d", midi, midi+1, ch[max(a-1, 0):a+stackStride+2], f)
					}
					dip = min(dip, 80*float64(min(ch[a], ch[a+stackStride])-between))
				}
				dips[midi-audio.RipPiano.Min] = dip
			})
		}
	})
	at := argmin(dips)
	t.Logf("the shallowest dip between two keys a semitone apart is %.2f dB, keys %d and %d", dips[at], audio.RipPiano.Min+at, audio.RipPiano.Min+at+1)
}

func argmin(v []float64) int {
	at := 0
	for i, x := range v {
		if x < v[at] {
			at = i
		}
	}
	return at
}

// TestAGainMovesOnlyTheLevel: the models' input keeps a frame's bands level-free,
// so the same sound 20 dB softer differs only in each plane's level input, by
// 20 dB, while it stays well over the floor.
func TestAGainMovesOnlyTheLevel(t *testing.T) {
	const n = audio.RipBands
	loud, soft := make([]float32, 2*n), make([]float32, 2*n)
	for b := range loud {
		e := math.Pow(10, -float64(b%5)) // bands from full scale to 40 dB down
		loud[b], soft[b] = float32(math.Log1p(100*e)), float32(math.Log1p(100*e/100))
	}
	f := inputs([][]float32{loud, soft}, false)
	for p := range 2 {
		for b := range n {
			if d := math.Abs(float64(f[0][p*(n+1)+b] - f[1][p*(n+1)+b])); d > 2e-3 {
				t.Fatalf("plane %d band %d moved by %.4f with the gain", p, b, d)
			}
		}
		if d := float64(f[0][p*(n+1)+n]-f[1][p*(n+1)+n]) * 80; math.Abs(d-20) > 0.1 {
			t.Errorf("plane %d's level input moved %.2f dB for a 20 dB gain", p, d)
		}
	}
}

// TestPCENHoldsWhatIsSteadyAndLiftsAStrike: a steady band reads nearly the same
// 40 dB softer, a band fading under a pedal falls away, and an attack stands far
// over what it strikes through, even one only 6 dB over a band already sounding.
func TestPCENHoldsWhatIsSteadyAndLiftsAStrike(t *testing.T) {
	const frames, at, band = 200, 150, 7 // 2.3 s, read at 1.7 s
	perSecond := audio.RipRate / audio.RipHop
	// the band's PCEN at frame at, from its energy per frame, the others silent
	pcen := func(energy func(f int) float64) float32 {
		in := make([][]float32, frames)
		for f := range in {
			in[f] = make([]float32, 2*audio.RipBands)
			in[f][band] = float32(math.Log1p(100 * energy(f)))
		}
		return inputs(in, true)[at][2*(audio.RipBands+1)+band]
	}
	step := func(before, after float64) float32 {
		return pcen(func(f int) float64 {
			if f < at {
				return before
			}
			return after
		})
	}
	held := step(1, 1)
	if soft := step(1e-4, 1e-4); soft < 0.8*held || soft > held {
		t.Errorf("a steady band reads %.3f, and %.3f 40 dB softer", held, soft)
	}
	if fade := pcen(func(f int) float64 { return math.Pow(10, -2*float64(max(f-at+perSecond, 0))*audio.RipFrameSec) }); fade > held/4 {
		t.Errorf("a band fading 20 dB a second for a second reads %.3f, held %.3f", fade, held)
	}
	if s, under := step(0.25, 1), step(0.25, 0.25); s < 2.5*under {
		t.Errorf("a strike 6 dB over a sounding band reads %.3f over its %.3f", s, under)
	}
	if s := step(0, 1e-2); s < 10*held {
		t.Errorf("a strike 20 dB under full scale from silence reads %.3f, a full-scale band held %.3f", s, held)
	}
}

var (
	trained      = flag.String("model", "", "a trained frame model's weight file, for TestTheEarHearsAsTheWholeRecording to read its distances on")
	trainedNotes = flag.String("notes", "", "its notes model's weight file")
	recording    = flag.String("wav", "", "the recording to read them over")
)

// struck is sec seconds of a struck tone each half second, its level rising for
// four and a half and lower from there, and its loudest sample
func struck(sec int) (x []float64, loudest int) {
	x = make([]float64, sec*audio.RipRate)
	for i := range x {
		s := float64(i) / audio.RipRate
		f0, level := 220*math.Pow(2, float64(int(2*s)%5)/12), 0.8
		if s < 4.5 {
			level = min(0.1+0.225*s, 1)
		}
		x[i] = 0.5 * math.Sin(2*math.Pi*f0*s) * math.Exp(-6*math.Mod(s, 0.5)) * level
		if math.Abs(x[i]) > math.Abs(x[loudest]) {
			loudest = i
		}
	}
	return x, loudest
}

// modelHeads are the heads a notes model leaves the frame model, as the rip
// reads them
var modelHeads = []string{HeadOnset, HeadDrums, HeadWave, HeadVoice, HeadFamily, HeadBeat, HeadDownbeat, HeadStruck, HeadStruckVel}

// byHead appends frames' values to to, by the head each is read from, a frame's
// after another's, and the spectrum under its own name
func byHead(to map[string][]float32, f *audio.RipFrames) {
	for t, v := range f.Flux {
		to[HeadOnset] = append(to[HeadOnset], float32(v))
		if f.Beat != nil {
			to[HeadBeat], to[HeadDownbeat] = append(to[HeadBeat], float32(f.Beat[t])), append(to[HeadDownbeat], float32(f.Downbeat[t]))
		}
		if f.Struck != nil {
			to[HeadStruck], to[HeadStruckVel] = append(to[HeadStruck], float32(f.Struck[t])), append(to[HeadStruckVel], float32(f.StruckVel[t]))
		}
		for d := range f.Onset {
			to[HeadDrums] = append(to[HeadDrums], float32(f.Onset[d][t]))
		}
		for k, head := range pieceHeads {
			if f.Pieces[k] != nil {
				to[head] = append(to[head], float32(f.Pieces[k][t]))
			}
		}
		for k, head := range cymbalHeads {
			if f.Cymbals[k] != nil {
				to[head] = append(to[head], float32(f.Cymbals[k][t]))
			}
		}
		if f.Clap != nil {
			to[HeadClap] = append(to[HeadClap], float32(f.Clap[t]))
		}
	}
	for head, v := range map[string][]float32{HeadPitch: f.Salience, HeadStrike: f.Strike, HeadRelease: f.Release, HeadVelocity: f.Velocity,
		HeadWave: f.Wave, HeadVoice: f.Voice, HeadFamily: f.Family, "spectrum": f.Spectrum} {
		to[head] = append(to[head], v...)
	}
	// the cents in cells, the head's own scale, where one bar of rounding fits every head
	for head, v := range map[string][]float32{HeadCents: f.Cents, HeadCents + " error": f.CentsError} {
		for _, c := range v {
			to[head] = append(to[head], c/100)
		}
	}
	// what plays each pitch told as a share, zero for a pitch not told
	for t := 0; t < len(f.VoiceAt); t += audio.RipVoiceCells {
		plane := make([]float32, f.Pitches().Len()*audio.RipVoiceSize)
		for k, cell := range f.VoiceAt[t:][:audio.RipVoiceCells] {
			for i, b := range f.Voices[(t+k)*audio.RipVoiceSize:][:audio.RipVoiceSize] {
				plane[int(cell)*audio.RipVoiceSize+i] = float32(b) / 255
			}
		}
		to[HeadPitchVoice] = append(to[HeadPitchVoice], plane...)
	}
}

// through is x through an ear of fe in blocks of block's sizes: every frame it
// gives, by head, each step given as soon as wait frames follow it
func through(t *testing.T, fe *FrontEnd, x []float64, wait int, block func() int) map[string][]float32 {
	e, _ := fe.Ear(audio.DefaultRipParams(), true)
	heard, step := map[string][]float32{}, int(math.Round(earStep/audio.RipFrameSec))
	for i := 0; i < len(x); {
		k := min(block(), len(x)-i)
		f, _ := e.Hear(x[i : i+k])
		byHead(heard, f)
		i += k
		if want := max((i-audio.RipBandsAhead)/audio.RipHop+1-wait, 0) / step * step; len(heard[HeadOnset]) != want {
			t.Fatalf("%d frames given after %d samples, waiting %d frames: want %d", len(heard[HeadOnset]), i, wait, want)
		}
	}
	f, _ := e.Close()
	byHead(heard, f)
	return heard
}

// apart is how far a's values lie from b's from frame from on, rms and worst,
// and b's rms there
func apart(a, b []float32, frames, from int) (rms, worst, of float64) {
	per := len(b) / frames
	for i := from * per; i < len(b); i++ {
		d := float64(a[i]) - float64(b[i])
		rms, worst, of = rms+d*d, max(worst, math.Abs(d)), of+float64(b[i])*float64(b[i])
	}
	n := float64(len(b) - from*per)
	return math.Sqrt(rms / n), worst, math.Sqrt(of / n)
}

// TestTheEarHearsAsTheWholeRecording: a recording's heads, heard (Hear) or
// through an ear as it plays, are what each model gives over the whole at once:
// Hear's to rounding from the first frame whatever the wait, an ear's from a
// model's reach past the loudest sample, alike whatever the blocks, a step once
// the reach follows it, with MelStream's bands; -model, -notes and -wav log them.
func TestTheEarHearsAsTheWholeRecording(t *testing.T) {
	cfg := FrameSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 2, 32, 32
	cfg.Kernel, cfg.Gate = 5, transformer.GateGELU // a reach of its blocks' convolutions too
	m, _ := transformer.NewRandom(withStruck(cfg), 1)
	notes := NotesSpec()
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	notes.Cells.Long = []int{3, 9, 27} // the trainer's
	fe, err := New(m, exported(t, notes, 2, 0.7))
	if err != nil {
		t.Fatal(err)
	}
	x, loudest := struck(10)
	if *trained != "" {
		fe, x, loudest = trainedEar(t)
	}
	whole := forward(fe, x)
	want, frames := map[string][]float32{}, len(whole.Flux)
	byHead(want, whole)
	ms := audio.NewMelStream()
	for _, row := range append(ms.Write(x), ms.Close()...) {
		for _, v := range row {
			want["spectrum"] = append(want["spectrum"], float32(v))
		}
	}
	// hold compares what was heard with the whole's, each head from the frame from says, to rounding where exact
	hold := func(what string, heard map[string][]float32, from func(head string) (int, bool)) {
		for head, v := range want {
			at, exact := from(head)
			if head == "spectrum" || len(v) == 0 {
				continue
			}
			if len(heard[head]) != len(v) || at >= frames {
				t.Fatalf("%s, %d values of %s heard of %d, read from frame %d of %d", what, len(heard[head]), head, len(v), at, frames)
			}
			bar := 1e-5
			if head == HeadPitchVoice {
				bar += 1.0 / 255
			}
			switch rms, worst, of := apart(heard[head], v, frames, at); {
			case !exact || *trained != "":
				t.Logf("%s, %s lies %.3g rms and %.3g at worst from the whole's, of rms %.3g", what, head, rms, worst, of)
			case worst > bar:
				t.Errorf("%s, %s lies %.3g from the whole's from frame %d on", what, head, worst, at)
			}
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	fixed, random := func() int { return audio.RipHop }, func() int { return rng.IntN(audio.RipRate) + 1 }
	reach, notesReach, half := fe.Models[0].Reach(), fe.Models[1].Reach(), int(math.Round(0.5/audio.RipFrameSec))
	for _, wait := range []int{reach, max(half, notesReach)} {
		fe.Ahead = 0
		if wait < reach {
			fe.Ahead = 0.5
		}
		f, _ := fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
		file := map[string][]float32{}
		byHead(file, f)
		hold(fmt.Sprintf("heard whole beside a wait of %d frames", wait), file, func(string) (int, bool) { return 0, true })
		if f.Spectrum != nil {
			t.Error("a recording heard whole has a spectrum")
		}
		heard := through(t, fe, x, wait, fixed)
		if !slices.Equal(heard["spectrum"], want["spectrum"]) {
			t.Errorf("waiting %d frames, the spectrum given, %d bands, is not MelStream's %d", wait, len(heard["spectrum"]), len(want["spectrum"]))
		}
		if wait == reach && *trained == "" && !maps.EqualFunc(heard, through(t, fe, x, wait, random), slices.Equal[[]float32]) {
			t.Error("the frames heard depend on the blocks")
		}
		hold(fmt.Sprintf("waiting %d frames", wait), heard, func(head string) (int, bool) {
			if slices.Contains(modelHeads, head) {
				return loudest/audio.RipHop + 1 + reach, wait == reach
			}
			return loudest/audio.RipHop + 1 + notesReach, true
		})
	}
}

// TestAPassageIsHeardAsAlone: a passage 20 dB under the rest of a recording,
// before the loud part and after it, is heard (Hear) as it is alone, to rounding,
// on the frames RipLift lifts all the way and whose frames a model or a band reads
// are, the loud part's PCEN average long forgotten; its drums' heads are the whole
// recording's at its own level, as a model gives them over it at once.
func TestAPassageIsHeardAsAlone(t *testing.T) {
	cfg := FrameSpec()
	cfg.Dim, cfg.Heads, cfg.Layers, cfg.FFN, cfg.Window = 16, 2, 2, 32, 32
	m, _ := transformer.NewRandom(withClap(cfg), 1)
	notes := NotesSpec()
	notes.Cells.Reduce, notes.Cells.Wide, notes.Cells.Cell, notes.Cells.Frame = 2, 3, 4, 5
	fe, err := New(m, exported(t, notes, 2, 0.7))
	if err != nil {
		t.Fatal(err)
	}
	const frames = 1536 // 17.8 s a part, on the frame grid and on every band level's
	quiet, loud := make([]float64, frames*audio.RipHop), make([]float64, frames*audio.RipHop)
	for i := range quiet { // a pluck each half second, each the same samples
		s := float64(i) / audio.RipRate
		quiet[i] = 0.05 * math.Sin(2*math.Pi*220*s) * math.Exp(-6*math.Mod(s, 0.5))
		loud[i] = 10 * quiet[i]
	}
	x := slices.Concat(quiet, loud, quiet)
	alone, whole := map[string][]float32{}, map[string][]float32{}
	f, _ := fe.Hear(quiet, audio.RipRate, audio.DefaultRipParams())
	byHead(alone, f)
	f, _ = fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
	byHead(whole, f)
	level, drums := map[string][]float32{}, slices.Concat([]string{HeadDrums, HeadStruck, HeadStruckVel, HeadClap}, pieceHeads[:], cymbalHeads[:])
	byHead(level, forward(fe, x))
	for _, head := range drums {
		if _, d, _ := apart(whole[head], level[head], len(whole[HeadOnset]), 0); d > 1e-5 {
			t.Errorf("%s lies %.3g from the whole's at its own level", head, d)
		}
	}
	lift, reach := audio.RipLift(x), max(fe.Models[0].Reach(), fe.Models[1].Reach())+audio.RipBandsAhead/audio.RipHop+1
	held := 0
	for _, at := range []int{0, 2 * frames} { // each quiet part, frame k of it against frame k alone
		for k := range frames {
			if slices.ContainsFunc(lift[max(at+k-reach, 0):min(at+k+reach, len(lift))], func(g float64) bool { return math.Abs(g-20) > 1e-9 }) ||
				(at > 0 && k < 700) { // 8 s after the loud part, its average weighs under e^-20
				continue
			}
			held++
			for head, v := range alone {
				if slices.Contains(drums, head) {
					continue
				}
				per := len(v) / frames
				bar := 1e-5
				if head == HeadPitchVoice {
					bar += 1.0 / 255
				}
				for i := k * per; i < (k+1)*per; i++ {
					if d := math.Abs(float64(whole[head][at*per+i]) - float64(v[i])); d > bar {
						t.Fatalf("frame %d of the part at %d: %s lies %.3g from its own alone", k, at, head, d)
					}
				}
			}
		}
	}
	if held < frames/2 {
		t.Errorf("%d frames held to the part alone, want half of both parts' at least", held)
	}
}

// forward is x's frames as each model gives them over the whole recording at
// once (transformer's Forward), what Hear and an ear are held to
func forward(fe *FrontEnd, x []float64) *audio.RipFrames {
	in := inputs(audio.BandFrames(x, audio.RipRate), fe.newEar(0, false).pcen())
	outs := make([][][]float32, len(fe.Models))
	for i, m := range fe.Models {
		switch {
		case !fe.gives(i):
		case fe.stack[i]:
			outs[i] = m.Forward(stacked(in))
		default:
			outs[i] = m.Forward(planes(m, in))
		}
	}
	f := fe.frames(len(outs[0]))
	fe.readInto(f, outs)
	return f
}

// inputs is band frames as the models read them from a recording's start
func inputs(frames [][]float32, pcen bool) [][]float32 {
	in, _ := features(frames, pcen, nil)
	return in
}

// trainedEar is the front end of the -model and -notes files and the -wav
// recording at RipRate, with its loudest sample
func trainedEar(t *testing.T) (*FrontEnd, []float64, int) {
	var files [2]io.Reader
	for i, path := range []string{*trained, *trainedNotes} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("-model and -notes: %v", err)
		}
		files[i] = bytes.NewReader(b)
	}
	fe, err := Load(files[0], files[1])
	if err != nil {
		t.Fatalf("-model and -notes: %v", err)
	}
	f, err := os.Open(*recording)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	x, rate, err := audio.ReadWAV(f)
	if err != nil {
		t.Fatal(err)
	}
	x, loudest := audio.Resample(x, rate, audio.RipRate), 0
	for i, v := range x {
		if math.Abs(v) > math.Abs(x[loudest]) {
			loudest = i
		}
	}
	return fe, x, loudest
}

// BenchmarkEar is a core's seconds a second of audio (-cpu 1) through the models
// of FrameSpec and of NotesSpec with the trainer's long convolutions: thirty
// seconds heard whole, and through an ear in 50 ms blocks waiting the frame
// model's reach and waiting half a second.
func BenchmarkEar(b *testing.B) {
	m, _ := transformer.NewRandom(FrameSpec(), 1)
	notes := NotesSpec()
	notes.Cells.Long = []int{3, 9, 27}
	nm := exported(b, notes, 2, 0.7)
	const sec = 30
	x, _ := struck(sec)
	for _, c := range []struct {
		name  string
		ahead float64
	}{{"whole", 0}, {"reach", 0}, {"half", 0.5}} {
		b.Run(c.name, func(b *testing.B) {
			fe, err := New(m, nm)
			if err != nil {
				b.Fatal(err)
			}
			fe.Ahead = c.ahead
			for b.Loop() {
				if c.name == "whole" {
					fe.Hear(x, audio.RipRate, audio.DefaultRipParams())
					continue
				}
				e, _ := fe.Ear(audio.DefaultRipParams(), false)
				for i, block := 0, audio.RipRate/20; i < len(x); i += block {
					e.Hear(x[i:min(i+block, len(x))])
				}
				e.Close()
			}
			b.ReportMetric(b.Elapsed().Seconds()/float64(b.N)/sec, "s/s")
		})
	}
}

var update = flag.Bool("update", false, "rewrite testdata/frames.bin from the frames this code reads")

// The fixture stapes' trainer pins its own reading of the frames on: frames
// fixtureFirst on of fixtureSignal, whose every window lies within it
const fixtureFirst, fixtureFrames = 160, 4

// fixtureSignal is four seconds at RipRate of a formula the trainer's test writes too
func fixtureSignal() []float64 {
	x := make([]float64, 4*audio.RipRate)
	for i := range x {
		s := float64(i) / audio.RipRate
		x[i] = 0.3*math.Sin(2*math.Pi*27.5*s+0.3) + 0.2*math.Sin(2*math.Pi*29.135*s) + 0.1*math.Sin(2*math.Pi*440*s)*math.Exp(-s)
		if math.Mod(s, 0.5) < 0.1 {
			x[i] += 0.05 * math.Sin(2*math.Pi*3520*s)
		}
	}
	return x
}

// TestTheTrainersFixtureHoldsTheseFrames: testdata/frames.bin, which stapes'
// trainer pins its own band frames, features and harmonic stack on, holds this
// code's of fixtureSignal to rounding, little-endian: five uint32s, the first
// frame, the frames and a frame's values, features and stack, then float32s,
// those frames' band frames, their features and the first one's stack
func TestTheTrainersFixtureHoldsTheseFrames(t *testing.T) {
	raw := audio.BandFrames(fixtureSignal(), audio.RipRate)
	in := inputs(raw, true)
	head := []uint32{fixtureFirst, fixtureFrames, uint32(len(raw[0])), uint32(len(in[0])), uint32(stackChannels * (stackBins + 1))}
	var got []float32
	for _, frames := range [][][]float32{raw[fixtureFirst:][:fixtureFrames], in[fixtureFirst:][:fixtureFrames], stacked(in[fixtureFirst:][:1])} {
		for _, f := range frames {
			got = append(got, f...)
		}
	}
	b, err := os.ReadFile("testdata/frames.bin")
	if err != nil {
		t.Fatal(err)
	}
	stated, want := make([]uint32, len(head)), make([]float32, (len(b)-4*len(head))/4)
	binary.Read(bytes.NewReader(b), binary.LittleEndian, stated)
	binary.Read(bytes.NewReader(b[4*len(head):]), binary.LittleEndian, want)
	near := func(i int) bool { return math.Abs(float64(got[i]-want[i])) <= 1e-6+1e-5*math.Abs(float64(want[i])) }
	if *update {
		// band frames this code reads to rounding keep the fixture's bits, which a
		// platform's rounding moves, so that only new frames move the layout's digest
		bands, kept := fixtureFrames*len(raw[0]), slices.Equal(stated, head) && len(want) == len(got)
		for i := 0; kept && i < bands; i++ {
			kept = near(i)
		}
		if kept {
			copy(got, want[:bands])
		}
		var b bytes.Buffer
		binary.Write(&b, binary.LittleEndian, head)
		binary.Write(&b, binary.LittleEndian, got)
		if err := os.WriteFile("testdata/frames.bin", b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		stated, want = head, got
	}
	if !slices.Equal(stated, head) || len(want) != len(got) {
		t.Fatalf("the fixture states %v and holds %d values, this code %v and %d (-update)", stated, len(want), head, len(got))
	}
	for i, v := range got {
		if !near(i) {
			t.Fatalf("value %d is %g, the fixture's %g (-update)", i, v, want[i])
		}
	}
}

// The layout whose band frames testdata/frames.bin holds, and their sha256
const fixtureLayout, fixtureBands = 1, "719dc5eb70d5d44529f83140259c9c0a4dcb349d3b58a845f75fc4a0f525c279"

// TestALayoutIsBoundToItsFrames: the fixture's band frames, this code's to
// rounding by the test above, are those fixtureLayout's digest names, and that
// layout is RipLayout, so frames that change under the number weight files and
// corpora state fail here, -update or not: they take a new RipLayout, and both
// constants again
func TestALayoutIsBoundToItsFrames(t *testing.T) {
	b, err := os.ReadFile("testdata/frames.bin")
	if err != nil {
		t.Fatal(err)
	}
	frames, values := binary.LittleEndian.Uint32(b[4:]), binary.LittleEndian.Uint32(b[8:])
	got := fmt.Sprintf("%x", sha256.Sum256(b[20:][:4*frames*values]))
	if audio.RipLayout != fixtureLayout || got != fixtureBands {
		t.Fatalf("this code is layout %d and the fixture's band frames hash to %s, where layout %d's hash to %s: frames that change take a new RipLayout", audio.RipLayout, got, fixtureLayout, fixtureBands)
	}
}
