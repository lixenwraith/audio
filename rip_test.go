package audio

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math"
	"math/rand"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// startLoopEngine starts a null engine on the test bank with a snare, a hihat,
// saw voices and three patterns, a beat, a melody and a bass line, so a loop the
// engine renders of them has a rip a perfect listener would make
func startLoopEngine(t testing.TB) (*AudioEngine, [MusicSlots]PatternID) {
	t.Helper()
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	cfg := DefaultAudioConfig()
	cfg.Enabled = true
	cfg.ForceBackend = BackendNameNull
	cfg.BaseSounds = append(testBank(),
		&SoundDef{Name: "snare", Duration: 0.18, Norm: 0.8, Chain: []Proc{{Kind: "hp", Freq: 150}}, Layer: []Layer{
			{Gain: 0.7, Source: Source{Kind: "sweep", Wave: "sine", Freq: 200, FreqEnd: 170, Curve: "exp"}, Chain: []Proc{{Kind: "decay", Tau: 0.05}}},
			{Source: Source{Kind: "noise"}, Chain: []Proc{{Kind: "bp", Freq: 2500, Q: 0.6}, {Kind: "decay", Tau: 0.06}}}}},
		&SoundDef{Name: "hihat", Duration: 0.07, Norm: 0.7, Layer: []Layer{
			{Source: Source{Kind: "noise"}, Chain: []Proc{{Kind: "hp", Freq: 7000}, {Kind: "decay", Tau: 0.012}}}}})
	cfg.BaseVoices = []*VoiceDef{
		{Name: "lead", Wave: "saw", Cutoff: 2500, Q: 0.5, Attack: 0.005, Decay: 0.1, Sustain: 0.7, Release: 0.08},
		{Name: "bass", Wave: "saw", Cutoff: 600, Q: 0.7, Attack: 0.005, Decay: 0.1, Sustain: 0.8, Release: 0.06},
	}
	cfg.BasePatterns = []*Pattern{
		{Name: "beat", Steps: 16, Tracks: []Track{
			{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}, {Pos: 4, Vel: 1}, {Pos: 8, Vel: 1}, {Pos: 12, Vel: 1}}},
			{Instr: InstrSnare, Events: []Step{{Pos: 4, Vel: 0.9}, {Pos: 12, Vel: 0.9}}},
			{Instr: InstrHihat, Events: []Step{{Pos: 2, Vel: 0.6}, {Pos: 6, Vel: 0.6}, {Pos: 10, Vel: 0.6}, {Pos: 14, Vel: 0.6}}}}},
		{Name: "tune", Steps: 16, Tracks: []Track{{Instr: InstrLead, Events: []Step{
			{Pos: 0, Vel: 0.9, Deg: 0, Oct: 2, Dur: 2}, {Pos: 2, Vel: 0.8, Deg: 1, Oct: 2, Dur: 2}, {Pos: 4, Vel: 0.8, Deg: 2, Oct: 2, Dur: 2}, {Pos: 6, Vel: 0.8, Deg: 3, Oct: 2, Dur: 2},
			{Pos: 8, Vel: 0.9, Deg: 4, Oct: 2, Dur: 2}, {Pos: 10, Vel: 0.8, Deg: 5, Oct: 2, Dur: 2}, {Pos: 12, Vel: 0.8, Deg: 6, Oct: 2, Dur: 2}, {Pos: 14, Vel: 0.9, Deg: 0, Oct: 3, Dur: 2}}}}},
		{Name: "low", Steps: 16, Tracks: []Track{{Instr: InstrBass, Events: []Step{
			{Pos: 0, Vel: 0.9, Deg: 0, Oct: 0, Dur: 4}, {Pos: 8, Vel: 0.9, Deg: 4, Oct: 0, Dur: 4}}}}},
	}
	ae, err := NewAudioEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(ae.Stop)
	return ae, [MusicSlots]PatternID{PatternIDByName("beat"), PatternIDByName("tune"), PatternSilence, PatternIDByName("low")}
}

// harnessRip rips x at rate through the tests' harness at the defaults
func harnessRip(x []float64, rate int) (*Rip, error) {
	return Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness()}.Samples(x, rate)
}

// TestRipHearsTheLoop is the rule a rip answers to: played the engine's own music,
// it finds the tempo, the bars, the key, the drums on their steps and most of the
// melody and bass notes on theirs, graded against the rip a perfect listener would
// make of the same patterns, which grades itself perfect.
func TestRipHearsTheLoop(t *testing.T) {
	const bpm, bars = 140, 8
	ae, slots := startLoopEngine(t)
	buf, err := ae.RenderMusic(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := ExpectedRip(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil)
	if self := CompareRips(want, want); self.Total != 1 {
		t.Fatalf("the truth grades itself %+v", self)
	}
	// a timeline that empties every slot after the first bar falls near silent
	// there, and plays on when the third bar fills them again
	timeline := [][MusicSlots]PatternID{slots, {}, slots}
	tl, err := ae.RenderTimeline(timeline, bpm, Meter{}, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	n := SamplesPerBar(bpm, Meter{})
	full, empty, again := energy(tl[:n]), energy(tl[n:2*n]), energy(tl[2*n:])
	if empty > full/10 || again < full/2 {
		t.Errorf("timeline bars carry %g, %g and %g", full, empty, again)
	}
	plainOnly(t)
	r, err := harnessRip(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	if r.Root%12 != DefaultRootNote%12 || r.Scale != ScalePhrygian {
		t.Errorf("key root %d scale %d, want E phrygian", r.Root, r.Scale)
	}
	score := CompareRips(r, want)
	t.Logf("bpm %d bars %d downbeat %.2fs; score %+v", r.BPM, len(r.Bars), r.Downbeat, score)
	// on a pinned grid the decoders of tempo and bar line are skipped and the
	// rest reads the same
	pinned, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	if ps := CompareRips(pinned, want); pinned.BPM != bpm || pinned.Downbeat != 0 || len(pinned.Bars) != bars || ps.Total < score.Total-0.01 {
		t.Errorf("pinned: bpm %d downbeat %.2f bars %d score %+v", pinned.BPM, pinned.Downbeat, len(pinned.Bars), ps)
	}
	// the tempo alone pinned: the beats tracked at it and the bar line decoded,
	// so the loop reads as it does free; at another tempo it reads on that grid
	tempoed, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm, Downbeat: -1}}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	other, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: 100, Downbeat: -1}}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	if ts := CompareRips(tempoed, want); tempoed.BPM != bpm || ts.Total < score.Total-0.05 || other.BPM != 100 || len(other.Bars) < bars*100/bpm-1 || len(other.Bars) > bars*100/bpm+1 {
		t.Errorf("tempo pinned: bpm %d score %+v; at 100: bpm %d bars %d", tempoed.BPM, ts, other.BPM, len(other.Bars))
	}
	if r.Meter != (Meter{}) || score.Tempo < 1 || score.Bars < 0.85 || score.Drums < 0.9 || score.Melody < 0.8 || score.Bass < 0.8 {
		t.Errorf("in %s, score %+v", r.Meter, score)
	}
	if n := len(r.Patterns("loop", 4)); n < 3 {
		t.Errorf("%d patterns written, want a beat, a melody and a bass at least", n)
	}
	if len(r.Notes) < 16 || r.Notes[0].Start > r.Notes[len(r.Notes)-1].Start {
		t.Errorf("%d notes in the transcript, in order %v", len(r.Notes), len(r.Notes) > 1)
	}
}

// TestRipHearsTheMeter: a waltz rips in three and a jig, its beats dotted
// quarters, in 6/8 at three halves of the tempo they are tracked at, each on
// the bar lines a perfect listener's rip of the same patterns holds
func TestRipHearsTheMeter(t *testing.T) {
	ae, _ := startLoopEngine(t)
	define := func(p *Pattern) PatternID {
		id, err := ae.DefinePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	hit := func(vel float64, pos ...int) []Step {
		var s []Step
		for _, p := range pos {
			s = append(s, Step{Pos: p, Vel: vel})
		}
		return s
	}
	three, six := Meter{3, 4}, Meter{6, 8}
	waltz := [MusicSlots]PatternID{
		define(&Pattern{Name: "waltz", Steps: 12, Meter: three, Tracks: []Track{
			{Instr: InstrKick, Events: hit(1, 0)}, {Instr: InstrSnare, Events: hit(0.8, 4, 8)}, {Instr: InstrHihat, Events: hit(0.5, 2, 6, 10)}}}),
		define(&Pattern{Name: "waltz_tune", Steps: 12, Meter: three, Tracks: []Track{{Instr: InstrLead, Events: []Step{
			{Pos: 0, Vel: 0.9, Oct: 2, Dur: 4}, {Pos: 4, Vel: 0.8, Deg: 2, Oct: 2, Dur: 2}, {Pos: 6, Vel: 0.8, Deg: 4, Oct: 2, Dur: 2}, {Pos: 8, Vel: 0.8, Deg: 3, Oct: 2, Dur: 4}}}}}),
		PatternSilence,
		define(&Pattern{Name: "waltz_low", Steps: 12, Meter: three, Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.9, Dur: 8}}}}}),
	}
	jig := [MusicSlots]PatternID{
		define(&Pattern{Name: "jig", Steps: 12, Meter: six, Tracks: []Track{
			{Instr: InstrKick, Events: hit(1, 0)}, {Instr: InstrSnare, Events: hit(0.9, 6)}, {Instr: InstrHihat, Events: hit(0.5, 0, 2, 4, 6, 8, 10)}}}),
		define(&Pattern{Name: "jig_tune", Steps: 12, Meter: six, Tracks: []Track{{Instr: InstrLead, Events: []Step{
			{Pos: 0, Vel: 0.9, Oct: 2, Dur: 2}, {Pos: 2, Vel: 0.7, Deg: 1, Oct: 2, Dur: 2}, {Pos: 4, Vel: 0.7, Deg: 2, Oct: 2, Dur: 2}, {Pos: 6, Vel: 0.9, Deg: 4, Oct: 2, Dur: 4}, {Pos: 10, Vel: 0.7, Deg: 2, Oct: 2, Dur: 2}}}}}),
		PatternSilence,
		define(&Pattern{Name: "jig_low", Steps: 12, Meter: six, Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.9, Dur: 6}, {Pos: 6, Vel: 0.8, Deg: 4, Dur: 6}}}}}),
	}
	const bars = 16
	for _, c := range []struct {
		slots [MusicSlots]PatternID
		bpm   int
		m     Meter
	}{{waltz, 130, three}, {jig, 150, six}} {
		buf, err := ae.RenderMusic(c.slots, c.bpm, c.m, bars, DefaultRootNote, ScalePhrygian, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		plainOnly(t)
		r, err := harnessRip(buf, AudioSampleRate)
		if err != nil {
			t.Fatal(err)
		}
		score := CompareRips(r, ExpectedRip(c.slots, c.bpm, c.m, bars, DefaultRootNote, ScalePhrygian, nil))
		if r.Meter != c.m || r.BPM != c.bpm || score.Bars < 0.85 || score.Drums < 0.8 {
			t.Errorf("%s at %d: ripped %s at %d bpm, %d bar(s), score %+v", c.m, c.bpm, r.Meter, r.BPM, len(r.Bars), score)
		}
	}
}

// TestRipHearsABarByItsRepetition: a waltz whose kick and bass strike every
// quarter gives its bar lines no cue over 4/4's, and rips in three by how its
// tune repeats at its own bars
func TestRipHearsABarByItsRepetition(t *testing.T) {
	ae, _ := startLoopEngine(t)
	define := func(p *Pattern) PatternID {
		id, err := ae.DefinePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	three := Meter{3, 4}
	slots := [MusicSlots]PatternID{
		define(&Pattern{Name: "even", Steps: 12, Meter: three, Tracks: []Track{
			{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}, {Pos: 4, Vel: 1}, {Pos: 8, Vel: 1}}},
			{Instr: InstrHihat, Events: []Step{{Pos: 2, Vel: 0.5}, {Pos: 6, Vel: 0.5}, {Pos: 10, Vel: 0.5}}}}}),
		define(&Pattern{Name: "even_tune", Steps: 24, Meter: three, Tracks: []Track{{Instr: InstrLead, Events: []Step{
			{Pos: 0, Vel: 0.8, Oct: 2, Dur: 4}, {Pos: 4, Vel: 0.8, Deg: 2, Oct: 2, Dur: 2}, {Pos: 6, Vel: 0.8, Deg: 4, Oct: 2, Dur: 2}, {Pos: 8, Vel: 0.8, Deg: 2, Oct: 2, Dur: 4},
			{Pos: 12, Vel: 0.8, Deg: 3, Oct: 2, Dur: 4}, {Pos: 16, Vel: 0.8, Deg: 1, Oct: 2, Dur: 2}, {Pos: 18, Vel: 0.8, Deg: 2, Oct: 2, Dur: 2}, {Pos: 20, Vel: 0.8, Deg: 1, Oct: 2, Dur: 4}}}}}),
		PatternSilence,
		define(&Pattern{Name: "even_low", Steps: 12, Meter: three, Tracks: []Track{{Instr: InstrBass, Events: []Step{
			{Pos: 0, Vel: 0.9, Dur: 4}, {Pos: 4, Vel: 0.9, Dur: 4}, {Pos: 8, Vel: 0.9, Dur: 4}}}}}),
	}
	buf, err := ae.RenderMusic(slots, 96, three, 16, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	plainOnly(t)
	r, err := harnessRip(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	if r.Meter != three || r.BPM != 96 {
		t.Errorf("ripped %s at %d bpm, %d bar(s), want 3/4 at 96", r.Meter, r.BPM, len(r.Bars))
	}
}

// TestASongInThreeEightChangesPatternsOnItsBarLines: a song in 3/8 swaps its
// melody every six steps, past the 64 steps the step counter used to wrap
// at, each bar's note sounding on its own bar line at its own pattern's pitch
func TestASongInThreeEightChangesPatternsOnItsBarLines(t *testing.T) {
	ae, _ := startLoopEngine(t)
	m := Meter{3, 8}
	var ids [2]PatternID
	for i, deg := range []int{0, 4} {
		id, err := ae.DefinePattern(&Pattern{Name: fmt.Sprint("note", deg), Steps: 6, Meter: m, Tracks: []Track{{Instr: InstrLead, Events: []Step{{Pos: 0, Vel: 0.9, Deg: deg, Oct: 2, Dur: 3}}}}})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	order := "011010011100101101110010" // 24 bars, 144 steps
	timeline := make([][MusicSlots]PatternID, len(order))
	for b, c := range order {
		timeline[b][1] = ids[c-'0']
	}
	const bpm = 120
	buf, err := ae.RenderTimeline(timeline, bpm, m, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	plainOnly(t)
	r, err := harnessRip(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	bar := float64(SamplesPerBar(bpm, m)) / AudioSampleRate
	pitch := [2]int{-1, -1}
	for b, c := range order {
		i := slices.IndexFunc(r.Notes, func(n RipNote) bool { return !n.Bass && math.Abs(n.Start-float64(b)*bar) < 0.04 })
		if i < 0 {
			t.Fatalf("bar %d: no note within 40 ms of its line at %.2fs", b, float64(b)*bar)
		}
		if k := c - '0'; pitch[k] < 0 {
			pitch[k] = r.Notes[i].MIDI
		} else if r.Notes[i].MIDI != pitch[k] {
			t.Errorf("bar %d plays %d, its pattern played %d before", b, r.Notes[i].MIDI, pitch[k])
		}
	}
	melody := slices.DeleteFunc(slices.Clone(r.Notes), func(n RipNote) bool { return n.Bass })
	if pitch[1] <= pitch[0] || len(melody) != len(order) {
		t.Errorf("pitches %v, %d melody notes for %d bars", pitch, len(melody), len(order))
	}
}

func energy(x []float64) float64 {
	var e float64
	for _, v := range x {
		e += v * v
	}
	return e / float64(max(len(x), 1))
}

// TestRipNoteBrightIsTheFundamentalsShare: the loop's melody played on a sine
// reads near one and brighter than on a saw, whose partials share the sum. Its
// root and fifth sound two octaves over the bass's, the bass's fourth partial
// covering their fundamentals, and are unmeasured rather than read through it;
// every other melody-register note is measured, and no bass note.
func TestRipNoteBrightIsTheFundamentalsShare(t *testing.T) {
	const bpm, bars = 140, 4
	ae, slots := startLoopEngine(t)
	covered := map[int]bool{DefaultRootNote + 24: true, StepPitch(DefaultRootNote, ScalePhrygian, 4, 0, 0) + 24: true}
	bright := func(wave string) float64 {
		if _, err := ae.DefineVoice(&VoiceDef{Name: "lead", Wave: wave, Cutoff: 2500, Q: 0.5, Attack: 0.005, Decay: 0.1, Sustain: 0.7, Release: 0.08}); err != nil {
			t.Fatal(err)
		}
		buf, err := ae.RenderMusic(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		plainOnly(t)
		r, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}.Samples(buf, AudioSampleRate)
		if err != nil {
			t.Fatal(err)
		}
		var sum float64
		var measured int
		for _, n := range r.Notes {
			unmeasured := n.Bright == RipUnmeasured
			if unmeasured != (n.Bass || covered[n.MIDI]) {
				t.Errorf("%s: MIDI %d at %.2fs, bass %v, reads %.2f", wave, n.MIDI, n.Start, n.Bass, n.Bright)
			}
			if !unmeasured {
				sum, measured = sum+n.Bright, measured+1
			}
		}
		if measured == 0 {
			t.Fatalf("%s: no note measured", wave)
		}
		return sum / float64(measured)
	}
	saw, sine := bright("saw"), bright("sine")
	t.Logf("mean bright: saw %.2f, sine %.2f", saw, sine)
	if sine < 0.9 || saw > sine-0.2 {
		t.Errorf("saw %.2f, sine %.2f", saw, sine)
	}
}

// TestNoteRenderAndDistances: a rendered note sounds and dies, mel frames of the
// same note are no distance apart and of another voice some, and bars are as far
// apart as the steps they do not share.
func TestNoteRenderAndDistances(t *testing.T) {
	saw := &VoiceDef{Name: "a", Wave: "saw", Cutoff: 2000, Q: 0.5, Attack: 0.005, Decay: 0.1, Sustain: 0.7, Release: 0.1}
	sine := &VoiceDef{Name: "b", Wave: "sine", Attack: 0.005, Decay: 0.1, Sustain: 0.7, Release: 0.1}
	note := RenderNote(saw, 60, 0.8, 0.3, 0.5)
	if len(note) < int(0.3*AudioSampleRate) || len(note) > int(0.8*AudioSampleRate) || energy(note[:1000]) == 0 {
		t.Fatalf("note of %d samples, head energy %g", len(note), energy(note[:1000]))
	}
	if tail := note[len(note)-100:]; energy(tail) > energy(note[:4410])/100 {
		t.Errorf("the note did not die away: %g vs %g", energy(tail), energy(note[:4410]))
	}
	a := MelFrames(note, AudioSampleRate)
	b := MelFrames(RenderNote(sine, 60, 0.8, 0.3, 0.5), AudioSampleRate)
	if MelDistance(a, a) != 0 || MelDistance(a, b) <= 0 {
		t.Errorf("distances %g and %g", MelDistance(a, a), MelDistance(a, b))
	}
	x := RipBar{Lines: [][]Step{{{Pos: 0, Deg: 0, Oct: 2}, {Pos: 4, Deg: 2, Oct: 2}}}}
	x.Drums[InstrKick] = []Step{{Pos: 0}, {Pos: 8}}
	y := x
	y.Lines = [][]Step{{{Pos: 0, Deg: 0, Oct: 2}, {Pos: 4, Deg: 3, Oct: 2}}}
	if d := BarDistance(&x, &x); d != 0 {
		t.Errorf("a bar is %g from itself", d)
	}
	if d := BarDistance(&x, &y); math.Abs(d-0.4) > 1e-9 {
		t.Errorf("one note of four changed is %g apart, want 0.4", d)
	}
	if d := BarDistance(&x, &RipBar{}); d != 1 {
		t.Errorf("a bar is %g from an empty one", d)
	}
}

// TestRipHearsASecondVoice: a sustained line under the melody, in its register,
// is heard by the second pass and lost without it, and the first pass's own
// notes are not traded for it.
func TestRipHearsASecondVoice(t *testing.T) {
	const bpm, bars = 140, 8
	ae, slots := startLoopEngine(t)
	pad, err := ae.DefinePattern(&Pattern{Name: "pad", Steps: 16, Role: RoleFill, Tracks: []Track{{Instr: InstrLead, Events: []Step{
		{Pos: 0, Vel: 0.7, Deg: 2, Oct: 1, Dur: 8}, {Pos: 8, Vel: 0.7, Deg: 4, Oct: 1, Dur: 8}}}}})
	if err != nil {
		t.Fatal(err)
	}
	slots[2] = pad
	buf, err := ae.RenderMusic(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := ExpectedRip(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil)
	plainOnly(t)
	// on the render's own grid: the pad's change on the third beat moves the
	// bar-line decoder, which is not the rule under test
	one := DefaultRipParams()
	one.SecondVoice = 0
	solo, err := Ripper{Params: one, FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	both, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	a, b := CompareRips(solo, want), CompareRips(both, want)
	// the pad's notes found: its two a bar, by step and absolute pitch, since
	// the pad moves the key the rip reads its degrees in
	padNotes := func(r *Rip) int {
		n := 0
		for _, bar := range r.Bars {
			for _, st := range append(slices.Clone(bar.Lines[0]), bar.Lines[1]...) {
				midi := StepPitch(r.Root, r.Scale, st.Deg, st.Oct, st.Acc)
				if st.Pos == 0 && midi == DefaultRootNote+15 || st.Pos == 8 && midi == DefaultRootNote+19 {
					n++
				}
			}
		}
		return n
	}
	t.Logf("one voice %+v, %d pad notes; two voices %+v, %d pad notes of %d", a, padNotes(solo), b, padNotes(both), 2*bars)
	// the second line's fragments may cost the melody a little, not more
	if padNotes(both) <= padNotes(solo) || b.Melody < a.Melody-0.05 {
		t.Errorf("the second pass found %d pad notes against %d, melody %.2f against %.2f", padNotes(both), padNotes(solo), b.Melody, a.Melody)
	}
	// the second line is a track of its own, through the lead until a voice is fitted
	under := 0
	for _, bar := range both.Bars {
		under += len(bar.Lines[1])
	}
	pats := both.Patterns("x", 8)
	i := slices.IndexFunc(pats, func(p *PatternDef) bool { return p.Name == "x_melody_1" })
	if under == 0 || i < 0 || len(pats[i].Track) != 2 || pats[i].Track[1].Instr != "lead" {
		t.Fatalf("%d under notes; melody pattern tracks %v", under, pats)
	}
	both.Lines[1].Voice = &VoiceDef{Name: "u", Wave: "sine"}
	if vs := both.Voices("x"); len(vs) != 1 || vs[0].Name != "x_under_voice" || both.Patterns("x", 8)[i].Track[1].Instr != "x_under_voice" {
		t.Errorf("the under voice names %v", vs)
	}
}

// twoLines renders two lines in the melody register on one voice, the lead's
// events in the melody slot and the counter's in the free slot, and rips the
// render with the lead rule given; it returns the rip and the two pitch sets,
// which are disjoint, so a step tells its line by pitch.
func twoLines(t *testing.T, leadEvs, counterEvs []Step, lead LeadRule) (*Rip, map[int]bool, map[int]bool) {
	t.Helper()
	const bpm, bars = 120, 8
	ae, slots := startLoopEngine(t)
	l, err := ae.DefinePattern(&Pattern{Name: "lead", Steps: 32, Role: RoleMelody, Tracks: []Track{{Instr: InstrLead, Events: leadEvs}}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := ae.DefinePattern(&Pattern{Name: "counter", Steps: 32, Role: RoleFill, Tracks: []Track{{Instr: InstrLead, Events: counterEvs}}})
	if err != nil {
		t.Fatal(err)
	}
	slots[1], slots[2] = l, c
	buf, err := ae.RenderMusic(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	plainOnly(t)
	r, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}, Lead: lead}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	pitches := func(evs []Step) map[int]bool {
		m := map[int]bool{}
		for _, e := range evs {
			m[StepPitch(DefaultRootNote, ScalePhrygian, e.Deg, e.Oct, 0)] = true
		}
		return m
	}
	return r, pitches(leadEvs), pitches(counterEvs)
}

// linesHeard counts the lead's and the counter's pitches in the melody line
// and in the under line of a rip
func linesHeard(r *Rip, leadSet, counterSet map[int]bool) (leadIn, counterIn [2]int) {
	for _, bar := range r.Bars {
		for i, line := range [2][]Step{bar.Lines[0], bar.Lines[1]} {
			for _, st := range line {
				switch m := StepPitch(r.Root, r.Scale, st.Deg, st.Oct, st.Acc); {
				case leadSet[m]:
					leadIn[i]++
				case counterSet[m]:
					counterIn[i]++
				}
			}
		}
	}
	return
}

// TestRipKeepsTheLeadThroughACrossing: a loud lead in quarters and a quieter
// counter line in eighths on one voice, a fourth under the lead one bar and a
// fifth over it the next. Told the lead is the louder, the rip keeps each line's
// notes on its side through the crossing, where a line told by pitch order or by
// the louder frame changes hands.
func TestRipKeepsTheLeadThroughACrossing(t *testing.T) {
	const bars = 8
	var leadEvs, counterEvs []Step
	for i, d := range [...]int{4, 5, 6, 5, 4, 5, 6, 5} {
		leadEvs = append(leadEvs, Step{Pos: 4 * i, Vel: 1, Deg: d, Oct: 2, Dur: 4})
	}
	for i, d := range [...]int{1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 2} {
		counterEvs = append(counterEvs, Step{Pos: 2 * i, Vel: 0.65, Deg: d, Oct: 2 + i/8, Dur: 2})
	}
	r, leadSet, counterSet := twoLines(t, leadEvs, counterEvs, LeadLoud)
	leadIn, counterIn := linesHeard(r, leadSet, counterSet)
	t.Logf("melody line: %d lead notes, %d counter notes; under line: %d lead, %d counter; %d lead and %d counter notes played", leadIn[0], counterIn[0], leadIn[1], counterIn[1], 4*bars, 8*bars)
	if leadIn[0] < 3*bars || counterIn[0] > bars || counterIn[1] < 3*bars {
		t.Errorf("the lead did not hold its line: melody %d lead %d counter, under %d lead %d counter", leadIn[0], counterIn[0], leadIn[1], counterIn[1])
	}
}

// TestRipTellsTheLeadByItsCharacter: a softer lead in eighths under a louder
// counter line in half notes, a fourth under the lead one bar and a fifth over
// it the next, on one voice. The decoder follows the louder line, which is the
// counter here, so the notes are parted into lines by what each keeps, its
// pitch, its lengths and its strength, and the busier line is the melody.
func TestRipTellsTheLeadByItsCharacter(t *testing.T) {
	const bars = 8
	var leadEvs, counterEvs []Step
	for i, d := range [...]int{4, 5, 6, 5, 4, 5, 6, 5, 4, 5, 6, 5, 4, 5, 6, 5} {
		leadEvs = append(leadEvs, Step{Pos: 2 * i, Vel: 0.6, Deg: d, Oct: 2, Dur: 2})
	}
	for i, d := range [...]int{1, 2, 1, 2} {
		counterEvs = append(counterEvs, Step{Pos: 8 * i, Vel: 1, Deg: d, Oct: 2 + i/2, Dur: 8})
	}
	r, leadSet, counterSet := twoLines(t, leadEvs, counterEvs, LeadBusy)
	leadIn, counterIn := linesHeard(r, leadSet, counterSet)
	t.Logf("melody line: %d lead notes, %d counter notes; under line: %d lead, %d counter; %d lead and %d counter notes played", leadIn[0], counterIn[0], leadIn[1], counterIn[1], 8*bars, 2*bars)
	if leadIn[0] < 6*bars || counterIn[0] > bars || counterIn[1] < bars {
		t.Errorf("the softer lead did not hold its line: melody %d lead %d counter, under %d lead %d counter", leadIn[0], counterIn[0], leadIn[1], counterIn[1])
	}
}

// TestATieInThePartingGoesToTheEarlierOtherLine: after a dyad, a note three
// semitones from one and six from the other joins either at one cost, the
// nearer dearer by a change of line, last or under a note it sounds with. Read
// from the last note back it stays off the line whose last note came earlier,
// every run, though a walk of the states as made meets the rival first.
func TestATieInThePartingGoesToTheEarlierOtherLine(t *testing.T) {
	note := func(start, end, midi int) ripNote { return ripNote{start: start, end: end, midi: midi, strength: 0.5} }
	held, sixth, third := note(0, 16, 60), note(12, 16, 69), note(16, 80, 63)
	for _, notes := range [][]ripNote{{held, sixth, third}, {held, sixth, third, note(17, 81, 48)}} {
		for range 20 {
			line := map[int]bool{}
			for _, n := range streams(slices.Clone(notes), RipFrameSec, LeadBusy) {
				line[n.midi] = n.second
			}
			if line[63] != line[69] || line[60] == line[69] || len(notes) == 4 && line[48] != line[60] {
				t.Fatalf("%d notes: the line of each pitch, second or not: %v", len(notes), line)
			}
		}
	}
}

// TestALineHoldsOnePlayer: where the front end says who plays, each player is a
// line, the registers' lists left as they are: a guitar's chord and low strings
// one, a singer's notes another, the melody unless the word names the lower, a
// piano's a third, a bass's the bass, a note told nothing the nearest told note's;
// with no singer the melody is the line of the most notes, not a few short ones
func TestALineHoldsOnePlayer(t *testing.T) {
	guitar, low := said(map[string]float64{"guitar": 0.9, "bass": 0.1}), said(map[string]float64{"guitar": 0.6, "bass": 0.4})
	voice, bassist := said(map[string]float64{"voice": 0.5, "guitar": 0.4}), said(map[string]float64{"bass": 0.8, "guitar": 0.2})
	note := func(start, end, midi int, s []float64) ripNote {
		return ripNote{start: start, end: end, midi: midi, strength: 0.5, said: s}
	}
	var bass, melody []ripNote
	for bar := range 4 {
		at := 100 * bar
		bass = append(bass, note(at, at+90, 40, low), note(at, at+90, 47, guitar), note(at, at+90, 33, bassist), note(at+50, at+90, 28, bassist))
		melody = append(melody, note(at, at+90, 52, guitar), note(at, at+90, 56, guitar), note(at, at+90, 59, guitar))
		melody = append(melody, note(at+10, at+40, 64, voice), note(at+40, at+70, 66, voice), note(at+70, at+95, 67, voice))
		melody = append(melody, note(at+20, at+22, 71, said(map[string]float64{"piano": 0.7, "voice": 0.3})))
	}
	melody = append(melody, note(452, 470, 70, nil))
	bass = append(bass, note(450, 490, 26, bassist))
	unsung := slices.DeleteFunc(slices.Clone(melody), func(n ripNote) bool { return slices.Contains([]int{64, 66, 67}, n.midi) })
	for _, c := range []struct {
		lead LeadRule
		top  string
	}{{LeadSung, "guitar"}, {LeadBusy, "piano"}} {
		if _, _, lines := players(slices.Clone(bass), slices.Clone(unsung), nil, RipFrameSec, c.lead); len(lines) == 0 || lines[0] != c.top {
			t.Errorf("no singer, lead %s: lines %v, want the %s's first", c.lead, lines, c.top)
		}
	}
	for _, c := range []struct {
		lead  LeadRule
		lines []string
	}{{LeadSung, []string{"voice", "guitar", "piano"}}, {LeadLow, []string{"guitar", "voice", "piano"}}} {
		b, m, lines := players(slices.Clone(bass), slices.Clone(melody), nil, RipFrameSec, c.lead)
		if len(b) != len(bass) || len(m) != len(melody) {
			t.Errorf("lead %s: the registers' lists moved: %d and %d notes of %d and %d", c.lead, len(b), len(m), len(bass), len(melody))
		}
		line := map[int][]string{}
		for _, n := range slices.Concat(b, m) {
			name := "bass"
			if n.line >= 0 {
				name = lines[n.line]
			}
			if n.second != (n.line > 0) {
				t.Errorf("lead %s: MIDI %d on line %d, second %v", c.lead, n.midi, n.line, n.second)
			}
			line[n.midi] = append(line[n.midi], name)
		}
		if !slices.Equal(lines, c.lines) {
			t.Errorf("lead %s: lines %v, want %v", c.lead, lines, c.lines)
		}
		for midi, want := range map[int]string{40: "guitar", 47: "guitar", 52: "guitar", 59: "guitar", 64: "voice", 67: "voice", 71: "piano", 33: "bass", 28: "bass", 70: "bass"} {
			if got := line[midi]; len(got) == 0 || slices.ContainsFunc(got, func(l string) bool { return l != want }) {
				t.Errorf("lead %s: MIDI %d on %v, want each on %s", c.lead, midi, got, want)
			}
		}
	}
}

// said is what a front end says plays a note, a share a family
func said(shares map[string]float64) []float64 {
	s := make([]float64, RipVoiceSize)
	for name, v := range shares {
		s[slices.Index(RipFamilies[:], name)] = v
	}
	return s
}

// told is n notes of a pitch, one every so many frames from a frame on, each
// sounding long frames and said to be played as shares has it
func told(n, from, every, long, midi int, shares map[string]float64) (out []ripNote) {
	for i := range n {
		at := from + i*every
		out = append(out, ripNote{start: at, end: at + long, midi: midi, strength: 0.5, said: said(shares)})
	}
	return out
}

// thinBand is a guitar's 30 notes and a piano's 20 from a frame on, 20 frames each,
// every one within thinReach of the others
func thinBand(from int) []ripNote {
	return slices.Concat(told(30, from, 25, 20, 50, map[string]float64{"guitar": 0.9}), told(20, from, 40, 20, 70, map[string]float64{"piano": 0.9}))
}

// blown is a wind's notes, one every 25 frames from a frame on, each sounding long
// frames and said to be a wind's by its share of sure, a piano's by the rest
func blown(from, long int, sure ...float64) (out []ripNote) {
	for i, s := range sure {
		out = append(out, told(1, from+25*i, 0, long, 80, map[string]float64{"winds": s, "piano": 1 - s})...)
	}
	return out
}

// dealt checks that the notes of end on the line of want, dealt to the players
// beside others and those a live rip froze before
func dealt(t *testing.T, what string, of, others, past []ripNote, want string) {
	t.Helper()
	_, m, lines := players(nil, slices.Concat(of, others), past, RipFrameSec, LeadSung)
	if len(m) != len(of)+len(others) {
		t.Errorf("%s: %d notes of %d", what, len(m), len(of)+len(others))
	}
	for _, n := range m[:len(of)] {
		if got := lines[n.line]; got != want {
			t.Errorf("%s: the one at frame %d on the %s's line, want the %s's", what, n.start, got, want)
		}
	}
}

// TestAThinLineGivesItsNotesToTheNextPlayer: a wind's three notes among a guitar's
// and a piano's go to the player they were said to be next of those who play there,
// or to the nearest note's where they were said to be neither. In reach of the
// wind's own line, heard now or before a live rip's window, they stay, as a
// singer's do, and as one does where nobody plays more.
func TestAThinLineGivesItsNotesToTheNextPlayer(t *testing.T) {
	wind, neither := map[string]float64{"winds": 0.4, "synth": 0.3, "piano": 0.2, "guitar": 0.1}, map[string]float64{"winds": 0.6, "synth": 0.4}
	three := func(midi int, shares map[string]float64) []ripNote { return told(3, 0, 200, 20, midi, shares) }
	band, reach := thinBand(0), int(math.Floor(thinReach/RipFrameSec))
	for _, c := range []struct {
		what             string
		of, others, past []ripNote
		want             string
	}{
		{"a wind's three", three(80, wind), band, nil, "piano"},
		{"a wind's three, its line out of reach", three(80, wind), slices.Concat(band, told(12, 401+reach, 5, 20, 84, wind)), nil, "piano"},
		{"three said to be neither, high", three(80, neither), band, nil, "piano"},
		{"three said to be neither, low", three(45, neither), band, nil, "guitar"},
		{"a wind's three in reach of its line", three(80, wind), slices.Concat(band, told(4, reach-3, 1, 20, 84, wind)), nil, "winds"},
		{"a wind's three after its line froze", three(80, wind), band, told(4, 400-reach, 1, 20, 84, wind), "winds"},
		{"a singer's three", three(80, map[string]float64{"voice": 0.5, "piano": 0.4}), band, nil, "voice"},
		{"one where nobody plays more", told(1, 0, 0, 20, 80, wind), told(1, 0, 0, 20, 50, map[string]float64{"guitar": 0.9}), nil, "winds"},
	} {
		dealt(t, c.what, c.of, c.others, c.past, c.want)
	}
}

// TestALineIsThinByHowManyNotesItHolds: a wind's one note goes to the piano's line
// however long it sounds and surely it is the wind's, and so do three of some 300,
// 1%, where two stay, or four of 300. Short and named unsurely, eight go, or 20 of
// 270, 8%, where nine stay, or 30 of 280.
func TestALineIsThinByHowManyNotesItHolds(t *testing.T) {
	for _, c := range []struct {
		n, bands, long int
		sure           float64
		want           string
	}{
		{1, 1, 60, 0.95, "piano"}, {2, 1, 60, 0.95, "winds"}, {3, 6, 60, 0.95, "piano"}, {4, 6, 60, 0.95, "winds"},
		{8, 1, 4, 0.6, "piano"}, {9, 1, 4, 0.6, "winds"}, {20, 5, 4, 0.6, "piano"}, {30, 5, 4, 0.6, "winds"},
	} {
		dealt(t, fmt.Sprintf("%d of %d, %.2f a wind's", c.n, c.n+50*c.bands, c.sure), blown(0, c.long, slices.Repeat([]float64{c.sure}, c.n)...), slices.Repeat(thinBand(0), c.bands), nil, c.want)
	}
}

// TestALineIsThinByHowLongItSounds: three notes named unsurely go to the piano's
// line where they hold 8% of the time the notes in reach sound or less, and stay
// where they hold more; what the wind played long before their reach is not counted.
func TestALineIsThinByHowLongItSounds(t *testing.T) {
	unsure := []float64{0.6, 0.6, 0.6}
	dealt(t, "three of 28 frames, 7.7% of the time", blown(0, 28, unsure...), thinBand(0), nil, "piano")
	dealt(t, "three of 30, 8.3%", blown(0, 30, unsure...), thinBand(0), nil, "winds")
	dealt(t, "three of 28, long ones out of reach", blown(2000, 28, unsure...), slices.Concat(blown(0, 90, unsure...), thinBand(2000)), nil, "piano")
}

// TestALineIsThinByHowSurelyItIsNamed: three short notes go to the piano's line where
// they were said to be a wind's by less than 0.7 of their sound on average, the surest
// with them, and stay where by more, the least sure with them; what the wind played
// surely before their reach is not counted.
func TestALineIsThinByHowSurelyItIsNamed(t *testing.T) {
	for _, c := range []struct {
		sure []float64
		want string
	}{{[]float64{0.65, 0.65, 0.65}, "piano"}, {[]float64{0.75, 0.75, 0.75}, "winds"}, {[]float64{0.95, 0.55, 0.55}, "piano"}, {[]float64{0.95, 0.95, 0.55}, "winds"}} {
		dealt(t, fmt.Sprintf("three said to be a wind's by %v", c.sure), blown(0, 4, c.sure...), thinBand(0), nil, c.want)
	}
	dealt(t, "three by 0.65, sure ones out of reach", blown(2000, 4, 0.65, 0.65, 0.65), slices.Concat(blown(0, 4, 0.95, 0.95, 0.95), thinBand(2000)), nil, "piano")
}

// TestRipKeepsABassLineThatClimbs: a bass line on F3 and G3, above the E3 the
// bass register's rows end at, stays the bass line, heard by the bass decoder
// where it reaches over the melody's rows; and a melody that dips to G3 over a
// low bass keeps its note, since the note continues the melody, not the bass.
func TestRipKeepsABassLineThatClimbs(t *testing.T) {
	const bpm, bars = 120, 4
	f3, g3 := StepPitch(DefaultRootNote, ScalePhrygian, 1, 1, 0), StepPitch(DefaultRootNote, ScalePhrygian, 2, 1, 0)
	count := func(r *Rip) (inBass, inMelody int) {
		for _, bar := range r.Bars {
			for _, st := range bar.Bass {
				if m := StepPitch(r.Root, r.Scale, st.Deg, st.Oct, st.Acc); m == f3 || m == g3 {
					inBass++
				}
			}
			for _, st := range append(slices.Clone(bar.Lines[0]), bar.Lines[1]...) {
				if m := StepPitch(r.Root, r.Scale, st.Deg, st.Oct, st.Acc); m == f3 || m == g3 {
					inMelody++
				}
			}
		}
		return
	}
	ae, slots := startLoopEngine(t)
	high, err := ae.DefinePattern(&Pattern{Name: "high", Steps: 16, Role: RoleBass, Tracks: []Track{{Instr: InstrBass, Events: []Step{
		{Pos: 0, Vel: 0.9, Deg: 1, Oct: 1, Dur: 4}, {Pos: 8, Vel: 0.9, Deg: 2, Oct: 1, Dur: 4}}}}})
	if err != nil {
		t.Fatal(err)
	}
	// a melody that dips: the tune's run with its third note a G3, over the low bass
	dip, err := ae.DefinePattern(&Pattern{Name: "dip", Steps: 16, Role: RoleMelody, Tracks: []Track{{Instr: InstrLead, Events: []Step{
		{Pos: 0, Vel: 0.9, Deg: 4, Oct: 1, Dur: 2}, {Pos: 2, Vel: 0.8, Deg: 3, Oct: 1, Dur: 2}, {Pos: 4, Vel: 0.9, Deg: 2, Oct: 1, Dur: 2}, {Pos: 6, Vel: 0.8, Deg: 3, Oct: 1, Dur: 2},
		{Pos: 8, Vel: 0.9, Deg: 4, Oct: 1, Dur: 2}, {Pos: 10, Vel: 0.8, Deg: 5, Oct: 1, Dur: 2}, {Pos: 12, Vel: 0.8, Deg: 6, Oct: 1, Dur: 2}, {Pos: 14, Vel: 0.9, Deg: 0, Oct: 2, Dur: 2}}}}})
	if err != nil {
		t.Fatal(err)
	}
	climb := slots
	climb[3] = high
	buf, err := ae.RenderMusic(climb, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	plainOnly(t)
	r, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	if inBass, inMelody := count(r); inBass < bars || inMelody > 1 {
		t.Errorf("the climbing bass line: %d notes in the bass line, %d in the melody register, of %d played", inBass, inMelody, 2*bars)
	}
	dipped := slots
	dipped[1] = dip
	buf, err = ae.RenderMusic(dipped, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	r, err = Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	if inBass, inMelody := count(r); inMelody < bars/2 || inBass > 1 {
		t.Errorf("the dipping melody: %d G3 notes in the melody register, %d in the bass line, of %d played", inMelody, inBass, bars)
	}
}

// TestAReleaseEndsANoteStillSounding: a front end that hears each pitch let go
// ends a note there though a pedal keeps it sounding, the note as hard as the front
// end heard it struck; while it rings on, only a strike over StrikeAgain starts another.
func TestAReleaseEndsANoteStillSounding(t *testing.T) {
	const frames = 200
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, frames), Salience: make([]float32, frames*RipPitches),
		Strike: make([]float32, frames*RipPitches), Release: make([]float32, frames*RipPitches), Velocity: make([]float32, frames*RipPitches)}
	at := func(t, midi int) int { return t*RipPitches + midi - RipMinMIDI }
	for t := 10; t < frames; t++ {
		f.Salience[at(t, 72)] = 0.9
	}
	f.Strike[at(10, 72)], f.Velocity[at(10, 72)], f.Release[at(120, 72)] = 0.99, 0.4, 0.95
	f.Strike[at(150, 72)], f.Strike[at(170, 72)] = 0.9, 0.99
	got := f.strikes(RipMelodyLow, RipMaxMIDI, DefaultRipParams(), nil)
	if len(got) != 2 || got[0].start != 10 || got[0].end != 120 || got[0].vel != float64(float32(0.4)) || got[1].start != 170 {
		t.Errorf("notes %+v, want one from 10 to 120 at velocity 0.4 and one from 170", got)
	}
}

// pedalFrames is pitches struck in turn under a pedal and strikes that start no
// note, as a front end that hears each pitch struck gives them, with the frames
// each strike peaks on, and the notes (midi, start, end) the strikes read
func pedalFrames() (f *RipFrames, struck []int, want [][3]int) {
	const frames = 300
	f = &RipFrames{Hop: RipFrameSec, Flux: make([]float64, frames), Salience: make([]float32, frames*RipPitches), Strike: make([]float32, frames*RipPitches)}
	for _, n := range []struct {
		midi, at, end int
		strike        float32
	}{{72, 0, 250, 0.99}, {76, 40, 250, 0.99}, {79, 80, 250, 0.99}, {72, 150, 250, 0.99}, {84, 0, 100, 0.95}, {67, 200, 200, 0.99}, {76, 45, 45, 0.99},
		{74, 260, 266, 0.99}, {74, 268, 290, 0.99}, {79, 120, 120, 0.9}, {45, 220, 220, 0.99}, {69, 220, 240, 0.97},
		{79, 180, 180, 0.97}, {80, 180, 200, 0.99}} {
		f.Strike[n.at*RipPitches+n.midi-RipMinMIDI] = n.strike
		for t := n.at; t < n.end; t++ {
			f.Salience[t*RipPitches+n.midi-RipMinMIDI] = 0.9
			if n.midi == 84 { // the octave's partial heard louder than the note under it
				f.Salience[t*RipPitches+n.midi-RipMinMIDI] = 0.95
			}
		}
		struck = append(struck, n.at)
	}
	return f, struck, [][3]int{{72, 0, 150}, {76, 40, 250}, {79, 80, 250}, {72, 150, 250}, {80, 180, 200}, {69, 220, 240}, {74, 260, 266}}
}

// played is the notes (midi, start, end) a register's decoder reads
func played(notes []ripNote) (got [][3]int) {
	for _, n := range notes {
		got = append(got, [3]int{n.midi, n.start, n.end})
	}
	return got
}

// TestStrikesStartNotesWhileOthersRing: under a pedal, three pitches struck in turn
// ring on together and one struck again while it rings is two notes. A strike whose
// pitch never sounds, a weaker one an octave over a note struck, one again within
// StrikeGap, and one of a ringing pitch under StrikeAgain or under a neighbor's are
// none; a bass strike two octaves under hides no melody note.
func TestStrikesStartNotesWhileOthersRing(t *testing.T) {
	f, _, want := pedalFrames()
	if got := played(f.strikes(RipMelodyLow, RipMaxMIDI, DefaultRipParams(), nil)); !slices.Equal(got, want) {
		t.Errorf("notes (midi, start, end) %v, want %v", got, want)
	}
}

// glideFrames is the frames a front end that hears each pitch's cents gives of one
// sound at at[t] cents from MIDI 0, none where it is 0: the nearest pitch's cell
// sounding, each cell within a semitone naming it, every reading to err cents
func glideFrames(at []float64, err float32) *RipFrames {
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, len(at))}
	for _, h := range [...]*[]float32{&f.Salience, &f.Strike, &f.Cents, &f.CentsError} {
		*h = make([]float32, len(at)*RipPitches)
	}
	for t, c := range at {
		row := t*RipPitches - RipMinMIDI
		for m := RipMinMIDI; m < RipMaxMIDI; m++ {
			f.CentsError[row+m] = err
		}
		if c == 0 {
			continue
		}
		near := int(math.Round(c / 100))
		f.Salience[row+near] = 0.9
		for m := near - 1; m <= near+1; m++ {
			if off := c - 100*float64(m); math.Abs(off) <= 100 {
				f.Cents[row+m] = float32(off)
			}
		}
	}
	return f
}

// sung is a sound's frequency a frame over n frames: level cents from frame from to
// frame to, then each further (level, to) reached in a straight line from the last
func sung(n, from int, level float64, to int, then ...float64) []float64 {
	at := make([]float64, n)
	for t := from; t < to; t++ {
		at[t] = level
	}
	for i := 0; i+1 < len(then); i += 2 {
		for t := to; t < int(then[i+1]); t++ {
			at[t] = level + (then[i]-level)*float64(t-to)/(then[i+1]-float64(to))
		}
		level, to = then[i], int(then[i+1])
	}
	return at
}

// heardNotes is the melody register's notes as strikes reads them: pitch, start, end
func heardNotes(f *RipFrames) (got [][3]int, notes []ripNote) {
	notes = f.strikes(RipBassTop, RipMaxMIDI, DefaultRipParams(), nil)
	for _, n := range notes {
		got = append(got, [3]int{n.midi, n.start, n.end})
	}
	return got, notes
}

// TestAGlideAcrossABoundaryIsOneBentNote: a note that glides a semitone up at its
// end is one note at the pitch it rested on, bent by what it moved from where it
// left, the cell it passed into struck or not, and the note surely struck where
// it lands is its own. Readings the front end is unsure of join nothing.
func TestAGlideAcrossABoundaryIsOneBentNote(t *testing.T) {
	at := sung(120, 10, 6000, 60, 6100, 80, 6100, 110)
	for _, struck := range []float32{0, 0.85} {
		f := glideFrames(at, 5)
		f.Strike[10*RipPitches+60-RipMinMIDI], f.Strike[70*RipPitches+61-RipMinMIDI], f.Strike[80*RipPitches+61-RipMinMIDI] = 0.99, struck, 0.99
		got, notes := heardNotes(f)
		if want := [][3]int{{60, 10, 80}, {61, 80, 110}}; !slices.Equal(got, want) {
			t.Fatalf("the cell passed into struck at %v: notes (midi, start, end) %v, want %v", struck, got, want)
		}
		if n := notes[0]; math.Abs(n.bend-0.95) > 0.05 || math.Abs(n.bendAt-50.0/70) > 0.05 || notes[1].bend != 0 {
			t.Errorf("the cell passed into struck at %v: bent %v from %v of its length, want a semitone from 0.71; the next bent %v", struck, n.bend, n.bendAt, notes[1].bend)
		}
		f = glideFrames(at, 60)
		f.Strike[10*RipPitches+60-RipMinMIDI], f.Strike[70*RipPitches+61-RipMinMIDI], f.Strike[80*RipPitches+61-RipMinMIDI] = 0.99, struck, 0.99
		got, notes = heardNotes(f)
		want := [][3]int{{60, 10, 70}, {61, 70, 80}, {61, 80, 110}}
		if struck == 0 {
			want = slices.Delete(want, 1, 2)
		}
		if !slices.Equal(got, want) || notes[0].bend != 0 {
			t.Errorf("readings unsure, the cell passed into struck at %v: notes %v, the first bent %v, want %v unbent", struck, got, notes[0].bend, want)
		}
	}
}

// TestAStepThatLandsAndStaysIsTwoNotes: a note struck softly a semitone over the
// last as it ends is its own, the last ending there though its cell sounds on,
// naming the new one; and a sound that slides a tone up with no strike and stays
// is two notes, the first bent by its slide.
func TestAStepThatLandsAndStaysIsTwoNotes(t *testing.T) {
	f := glideFrames(sung(120, 10, 6000, 50, 6100, 50, 6100, 100), 5)
	f.Strike[10*RipPitches+60-RipMinMIDI], f.Strike[50*RipPitches+61-RipMinMIDI] = 0.99, 0.9
	for u := 50; u < 59; u++ {
		f.Salience[u*RipPitches+60-RipMinMIDI] = 0.5
	}
	if got, _ := heardNotes(f); !slices.Equal(got, [][3]int{{60, 10, 50}, {61, 50, 100}}) {
		t.Errorf("a struck step: notes (midi, start, end) %v, want 60 to frame 50 and 61 from it", got)
	}
	f = glideFrames(sung(120, 10, 6000, 50, 6200, 56, 6200, 100), 5)
	f.Strike[10*RipPitches+60-RipMinMIDI] = 0.99
	got, notes := heardNotes(f)
	if !slices.Equal(got, [][3]int{{60, 10, 55}, {62, 55, 100}}) || notes[0].bend < 1 || notes[0].bendAt < 0.85 || notes[1].bend != 0 {
		t.Errorf("a slide that lands: notes %v, the first bent %v from %v, want 60 bent over a semitone late and 62 from frame 55", got, notes[0].bend, notes[0].bendAt)
	}
}

// TestAScoopTakesThePitchItSettlesOn: a note struck two semitones under the pitch
// it slides up to and rests on is one note of that pitch from its strike, unbent.
func TestAScoopTakesThePitchItSettlesOn(t *testing.T) {
	f := glideFrames(sung(120, 10, 5810, 10, 6000, 22, 6000, 80), 5)
	f.Strike[10*RipPitches+58-RipMinMIDI], f.Velocity = 0.99, make([]float32, 120*RipPitches)
	f.Velocity[10*RipPitches+58-RipMinMIDI] = 0.7
	got, notes := heardNotes(f)
	if !slices.Equal(got, [][3]int{{60, 10, 80}}) || notes[0].bend != 0 || notes[0].vel != float64(float32(0.7)) {
		t.Errorf("notes (midi, start, end) %v bent %v at velocity %v, want one of 60 from its strike, unbent, as hard as struck", got, notes[0].bend, notes[0].vel)
	}
}

// TestANoteStruckAgainWithItsFrequencyUnbrokenIsOne: a note that sways into the
// next cell and back, each cell struck as the sound enters it, is one note; a
// sure strike as it comes back starts another.
func TestANoteStruckAgainWithItsFrequencyUnbrokenIsOne(t *testing.T) {
	for _, again := range []float32{0.9, 0.99} {
		f := glideFrames(sung(120, 10, 6045, 30, 6062, 30, 6062, 40, 6045, 40, 6045, 80), 5)
		f.Strike[10*RipPitches+60-RipMinMIDI], f.Strike[30*RipPitches+61-RipMinMIDI], f.Strike[40*RipPitches+60-RipMinMIDI] = 0.99, 0.85, again
		want := [][3]int{{60, 10, 80}}
		if again > 0.95 {
			want = [][3]int{{60, 10, 40}, {60, 40, 80}}
		}
		if got, notes := heardNotes(f); !slices.Equal(got, want) || notes[0].bend != 0 {
			t.Errorf("struck again at %v: notes (midi, start, end) %v, the first bent %v, want %v unbent", again, got, notes[0].bend, want)
		}
	}
}

// TestAPitchStruckTwiceAtOnceIsOneNote: a pitch surely struck twice within
// MinNote is one note, from the surer strike, whichever came first.
func TestAPitchStruckTwiceAtOnceIsOneNote(t *testing.T) {
	for _, c := range [...]struct {
		first, second float32
		want          int
	}{{0.98, 0.97, 10}, {0.96, 0.99, 13}} {
		f := glideFrames(sung(120, 10, 6000, 60), 5)
		f.Strike[10*RipPitches+60-RipMinMIDI], f.Strike[13*RipPitches+60-RipMinMIDI] = c.first, c.second
		if got, _ := heardNotes(f); !slices.Equal(got, [][3]int{{60, c.want, 60}}) {
			t.Errorf("struck at %v and three frames on at %v: notes (midi, start, end) %v, want one of 60 from frame %d", c.first, c.second, got, c.want)
		}
	}
}

// TestAPianoAndASingerHaveAShortestNoteOfTheirOwn: where a set names them, a note
// the front end says a piano plays may be shorter than MinNote, and one it says a
// singer does lasts longer or, as a strike a judge brings back, is none; any other
// player's is held to MinNote, as is one told nothing and one whose own is 0.
func TestAPianoAndASingerHaveAShortestNoteOfTheirOwn(t *testing.T) {
	const at, midi = 100, 60
	unset := DefaultRipParams() // MinNote is 5 frames, the set's MinPiano 3 and MinSung 11
	set, err := LoadRipParams([]byte("[rip]\nmin_piano = 0.0383\nmin_sung = 0.1312\n"))
	if err != nil {
		t.Fatal(err)
	}
	pianos, singers := set, set
	pianos.MinSung, singers.MinPiano = 0, 0
	for _, c := range [...]struct {
		player              string
		p                   RipParams
		sounds, lasts, back int // frames its pitch sounds, those its note has as struck and as a judge brings it back, 0 for none
	}{{"piano", set, 4, 4, 4}, {"voice", set, 8, 11, 0}, {"guitar", set, 4, 5, 0}, {"guitar", set, 8, 8, 8}, {"", set, 4, 5, 0},
		{"piano", unset, 4, 5, 0}, {"voice", unset, 8, 8, 8}, {"piano", singers, 4, 5, 0}, {"voice", pianos, 4, 5, 0}} {
		for _, cents := range []bool{false, true} {
			f := accFrames(200, []ripNote{{start: 0, end: 200, midi: 67}, {start: at, end: at + c.sounds, midi: midi}}, nil)
			if cents {
				f.Cents, f.CentsError = make([]float32, len(f.Salience)), slices.Repeat([]float32{5}, len(f.Salience))
			}
			f.VoiceAt, f.Voices = slices.Repeat([]uint8{255}, 200*RipVoiceCells), make([]uint8, 200*RipVoiceCells*RipVoiceSize)
			for u := range 200 {
				if k := slices.Index(RipFamilies[:], c.player); k >= 0 {
					f.VoiceAt[u*RipVoiceCells], f.Voices[u*RipVoiceCells*RipVoiceSize+k] = midi-RipMinMIDI, 255
				}
			}
			want := [][3]int{{67, 0, 200}, {midi, at, at + c.lasts}}
			if got := played(f.strikes(RipBassTop, RipMaxMIDI, c.p, nil)); !slices.Equal(got, want) {
				t.Errorf("%q sounding %d frames, min_piano %v, min_sung %v, cents %v: notes (midi, start, end) %v, want %v", c.player, c.sounds, c.p.MinPiano, c.p.MinSung, cents, got, want)
			}
			n, back := &accNote{ripNote: ripNote{start: at, midi: midi}}, 0
			if f.accRuns(n, c.p, [2]float64{0.9, 0.9}) {
				back = n.end - n.start
			}
			if back != c.back {
				t.Errorf("%q sounding %d frames, min_piano %v, min_sung %v: brought back for %d frames, want %d", c.player, c.sounds, c.p.MinPiano, c.p.MinSung, back, c.back)
			}
		}
	}
}

// TestAWaveringNoteKeepsItsPitch: a note sung sharp whose pitch wanders by more
// than the errors stated for it rests all the same: the edge of its sway, which
// the next cell holds for MinNote, neither names it nor is a note.
func TestAWaveringNoteKeepsItsPitch(t *testing.T) {
	f := glideFrames(sung(120, 10, 6022, 10, 6036, 50, 6066, 51, 6066, 60, 6036, 61, 6022, 90), 2)
	f.Strike[10*RipPitches+60-RipMinMIDI] = 0.99
	if got, notes := heardNotes(f); !slices.Equal(got, [][3]int{{60, 10, 90}}) || notes[0].bend != 0 {
		t.Errorf("notes (midi, start, end) %v, want one of 60 unbent", got)
	}
}

// TestAStepSungUnbrokenIsTwoNotes: a sound that steps a semitone up without a
// break and wanders there by more than the errors stated for it is two notes, the
// second struck too softly to start one by itself; and a step of less, which a
// lean could be, is two where the second is surely struck and else one, of the
// pitch it rests on longest.
func TestAStepSungUnbrokenIsTwoNotes(t *testing.T) {
	f := glideFrames(sung(120, 10, 5805, 40, 5905, 43, 5925, 90), 2)
	f.Strike[10*RipPitches+58-RipMinMIDI], f.Strike[42*RipPitches+59-RipMinMIDI] = 0.99, 0.85
	if got, _ := heardNotes(f); !slices.Equal(got, [][3]int{{58, 10, 42}, {59, 42, 90}}) {
		t.Errorf("a semitone: notes (midi, start, end) %v, want 58 and 59 from frame 42", got)
	}
	for _, second := range []float32{0.85, 0.93} {
		f := glideFrames(sung(120, 10, 5940, 40, 6010, 43, 6010, 90), 2)
		f.Strike[10*RipPitches+59-RipMinMIDI], f.Strike[42*RipPitches+60-RipMinMIDI] = 0.99, second
		want := [][3]int{{60, 10, 90}}
		if second > ripSure {
			want = [][3]int{{59, 10, 42}, {60, 42, 90}}
		}
		if got, _ := heardNotes(f); !slices.Equal(got, want) {
			t.Errorf("a lean, the next pitch struck at %v: notes (midi, start, end) %v, want %v", second, got, want)
		}
	}
}

// TestACellNamingTheSoundBesideItIsNoNote: a sound near the edge of its cell
// lights the next one too, and a note struck softly there, naming the frequency
// the sound's own cell names, is no note.
func TestACellNamingTheSoundBesideItIsNoNote(t *testing.T) {
	f := glideFrames(sung(120, 10, 6048, 80), 5)
	f.Strike[10*RipPitches+60-RipMinMIDI], f.Strike[30*RipPitches+61-RipMinMIDI] = 0.99, 0.85
	for u := 30; u < 50; u++ {
		f.Salience[u*RipPitches+61-RipMinMIDI] = 0.85
	}
	if got, _ := heardNotes(f); !slices.Equal(got, [][3]int{{60, 10, 80}}) {
		t.Errorf("notes (midi, start, end) %v, want the one of 60", got)
	}
	for u := 30; u < 50; u++ { // its own frequency through its length
		f.Cents[u*RipPitches+61-RipMinMIDI] = 0
	}
	if got, _ := heardNotes(f); !slices.Equal(got, [][3]int{{60, 10, 80}, {61, 30, 50}}) {
		t.Errorf("a note of its own beside it: notes %v, want both", got)
	}
}

// TestAFrontEndsDoubtsAreNoDrums: a drum a front end is never sure of plays nothing,
// though its loudest doubt would clear a bar set against itself, and one it is sure
// of too rarely for the recording's length is no part; the analysis's strengths have
// no such scale, and keep their bar against their own loudest.
func TestAFrontEndsDoubtsAreNoDrums(t *testing.T) {
	const frames = 10000
	f := &RipFrames{Hop: RipFrameSec, Strike: make([]float32, frames*RipPitches)}
	for d := range f.Onset {
		f.Onset[d] = make([]float64, frames)
	}
	for i := 100; i < frames; i += 100 {
		f.Onset[0][i], f.Onset[1][i] = 0.05, 0.9
	}
	f.Onset[2][500] = 0.97
	if h := f.drumHits(DefaultRipParams()); len(h[0]) != 0 || len(h[1]) != 99 || len(h[2]) != 0 {
		t.Errorf("hits %d %d %d, want 0, 99 and 0", len(h[0]), len(h[1]), len(h[2]))
	}
	f.Strike = nil
	if h := f.drumHits(DefaultRipParams()); len(h[0]) != 99 || len(h[2]) != 1 {
		t.Errorf("the analysis's hits %d and %d, want 99 and 1", len(h[0]), len(h[2]))
	}
}

// TestARipKeepsEveryStrikeOfNoPitchItsFrontEndHears: the peaks of what is struck over
// the parameter, the surer of two within the gap and none before the music, each as
// hard as heard and of the drum a hit of which lies within a frame, the surer's of two,
// or of none; the rest of the rip is as without it, a stream's bars carry none, and a
// front end that hears none keeps none
func TestARipKeepsEveryStrikeOfNoPitchItsFrontEndHears(t *testing.T) {
	f := &RipFrames{Hop: RipFrameSec, Struck: make([]float64, 600), StruckVel: make([]float64, 600)}
	for frame, sure := range map[int]float64{40: 0.99, 99: 0.94, 100: 0.95, 101: 0.94, 103: 0.99, 200: 0.9, 300: 0.888, 400: 0.99, 500: 0.99} {
		f.Struck[frame], f.StruckVel[frame] = sure, float64(frame)/600
	}
	hits := [InstrClap][]ripHit{{{201, 0.8}, {500, 0.3}}, {{199, 0.9}}, {{402, 0.9}}}
	at := func(frame int, d InstrumentType) RipHit {
		return RipHit{Start: float64(frame) * f.Hop, Drum: d, Vel: float64(frame) / 600}
	}
	want := []RipHit{at(103, -1), at(200, InstrSnare), at(400, -1), at(500, InstrKick)}
	if got := f.struck(hits, 60, DefaultRipParams()); !slices.Equal(got, want) {
		t.Errorf("strikes %+v, want %+v", got, want)
	}
	ae, slots := startLoopEngine(t)
	x, g := heardLoop(t, ae, slots, Meter{}, 120, 120, 8, func(int) (float64, float64) { return 0.9, 0.1 })
	without := ripHeard(t, x, g, false)
	g.Struck, g.StruckVel = make([]float64, g.frames()), make([]float64, g.frames())
	for k := 43; k < g.frames(); k += 43 {
		g.Struck[k] = 0.99
	}
	r, live := ripHeard(t, x, g, false), ripHeard(t, x, g, true)
	if n := (g.frames() - 1) / 43; len(r.Struck) != n || live.Struck != nil || without.Struck != nil {
		t.Errorf("%d strikes kept of %d, %d by a stream's bars, %d by a front end that hears none", len(r.Struck), n, len(live.Struck), len(without.Struck))
	}
	if r.Struck = nil; !reflect.DeepEqual(r, without) {
		t.Error("the strikes moved the rest of the rip")
	}
}

// TestANotesVelocityFollowsItsPassage: the same velocity heard in a loud passage
// and a soft one comes out apart by their level, and a passage far softer stops at the bound.
func TestANotesVelocityFollowsItsPassage(t *testing.T) {
	hop := float64(RipHop) / RipRate
	x := make([]float64, 6*RipRate)
	for i := range x {
		a := 0.5
		switch {
		case i >= 4*RipRate:
			a = 0.5 / 1000
		case i >= 2*RipRate:
			a = 0.5 / 4
		}
		x[i] = a * math.Sin(2*math.Pi*440*float64(i)/RipRate)
	}
	frame := func(sec float64) int { return int(sec / hop) }
	notes := []ripNote{{start: frame(1), vel: 0.2}, {start: frame(3), vel: 0.2}, {start: frame(5), vel: 0.2}}
	dynamics(x, hop, notes)
	if up := 20 * math.Log10(notes[0].vel/notes[1].vel); math.Abs(up-12) > 0.5 {
		t.Errorf("the loud passage's note %.1f dB over the soft one's, want 12", up)
	}
	if notes[1].vel != 0.2 || notes[2].vel != 0.1 {
		t.Errorf("velocities %v, want the median's kept and the far softer one at the floor", notes)
	}
}

// TestEachHarnessKeyIsARipKey: every key RipHarnessKeys names is a key of a set,
// so the list marks keys a set can name.
func TestEachHarnessKeyIsARipKey(t *testing.T) {
	data, err := MarshalRipParams(DefaultRipParams())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range RipHarnessKeys {
		if !strings.Contains(string(data), "\n"+k+" = ") {
			t.Errorf("%s is no key of a set", k)
		}
	}
}

// TestARipperWithNoFrontEndRipsNothing: a Ripper with no front end is refused,
// with one error, at every entry: a recording in hand, a WAV stream, a stream,
// the frames a judge's fit hears and the sound fidelity reads.
func TestARipperWithNoFrontEndRipsNothing(t *testing.T) {
	x := make([]float64, 5*AudioSampleRate)
	for i := range x {
		x[i] = 0.3 * math.Sin(2*math.Pi*220*float64(i)/AudioSampleRate)
	}
	var wav bytes.Buffer
	if err := WriteWAV(&wav, x); err != nil {
		t.Fatal(err)
	}
	rp := Ripper{Params: DefaultRipParams(), Grid: &RipGrid{BPM: 120}}
	_, samples := rp.Samples(x, AudioSampleRate)
	_, fromWAV := rp.WAV(&wav)
	_, heard := rp.Hear(x, AudioSampleRate)
	_, sound := rp.Sound(x, AudioSampleRate, nil)
	_, stream := NewRipStream(Ripper{Params: DefaultRipParams()})
	for entry, err := range map[string]error{"Samples": samples, "WAV": fromWAV, "Hear": heard, "Sound": sound, "NewRipStream": stream} {
		if !errors.Is(err, errNoFrontEnd) {
			t.Errorf("%s with no front end: %v", entry, err)
		}
	}
}

// TestNoFileButATestNamesTheHarness: the analysis is the tests' alone, so no file
// of the module but a test's names RipTestHarness, nor, in this package, what the
// analysis is made of outside its own declarations.
func TestNoFileButATestNamesTheHarness(t *testing.T) {
	own := map[string]bool{"RipTestHarness": true, "analysis": true, "analysisEar": true, "newAnalysisEar": true}
	fset := token.NewFileSet()
	files := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && path != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata"):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		files++
		here := filepath.Dir(path) == "."
		for _, n := range harnessFree(f, here) {
			ast.Inspect(n, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && (id.Name == "RipTestHarness" || here && own[id.Name]) {
					t.Errorf("%s names the tests' harness: %s", fset.Position(id.Pos()), id.Name)
				}
				return true
			})
		}
		return nil
	})
	if err != nil || files == 0 {
		t.Fatalf("read %d files: %v", files, err)
	}
}

// harnessFree is f's declarations but the harness's own, in this package: the
// analysis's type, its ear's and their methods, the ear's constructor and
// RipTestHarness
func harnessFree(f *ast.File, here bool) []ast.Node {
	own := func(name string) bool {
		return here && (name == "analysis" || name == "analysisEar" || name == "newAnalysisEar" || name == "RipTestHarness")
	}
	var out []ast.Node
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) > 0 {
				typ := d.Recv.List[0].Type
				if star, ok := typ.(*ast.StarExpr); ok {
					typ = star.X
				}
				if id, ok := typ.(*ast.Ident); ok {
					name = id.Name
				}
			}
			if !own(name) {
				out = append(out, d)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if ts, ok := spec.(*ast.TypeSpec); !ok || !own(ts.Name.Name) {
					out = append(out, spec)
				}
			}
		}
	}
	return out
}

// TestALowNoteNeedsASurerStrike: a strike a melody note would start on starts no
// low note, as every attack rings a body's or a room's low mode.
func TestALowNoteNeedsASurerStrike(t *testing.T) {
	const frames = 120
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, frames), Salience: make([]float32, frames*RipPitches), Strike: make([]float32, frames*RipPitches)}
	for _, midi := range []int{44, 64} {
		f.Strike[10*RipPitches+midi-RipMinMIDI] = 0.85
		for t := 10; t < 100; t++ {
			f.Salience[t*RipPitches+midi-RipMinMIDI] = 0.9
		}
	}
	p := DefaultRipParams()
	if low, high := f.strikes(RipMinMIDI, RipBassTop, p, nil), f.strikes(RipBassTop, RipMaxMIDI, p, nil); len(low) != 0 || len(high) != 1 {
		t.Errorf("%d low notes and %d high, want none and one", len(low), len(high))
	}
}

// TestLowNotesAreReadByStrikes: two low notes struck together both sound, as hard as
// the front end heard them, and the bass line's own note stands where no strike sounds.
func TestLowNotesAreReadByStrikes(t *testing.T) {
	const frames = 300
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, frames), Salience: make([]float32, frames*RipPitches),
		Strike: make([]float32, frames*RipPitches), Velocity: make([]float32, frames*RipPitches)}
	at := func(t, midi int) int { return t*RipPitches + midi - RipMinMIDI }
	x := make([]float64, frames*RipHop)
	for _, n := range []struct {
		midi, from, to int
		strike         float32
	}{{40, 10, 100, 0.99}, {47, 10, 100, 0.99}, {36, 150, 200, 0}} {
		f.Strike[at(n.from, n.midi)] = n.strike
		for t := n.from; t < n.to; t++ {
			f.Salience[at(t, n.midi)] = 0.9
			f.Velocity[at(t, n.midi)] = 0.4
		}
		for i := n.from * RipHop; i < n.to*RipHop; i++ {
			x[i] += math.Sin(2 * math.Pi * 440 * math.Pow(2, float64(n.midi-69)/12) * float64(i) / RipRate)
		}
	}
	bass, melody := f.lines(x, DefaultRipParams(), nil)
	var got []int
	for _, n := range bass {
		got = append(got, n.midi)
		if n.vel != float64(float32(0.4)) {
			t.Errorf("note %d at velocity %v, want the 0.4 heard", n.midi, n.vel)
		}
	}
	if want := []int{40, 47, 36}; !slices.Equal(got, want) || len(melody) != 0 {
		t.Errorf("bass %v and %d melody notes, want %v and none", got, len(melody), want)
	}
}

// TestALowNoteNeedsItsOwnPitch: a low strike stands where its pitch sounds and goes
// where only the note an octave over it does, whose partials it shares.
func TestALowNoteNeedsItsOwnPitch(t *testing.T) {
	x := make([]float64, RipRate)
	for i := range x {
		x[i] = math.Sin(2 * math.Pi * 220 * float64(i) / RipRate)
	}
	if real, shadow := ownPitch(x, ripNote{midi: 57}, RipFrameSec, 0), ownPitch(x, ripNote{midi: 45}, RipFrameSec, 0); real < ripOwnPitch || shadow >= ripOwnPitch {
		t.Errorf("its own pitch %.1f dB, its shadow %.1f dB, against a bar of %v", real, shadow, float64(ripOwnPitch))
	}
}

// TestASteadyToneIsNoBassNote: a mains hum never rises over its own steady level
// and goes, while a bass note a phone has thinned to its upper partials rises at
// them and stands.
func TestASteadyToneIsNoBassNote(t *testing.T) {
	x := make([]float64, 4*RipRate)
	for i := range x {
		s := float64(i) / RipRate
		x[i] = 0.05 * math.Sin(2*math.Pi*50*s)
		if s >= 2 {
			x[i] += 0.3 * math.Exp(-(s-2)/0.6) * (math.Sin(2*math.Pi*2*65.41*s) + math.Sin(2*math.Pi*3*65.41*s))
		}
	}
	steady := map[[2]int]ripSteady{}
	hum := steadyRise(x, ripNote{midi: 31, start: RipRate / RipHop}, RipFrameSec, 0, steady)
	note := steadyRise(x, ripNote{midi: 36, start: 2 * RipRate / RipHop}, RipFrameSec, 0, steady)
	if hum >= ripSteadyRise || note < ripSteadyRise {
		t.Errorf("the hum rises %.1f dB, the note %.1f dB, against a bar of %v", hum, note, float64(ripSteadyRise))
	}
}

// TestARipsVoiceLastsItsLongNotes: heads' genes play on a modal bank, with one
// oscillator, whose mean of two would beat, and a fade that keeps a line's long notes
// within 12 dB to their end.
func TestARipsVoiceLastsItsLongNotes(t *testing.T) {
	notes := make([]ripNote, 10)
	for i := range notes {
		notes[i] = ripNote{start: 200 * i, end: 200*i + 100, midi: 60, voice: make([]float64, VoiceGeneCount)}
	}
	v := voiceOf(notes)
	long := 100 * float64(RipHop) / float64(RipRate)
	tau := v.DecayTime * math.Pow(keyRefHz/(440*math.Pow(2, -9.0/12)), v.DecayTrack)
	if v.Wave != "modal" || v.Unison != 1 || tau < long/1.45 {
		t.Errorf("wave %s, unison %d, the fade's time %.3f s for notes of %.3f s", v.Wave, v.Unison, tau, long)
	}
}

// TestANoteCarriesTheVoiceItsPitchWasTold: a note's voice is its pitch's say on
// the frames it sounds and is told, each by its salience there, in every cell a
// note that moved sounded in; its family is named only past the front end's
// measure, and a note told on no frame carries none.
func TestANoteCarriesTheVoiceItsPitchWasTold(t *testing.T) {
	const n = 60
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, n), Salience: make([]float32, n*RipPitches),
		VoiceAt: slices.Repeat([]uint8{255}, n*RipVoiceCells), Voices: make([]uint8, n*RipVoiceCells*RipVoiceSize)}
	names, waves := len(RipFamilies)-1, len(VoiceWaves)
	// tell says at frames a to b, in slot k of those told, what plays midi: a family, a wave and the first gene
	tell := func(a, b, k, midi int, salience float32, family, wave int, gene uint8) {
		for t := a; t < b; t++ {
			f.Salience[t*RipPitches+midi-RipMinMIDI], f.VoiceAt[t*RipVoiceCells+k] = salience, uint8(midi-RipMinMIDI)
			row := f.Voices[(t*RipVoiceCells+k)*RipVoiceSize:][:RipVoiceSize]
			row[family], row[names+wave], row[names+waves] = 255, 255, gene
		}
	}
	tell(10, 20, 0, 60, 0.9, 0, 4, 51) // a piano on a modal bank, loud
	tell(20, 30, 3, 60, 0.3, 1, 3, 204)
	tell(30, 40, 1, 62, 0.5, 2, 1, 51) // a sound that moves up a cell
	tell(40, 50, 1, 63, 0.5, 2, 1, 153)
	tell(40, 50, 2, 62, 0.5, 6, 0, 255) // another's, in the cell it left
	f.Salience[15*RipPitches+70-RipMinMIDI] = 0.9
	notes := []ripNote{{start: 10, end: 30, midi: 60}, {start: 30, end: 50, midi: 62, cells: []ripVisit{{midi: 62, start: 30, end: 40}, {midi: 63, start: 40, end: 50}}},
		{start: 10, end: 30, midi: 70}}
	f.tell(notes)
	for _, c := range []struct {
		sure   float64
		family string
	}{{0.8, ""}, {0, ""}, {0.7, "piano"}} {
		f.Sure = c.sure
		if v := f.voice(notes[0].said); v == nil || v.Family != c.family || v.Wave != "modal" || math.Abs(v.Genes[0]-0.35) > 1e-6 {
			t.Errorf("a name sure past %v: the note's voice %+v, want %q on a modal bank, its first gene 0.35", c.sure, v, c.family)
		}
	}
	if v := f.voice(notes[1].said); v == nil || v.Family != "voice" || v.Wave != "saw" || math.Abs(v.Genes[0]-0.4) > 1e-6 {
		t.Errorf("the note that moved: %+v, want a voice's saw, its first gene 0.4 over both cells", v)
	}
	if v := f.voice(notes[2].said); v != nil {
		t.Errorf("a note told on no frame carries %+v", v)
	}
}

// TestANoteWrittenBesideItsCellIsToldFromIt: a sound in cell 60 that the cents
// head reads 70 cents sharp is written as a 61; it is told from cell 60, where it
// sounds, a piano on a modal bank, not from the silent 61 beside it, a guitar's saw
func TestANoteWrittenBesideItsCellIsToldFromIt(t *testing.T) {
	const n = 120
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, n), Sure: 0.5,
		VoiceAt: slices.Repeat([]uint8{255}, n*RipVoiceCells), Voices: make([]uint8, n*RipVoiceCells*RipVoiceSize)}
	for _, h := range [...]*[]float32{&f.Salience, &f.Strike, &f.Cents, &f.CentsError} {
		*h = make([]float32, n*RipPitches)
	}
	names := len(RipFamilies) - 1
	for u := range n {
		for m := range RipPitches {
			f.CentsError[u*RipPitches+m] = 5
		}
		for k, c := range [...]struct{ midi, family, wave int }{{60, 0, 4}, {61, 1, 1}} {
			f.VoiceAt[u*RipVoiceCells+k] = uint8(c.midi - RipMinMIDI)
			row := f.Voices[(u*RipVoiceCells+k)*RipVoiceSize:][:RipVoiceSize]
			row[c.family], row[names+c.wave] = 255, 255
		}
	}
	for u := 10; u < 80; u++ {
		f.Salience[u*RipPitches+60-RipMinMIDI], f.Cents[u*RipPitches+60-RipMinMIDI] = 0.9, 70
		f.Salience[u*RipPitches+61-RipMinMIDI] = 0.01
	}
	f.Strike[10*RipPitches+60-RipMinMIDI] = 0.99
	notes := f.strikes(RipBassTop, RipMaxMIDI, DefaultRipParams(), nil)
	if len(notes) != 1 || notes[0].midi != 61 {
		t.Fatalf("notes %+v, want one written at 61", notes)
	}
	f.tell(notes)
	if v := f.voice(notes[0].said); v == nil || v.Family != "piano" || v.Wave != "modal" {
		t.Errorf("the note's voice %+v, want the piano on a modal bank its own cell says", v)
	}
}

// TestAFamilyIsNamedWhereItsShareSurelyPassesTheMeasure: a piano's share of
// 0.9985 kept as the byte 255 reads back whole, where the head's lay anywhere
// from half a byte under; under a measure of 0.999 it names nothing, as the
// unrounded share would not, and under 0.99 the piano
func TestAFamilyIsNamedWhereItsShareSurelyPassesTheMeasure(t *testing.T) {
	said := make([]float64, RipVoiceSize)
	said[slices.Index(RipFamilies[:], "piano")] = float64(uint8(math.Round(255*0.9985))) / 255
	for _, c := range []struct {
		sure   float64
		family string
	}{{0.999, ""}, {0.99, "piano"}} {
		if v := (&RipFrames{Sure: c.sure}).voice(said); v.Family != c.family {
			t.Errorf("a share kept as %.5f under a measure of %v names %q, want %q", said[0], c.sure, v.Family, c.family)
		}
	}
}

// TestALinesVoiceIsItsNotesMeanVoice: where the front end told a line's notes
// their voices the line plays their mean by length, on the wave of the highest
// share, and not the frames' genes on a modal bank; a note told none adds none.
func TestALinesVoiceIsItsNotesMeanVoice(t *testing.T) {
	names, waves := len(RipFamilies)-1, len(VoiceWaves)
	bright := slices.IndexFunc(voiceGenes, func(g voiceGene) bool { return g.name == "bright" })
	said := func(wave int, b float64) []float64 {
		s := make([]float64, RipVoiceSize)
		s[names+wave], s[names+waves+bright] = 1, b
		return s
	}
	frame := slices.Repeat([]float64{1}, VoiceGeneCount)
	notes := []ripNote{{start: 0, end: 300, midi: 60, voice: frame, said: said(3, 0.2)}, {start: 300, end: 400, midi: 62, voice: frame, said: said(1, 0.8)},
		{start: 400, end: 900, midi: 64, voice: frame}}
	if v := voiceOf(notes); v.Wave != "string" || math.Abs(v.Bright-0.35) > 1e-9 {
		t.Errorf("the line plays a %s of brightness %.3f, want its notes' string of 0.35", v.Wave, v.Bright)
	}
}

// TestMatchNotesCountsANoteOnlyNearItsPlace: under a tempo that bends, every
// note in its place matches, and a note of the right pitch half a second off
// does not, where pitches in order alone would take it.
func TestMatchNotesCountsANoteOnlyNearItsPlace(t *testing.T) {
	var a, b []RipNote
	at := 0.0
	for i := range 60 {
		m := 60 + i%7
		b = append(b, RipNote{Start: 0.25 * float64(i), End: 0.25*float64(i) + 0.2, MIDI: m})
		a = append(a, RipNote{Start: at, End: at + 0.2, MIDI: m})
		at += 0.25 + 0.05*math.Sin(float64(i)/6) // up to a fifth either way, some 40 notes a cycle
	}
	const off = 30
	a[off].Start += 0.5
	slices.SortFunc(a, func(x, y RipNote) int { return cmpFloat(x.Start, y.Start) })
	ag := MatchNotes(a, b, false)
	if l := ag.Lines[0]; ag.Shift != 0 || l.Matched != 59 || len(l.OnlyA) != 1 || len(l.OnlyB) != 1 || l.OnlyB[0].Start != b[off].Start {
		t.Errorf("shift %d, %d matched, only a %v, only b %v", ag.Shift, l.Matched, l.OnlyA, l.OnlyB)
	}
}

// TestMatchNotesAlignsTwoTranscripts: a transcript against itself transposed,
// stretched, one note dropped and one added matches every note but those,
// finds the transposition and the time map, and parses back from the text
// form a listener corrects.
func TestMatchNotesAlignsTwoTranscripts(t *testing.T) {
	var a []RipNote
	for i, m := range [...]int{67, 69, 69, 74, 75, 70, 72, 75, 74, 81, 74, 67} {
		a = append(a, RipNote{Start: 0.3 * float64(i), End: 0.3*float64(i) + 0.2, MIDI: m, Vel: 0.7, Second: i%4 == 3})
	}
	for i, m := range [...]int{43, 41, 43, 46} {
		a = append(a, RipNote{Start: 1.2 * float64(i), End: 1.2*float64(i) + 1, MIDI: m, Vel: 0.9, Bass: true})
	}
	var b []RipNote
	for i, n := range a {
		if i == 5 { // one note the second witness lacks
			continue
		}
		n.Start, n.End, n.MIDI = 1.15*n.Start+0.4, 1.15*n.End+0.4, n.MIDI+3
		b = append(b, n)
	}
	b = append(b, RipNote{Start: 2.05, End: 2.2, MIDI: 72, Vel: 0.5}) // and one it alone hears
	ag := MatchNotes(a, b, false)
	m, u, bass := ag.Lines[0], ag.Lines[1], ag.Lines[2]
	if ag.Shift != -3 || m.Matched != 8 || len(m.OnlyA) != 1 || len(m.OnlyB) != 1 || u.Matched != 3 || bass.Matched != 4 || ag.Register.Matched != 11 {
		t.Errorf("shift %d, melody %d matched of %d and %d (only a %d, only b %d), under %d, bass %d, register %d", ag.Shift, m.Matched, m.A, m.B, len(m.OnlyA), len(m.OnlyB), u.Matched, bass.Matched, ag.Register.Matched)
	}
	if math.Abs(ag.Stretch-1/1.15) > 0.02 || math.Abs(ag.Offset+0.4/1.15) > 0.05 {
		t.Errorf("time map a = %.3f b %+.3f, want %.3f and %+.3f", ag.Stretch, ag.Offset, 1/1.15, -0.4/1.15)
	}
	text := "x: 16 note(s) at 120 bpm in G2 minor\nmelody   0.300s bar 1 step  3        A4   degree 1 octave 2, 1.6 step(s) at 0.70, support 1.00\nunder 0.9s F5 0.25s\nbass 0s G2 8 steps\n"
	notes, err := ParseTranscript(text, 0, 0)
	if err != nil || len(notes) != 3 || notes[0].MIDI != 69 || math.Abs(notes[0].End-0.5) > 0.01 || !notes[1].Second || notes[1].MIDI != 77 || !notes[2].Bass || math.Abs(notes[2].End-1) > 0.01 {
		t.Errorf("parsed %+v, %v", notes, err)
	}
	if _, err := ParseTranscript("melody 0.1s 3 steps\n", 0, 0); err == nil {
		t.Error("a line without a pitch parsed")
	}
	// a rhythm tapped out: eighths at 120 bpm from one second, a group twice
	tab, err := ParseTranscript("unit eighth\nstart 1s\nmelody (1-2)x2 3.4\nunder 11\n", 120, 0)
	if err != nil || len(tab) != 8 || tab[0].MIDI != -1 || math.Abs(tab[0].Start-1) > 1e-9 || math.Abs(tab[0].End-1.5) > 1e-9 || math.Abs(tab[1].Start-1.5) > 1e-9 || math.Abs(tab[4].Start-2.5) > 1e-9 || math.Abs(tab[5].Start-3) > 1e-9 || !tab[6].Second || math.Abs(tab[7].Start-1.25) > 1e-9 {
		t.Errorf("tab parsed %+v, %v", tab, err)
	}
	// heard against it by onset: every note found but one, and one cut in two
	var heard []RipNote
	for i, n := range tab[:5] {
		if i == 3 {
			continue
		}
		heard = append(heard, RipNote{Start: n.Start + 0.02, End: n.End, MIDI: 60 + i})
		if i == 0 {
			heard = append(heard, RipNote{Start: n.Start + 0.3, End: n.End, MIDI: 60})
		}
	}
	rhythm := MatchNotes(heard, tab[:5], false)
	if l := rhythm.Lines[0]; !l.Rhythm || l.Matched != 4 || len(l.OnlyB) != 1 || l.Split != 1 || len(l.OnlyA) != 1 {
		t.Errorf("rhythm: matched %d of %d given, only given %d, only heard %d, split %d", l.Matched, l.B, len(l.OnlyB), len(l.OnlyA), l.Split)
	}
	if _, err := ParseTranscript("melody (1-2\n", 0, 0); err == nil {
		t.Error("a rhythm without a unit parsed")
	}
}

// TestAgreementCountsEveryNoteWhateverItsLine: a truth that files a guitar's
// notes on one line, against a rip that put its low strings on a bass line and
// some of the rest on a second, matches every note in All, where the lines and
// the register count only what the two filed alike.
func TestAgreementCountsEveryNoteWhateverItsLine(t *testing.T) {
	var a, b []RipNote
	for i, m := range [...]int{40, 59, 47, 64, 43, 67, 52, 60, 45, 71, 50, 62, 41, 65, 48, 69} {
		n := RipNote{Start: 0.25 * float64(i), End: 0.25*float64(i) + 0.2, MIDI: m}
		b = append(b, n)
		n.Bass, n.Second = m < RipBassTop, m >= RipBassTop && i%3 == 0
		a = append(a, n)
	}
	ag := MatchNotes(a, b, false)
	if all := ag.All; all.A != 16 || all.B != 16 || all.Matched != 16 || len(all.OnlyA)+len(all.OnlyB) != 0 {
		t.Errorf("every note as one line: %d of a's %d and b's %d matched, only a %v, only b %v", all.Matched, all.A, all.B, all.OnlyA, all.OnlyB)
	}
	if ag.Lines[0].Matched != 5 || ag.Lines[1].Matched != 0 || ag.Lines[2].Matched != 0 || ag.Register.Matched != 9 {
		t.Errorf("by line %d, %d and %d matched, the register %d: want 5, 0, 0 and 9, what the two filed alike", ag.Lines[0].Matched, ag.Lines[1].Matched, ag.Lines[2].Matched, ag.Register.Matched)
	}
}

// TestAPitchedLineMatchesByPitchBesideATappedOne: a transcript of a tapped melody
// and a bass with pitches, against a rip whose bass is all another pitch: every
// note as one line counts the taps by onset and the bass by pitch, timed and
// fitted, so the bass's wrong notes are not heard.
func TestAPitchedLineMatchesByPitchBesideATappedOne(t *testing.T) {
	text := "at 120 bpm\nunit quarter\nstart 0s\nmelody aaaaaaaa\n"
	var rip []RipNote
	for i := range 8 {
		at := 0.5 * float64(i)
		text += fmt.Sprintf("bass %.2fs %s 0.2s\n", at+0.25, []string{"G2", "A2", "B2", "C3"}[i%4])
		rip = append(rip, RipNote{Start: at, End: at + 0.4, MIDI: 72}, RipNote{Start: at + 0.25, End: at + 0.45, MIDI: 40, Bass: true})
	}
	truth, err := ParseTranscript(text, 120, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, timed := range []bool{true, false} {
		ag := MatchNotes(rip, truth, timed)
		melody, bass := ag.Lines[0], ag.Lines[2]
		if ag.All.Matched != melody.Matched+bass.Matched || ag.All.Rhythm || melody.Matched != 8 || timed && bass.Matched != 0 {
			t.Errorf("timed %v, shift %d: melody %d of %d by onset, bass %d of %d by pitch, All %d of %d (rhythm %v)",
				timed, ag.Shift, melody.Matched, melody.B, bass.Matched, bass.B, ag.All.Matched, ag.All.B, ag.All.Rhythm)
		}
	}
}

// TestEveryNoteWithinTheWindowIsPaired: two notes of one pitch 150 ms apart,
// heard 80 and 90 ms early, both pair though the second heard is nearer the first
// given, and a note heard twice pairs with the nearer; filed on two lines, every
// note as one line counts no fewer than the lines.
func TestEveryNoteWithinTheWindowIsPaired(t *testing.T) {
	note := func(at float64) RipNote { return RipNote{Start: at, End: at + 0.1, MIDI: 60} }
	truth := []RipNote{note(1), note(1.15), note(2)}
	rip := []RipNote{note(0.92), note(1.06), note(1.93), note(2.01)}
	for _, apart := range []bool{false, true} {
		truth[1].Second, rip[1].Second = apart, apart
		ag := MatchNotes(rip, truth, true)
		if lines := ag.Lines[0].Matched + ag.Lines[1].Matched; ag.All.Matched != 3 || lines != 3 || len(ag.All.OnlyA) != 1 || ag.All.OnlyA[0].Start != 1.93 {
			t.Errorf("second notes on another line %v: All %d of %d, the lines %d, only heard %v", apart, ag.All.Matched, ag.All.B, lines, ag.All.OnlyA)
		}
	}
}

// TestANotePerfectRipMatchesWhateverItsTempo: a sparse line played at nine
// tenths of its seconds, and played slowing from its tempo to 0.7 of it,
// matches every note: the map lies on a steady tempo, however far from the
// given, and follows one that drifts.
func TestANotePerfectRipMatchesWhateverItsTempo(t *testing.T) {
	for name, played := range map[string]func(float64) float64{
		"steady":     func(s float64) float64 { return 0.9 * s },
		"ritardando": func(s float64) float64 { return s + (1/0.7-1)*s*s/30 },
	} {
		var truth, rip []RipNote
		for i, at := range [...]float64{0, 1, 2, 3, 5, 6, 8, 9, 10, 12, 13, 15} {
			m := 60 + []int{0, 2, 4, 5, 7, 9, 11, 12, 14, 16, 17, 19}[i]
			truth = append(truth, RipNote{Start: at, End: at + 0.5, MIDI: m})
			rip = append(rip, RipNote{Start: played(at), End: played(at) + 0.45, MIDI: m})
		}
		if ag := MatchNotes(rip, truth, false); ag.All.Matched != len(truth) {
			t.Errorf("%s: stretch %.3f, All %d of %d, only given %v", name, ag.Stretch, ag.All.Matched, len(truth), ag.All.OnlyB)
		}
	}
}

// TestTheRegisterLeadsTheMapWhereItHasThePairs: sixty bass notes and three melody
// notes given, against a rip of them all with a chord a second besides, match all
// 63 fitted, the bass's map placing more; and an ensemble's rip on the truth's
// clock, with misses, octave errors and extras filed on lines of its own, holds
// the timed count within two notes under the register's map.
func TestTheRegisterLeadsTheMapWhereItHasThePairs(t *testing.T) {
	var truth, rip []RipNote
	for i := range 60 {
		at := float64(i)
		n := RipNote{Start: at, End: at + 0.8, MIDI: 36 + (i*i+3*i)%11, Bass: true}
		truth, rip = append(truth, n), append(rip, n)
		for k, m := range [...]int{72, 76, 79} {
			rip = append(rip, RipNote{Start: at + 0.3*float64(k), End: at + 0.3*float64(k) + 0.25, MIDI: m})
		}
	}
	for k, at := range [...]float64{20, 40.3, 50.6} {
		truth = append(truth, RipNote{Start: at, End: at + 0.25, MIDI: 72 + []int{0, 4, 7}[k]})
	}
	if ag := MatchNotes(rip, truth, false); ag.Shift != 0 || ag.All.Matched != len(truth) {
		t.Errorf("a few melody notes: shift %d, bass %d of %d, melody %d of %d, All %d of %d",
			ag.Shift, ag.Lines[2].Matched, ag.Lines[2].B, ag.Lines[0].Matched, ag.Lines[0].B, ag.All.Matched, ag.All.B)
	}
	scale := [...]int{0, 2, 4, 5, 7, 9, 11}
	for seed := range int64(3) {
		rng := rand.New(rand.NewSource(seed + 1))
		truth, rip = nil, nil
		for at := 0.0; at < 30; at += 0.5 { // a bass a beat, a chord a bar, a melody in eighths
			root := [...]int{0, 9, 5, 7}[int(at/2)%4]
			truth = append(truth, RipNote{Start: at, End: at + 0.45, MIDI: 36 + root, Bass: true})
			for _, iv := range [...]int{0, 4, 7} {
				if int(at*2)%2 == 0 {
					truth = append(truth, RipNote{Start: at, End: at + 0.9, MIDI: 60 + (root+iv)%12, Second: true})
				}
			}
			for _, off := range [...]float64{0, 0.25} {
				truth = append(truth, RipNote{Start: at + off, End: at + off + 0.2, MIDI: 72 + scale[rng.Intn(7)]})
			}
		}
		heard := func(n RipNote, sd float64, up int) RipNote {
			n.Start, n.MIDI = n.Start+rng.NormFloat64()*sd, n.MIDI+up
			n.Bass, n.Second = n.MIDI < RipBassTop, n.MIDI >= RipBassTop && rng.Intn(3) == 0
			return n
		}
		for _, n := range truth { // a note in five missed, one in six an octave off, an extra in four
			if rng.Float64() < 0.8 {
				rip = append(rip, heard(n, 0.025, [...]int{0, 0, 0, 0, 0, 12}[rng.Intn(6)]))
			}
			if rng.Float64() < 0.25 {
				rip = append(rip, heard(n, 0.03, [...]int{-12, 12, 7, 19}[rng.Intn(4)]))
			}
		}
		if timed, fitted := MatchNotes(rip, truth, true).All.Matched, MatchNotes(rip, truth, false).All.Matched; fitted < timed-2 || fitted > timed+2 {
			t.Errorf("ensemble %d: fitted All %d, timed %d, of %d given", seed+1, fitted, timed, len(truth))
		}
	}
}

// TestATimedTruthFitsNoMap: a transcript 0.15 s late and a tone up matches
// every note under the map and the transposition the search finds, and none
// timed, its seconds and pitches read as given, where one on the same clock
// matches every note.
func TestATimedTruthFitsNoMap(t *testing.T) {
	var a, late, on []RipNote
	for i, m := range [...]int{67, 69, 62, 74, 75, 70, 72, 65, 76, 81, 73, 60} {
		at := 0.3 * float64(i)
		a = append(a, RipNote{Start: at, End: at + 0.2, MIDI: m})
		late = append(late, RipNote{Start: at + 0.15, End: at + 0.35, MIDI: m + 2})
		on = append(on, RipNote{Start: at + 0.02, End: at + 0.22, MIDI: m})
	}
	if ag := MatchNotes(a, late, false); ag.Shift != -2 || math.Abs(ag.Offset+0.15) > 0.02 || ag.All.Matched != len(a) {
		t.Errorf("fitted: shift %d, offset %+.3f, %d of %d matched", ag.Shift, ag.Offset, ag.All.Matched, len(a))
	}
	if ag := MatchNotes(a, late, true); ag.Shift != 0 || ag.Stretch != 1 || ag.Offset != 0 || ag.At(3) != 3 || ag.All.Matched != 0 {
		t.Errorf("timed: shift %d, map %.3f × b %+.3f, a second 3 placed at %.3f, %d matched; want no map and none", ag.Shift, ag.Stretch, ag.Offset, ag.At(3), ag.All.Matched)
	}
	if ag := MatchNotes(a, on, true); ag.All.Matched != len(a) || ag.Lines[0].Matched != len(a) {
		t.Errorf("timed, on the clock: %d of %d matched, %d on the line", ag.All.Matched, len(a), ag.Lines[0].Matched)
	}
}

// TestMatchHitsPlacesARipsDrumsOnTheGivenOnes: a rip's drum steps, placed on its
// beats at 117 bpm, match a beat given at 120 bpm two seconds later under the
// map the search finds, drum by drum within half a step: a kick the rip missed
// is only given, and a snare it added only the rip's.
func TestMatchHitsPlacesARipsDrumsOnTheGivenOnes(t *testing.T) {
	const bars, beat = 8, 60.0 / 117
	r := &Rip{BPM: 117, Bars: make([]RipBar, bars)}
	for i := range BeatsPerBar*bars + 1 {
		r.Beats = append(r.Beats, 0.3+float64(i)*beat)
	}
	var given []RipHit
	for b := range bars {
		for s := 0; s < StepsPerBar; s += 2 {
			drums := []InstrumentType{InstrHihat}
			if s%8 == 0 {
				drums = append(drums, InstrKick)
			} else if s%4 == 0 {
				drums = append(drums, InstrSnare)
			}
			for _, d := range drums {
				given = append(given, RipHit{Start: 2 + float64(b*StepsPerBar+s)*0.125, Drum: d})
				if d != InstrKick || b != 3 || s != 8 {
					r.Bars[b].Drums[d] = append(r.Bars[b].Drums[d], Step{Pos: s})
				}
			}
		}
	}
	r.Bars[5].Drums[InstrSnare] = append(r.Bars[5].Drums[InstrSnare], Step{Pos: 6})
	ag := MatchHits(r.Hits(), given, beat/StepsPerBeat/2, false)
	want := [DrumCount][3]int{InstrKick: {15, 0, 1}, InstrSnare: {16, 1, 0}, InstrHihat: {64, 0, 0}}
	for d, l := range ag.Drums {
		if got := [3]int{l.Matched, len(l.OnlyA), len(l.OnlyB)}; got != want[d] {
			t.Errorf("drum %d: matched, only the rip's, only given %v, want %v", d, got, want[d])
		}
	}
	if math.Abs(ag.Stretch-beat/0.5) > 0.005 || math.Abs(ag.Offset-(0.3-2*beat/0.5)) > 0.05 {
		t.Errorf("map %.3f × given %+.3f, want %.3f × given %+.3f", ag.Stretch, ag.Offset, beat/0.5, 0.3-2*beat/0.5)
	}
}

// TestMatchHitsTimedSearchesNoMap: hits given on the rip's own clock are
// matched where they stand, though the rip heard the groove from two beats on
// and a map two beats on, which a match not timed takes, matches every hit.
func TestMatchHitsTimedSearchesNoMap(t *testing.T) {
	const beat = 60.0 / 138
	var heard, given []RipHit
	for i := range 64 {
		for _, d := range []InstrumentType{InstrKick, InstrHihat} {
			if d == InstrHihat || i%2 == 0 {
				given = append(given, RipHit{Start: float64(i) * beat / 2, Drum: d})
				heard = append(heard, RipHit{Start: float64(i+4) * beat / 2, Drum: d})
			}
		}
	}
	matched := func(ag HitsAgreement) [2]int {
		return [2]int{ag.Drums[InstrKick].Matched, ag.Drums[InstrHihat].Matched}
	}
	if ag := MatchHits(heard, given, beat/StepsPerBeat/2, false); math.Abs(ag.Offset-2*beat) > 1e-9 || matched(ag) != [2]int{32, 64} {
		t.Errorf("not timed: map %.3f × given %+.3f, %v matched; want two beats on, %+.3f, and every hit", ag.Stretch, ag.Offset, matched(ag), 2*beat)
	}
	if ag := MatchHits(heard, given, beat/StepsPerBeat/2, true); ag.Stretch != 1 || ag.Offset != 0 || matched(ag) != [2]int{30, 60} {
		t.Errorf("timed: map %.3f × given %+.3f, %v matched; want none, and all but the two beats given before the rip's", ag.Stretch, ag.Offset, matched(ag))
	}
}

// TestStrikesAreMatchedByInstant: a hit and those within the gap of an instant's first
// are one instant whatever they strike, so hits each within the gap of the one before
// make more than one; a given instant is answered once, by the nearest of the rip's
// within the tolerance, whatever drum either names
func TestStrikesAreMatchedByInstant(t *testing.T) {
	hits := func(starts ...float64) (out []RipHit) {
		for i, s := range starts {
			out = append(out, RipHit{Start: s, Drum: InstrumentType(i%4 - 1)})
		}
		return out
	}
	starts := func(hits []RipHit) (out []float64) {
		for _, h := range hits {
			out = append(out, h.Start)
		}
		return out
	}
	if got, want := starts(Instants(hits(0.14, 0, 0.059, 0.03, 0.1, 0.07), 0.06)), []float64{0, 0.07, 0.14}; !slices.Equal(got, want) {
		t.Errorf("instants at %v, want %v", got, want)
	}
	l := MatchStruck(hits(1.04, 1.02, 3, 5), hits(1, 2, 3), 0.05, true)
	if l.A != 4 || l.B != 3 || l.Matched != 2 || !slices.Equal(starts(l.OnlyA), []float64{1.04, 5}) || !slices.Equal(starts(l.OnlyB), []float64{2}) {
		t.Errorf("%d of %d given answered by %d heard, only heard %v, only given %v", l.Matched, l.B, l.A, starts(l.OnlyA), starts(l.OnlyB))
	}
}

// TestAnEndIsRightWithinAFifthOfItsNoteOrFiftyMilliseconds: against a truth
// stretched by a tenth and set off, each given end placed on the rip's clock by
// the map, an end within a fifth of its note's length there, or 50 ms of a short
// note's, is right, and each end is read off in its note's lengths; a rhythm's
// note gives no end
func TestAnEndIsRightWithinAFifthOfItsNoteOrFiftyMilliseconds(t *testing.T) {
	var a, b []RipNote
	offs := []float64{0, 0.04, 0.08, -0.06, -0.1, 0, 0.3, 0, 0, 0, 0, 0}
	for i, off := range offs {
		start, length := 0.5*float64(i), 0.4
		if i%2 == 1 {
			length = 0.1
		}
		m := 60 + i*5%12
		b = append(b, RipNote{Start: start, End: start + length, MIDI: m})
		a = append(a, RipNote{Start: 1.1*start + 0.2, End: 1.1*(start+length) + 0.2 + off, MIDI: m})
	}
	e := MatchNotes(a, b, false).Ends()
	if e.Given != len(offs) || e.Right != 9 {
		t.Errorf("%d of %d ends right, want 9 of %d: the offsets %v", e.Right, e.Given, len(offs), e.Off)
	}
	if want := 0.3 / 0.44; len(e.Off) != len(offs) || math.Abs(e.Off[6]-want) > 1e-9 {
		t.Errorf("the seventh end read %v lengths off, want %.4f", e.Off, want)
	}
	tapped := MatchNotes([]RipNote{{Start: 1, End: 1.4, MIDI: 60}}, []RipNote{{Start: 1, End: 1.5, MIDI: -1}}, true)
	if e := tapped.Ends(); tapped.All.Matched != 1 || e.Given != 0 {
		t.Errorf("a tapped note matched %d, gave %d end(s)", tapped.All.Matched, e.Given)
	}
}

// TestAnEndGivenPastTheRecordingIsReadAtItsEnd: a note given ringing a second
// past a recording ending at 2 s, whose rip's note ends with it, is right read
// at the end and counted past, wrong as given; the stages then read no end of it
// wrong, and without the recording's end both read it early, as before
func TestAnEndGivenPastTheRecordingIsReadAtItsEnd(t *testing.T) {
	a := []RipNote{{Start: 0.5, End: 1, MIDI: 60}, {Start: 1.5, End: 2, MIDI: 64}}
	b := []RipNote{{Start: 0.5, End: 1, MIDI: 60}, {Start: 1.5, End: 3, MIDI: 64}}
	r := &Rip{Notes: a}
	for _, n := range a {
		r.Stages = append(r.Stages, RipChange{Stage: StageStrikes, Kind: RipMade, Start: n.Start, End: n.End, MIDI: n.MIDI})
	}
	ag := MatchNotes(a, b, true)
	if e, s := ag.Ends(), ReadStages(r, ag, nil, 0.1); e.Right != 1 || e.Past != 0 || s.Ends["strikes early"] != 1 {
		t.Errorf("without the recording's end: %d of %d right, %d past, the stages' %v: want 1 of 2, none, one early", e.Right, e.Given, e.Past, s.Ends)
	}
	ag = ag.Until(2)
	if e, s := ag.Ends(), ReadStages(r, ag, nil, 0.1); e.Given != 2 || e.Right != 2 || e.Past != 1 || e.PastWrong != 1 || len(s.Ends) != 0 {
		t.Errorf("until 2 s: %d of %d right, %d past and %d of them wrong as given, the stages' %v: want 2 of 2, 1 and 1, none", e.Right, e.Given, e.Past, e.PastWrong, s.Ends)
	}
}

// TestALevelIsReadWithItsGroupsLevelOut: a rip's velocities, the given's at a
// level of their own, are right where they move as the given's do, a note 5 dB
// over its own wrong, and a note the truth gives no velocity is not read; hits
// are read drum by drum, so a hat at a third of the kick's level reads right
func TestALevelIsReadWithItsGroupsLevelOut(t *testing.T) {
	var a, b []RipNote
	for i, v := range []float64{0.9, 0.5, 0.7, 0.3, 0.8, 0.6, -1, 0.4} {
		start, g := 0.5*float64(i), 0.5
		if i == 3 {
			g *= math.Pow(10, 5.0/20)
		}
		b = append(b, RipNote{Start: start, End: start + 0.3, MIDI: 60 + i, Vel: v})
		a = append(a, RipNote{Start: start, End: start + 0.3, MIDI: 60 + i, Vel: g * math.Abs(v)})
	}
	if l := MatchNotes(a, b, true).Levels(); l.Given != 7 || l.Right != 6 || math.Abs(slices.Max(l.Off)-5) > 1e-9 {
		t.Errorf("%d of %d notes' levels right, off %v: want 6 of 7, one 5 dB over", l.Right, l.Given, l.Off)
	}
	var heard, given []RipHit
	for i := range 8 {
		at := 0.25 * float64(i)
		for d, v := range map[InstrumentType][2]float64{InstrKick: {0.9, 1}, InstrHihat: {1, 0.3}, InstrSnare: {0.8, -1}} {
			heard, given = append(heard, RipHit{Start: at, Drum: d, Vel: v[0]}), append(given, RipHit{Start: at, Drum: d, Vel: v[1]})
		}
	}
	if l := MatchHits(heard, given, 0.05, true).Levels(); l.Given != 16 || l.Right != 16 {
		t.Errorf("%d of %d hits' levels right, want 16 of 16: the snare gives none", l.Right, l.Given)
	}
}

// TestPartsAreReadWhateverTheyAreCalledAndHowManyThereAre: the rip's lines are
// read against the parts given note by note, as BCubed reads a clustering, and
// each part on a line of its own: lines that hold the parts read whole under any
// names, a part cut across two lines its larger share, two parts on one line one
// of them, each next note on it a change; a note given in no part is not read
func TestPartsAreReadWhateverTheyAreCalledAndHowManyThereAre(t *testing.T) {
	read := func(line func(i int) (bass, second bool), part func(i int) string) (int, float64, float64, [3]int) {
		var a, b []RipNote
		for i := range 9 {
			start := 0.3 * float64(i)
			n := RipNote{Start: start, End: start + 0.2, MIDI: 64 + i}
			b = append(b, RipNote{Start: start, End: start + 0.2, MIDI: 64 + i, Part: part(i)})
			n.Bass, n.Second = line(i)
			if n.Second {
				n.Line = 1
			}
			a = append(a, n)
		}
		p := MatchNotes(a, b, true).Parts()
		own := 0
		for _, l := range p.Parts {
			own += l.Own
		}
		return p.Given, p.InPart / float64(p.Given), p.OnLine / float64(p.Given), [3]int{own, p.Pairs, p.Changed}
	}
	two := func(x, y string) func(int) string {
		return func(i int) string {
			switch {
			case i == 8:
				return ""
			case i%2 == 0:
				return x
			}
			return y
		}
	}
	apart := func(i int) (bool, bool) { return i%2 == 1, false }
	cut := func(i int) (bool, bool) { return i%2 == 1, i%4 == 2 }
	one := func(int) (bool, bool) { return false, false }
	for _, c := range []struct {
		line           func(int) (bool, bool)
		part           func(int) string
		inPart, onLine float64
		own            [3]int // the notes on their part's own line, and of the pairs in a row on a line those changing part
	}{
		{apart, two("melody", "bass"), 1, 1, [3]int{8, 6, 0}},
		{apart, two("bass", "melody"), 1, 1, [3]int{8, 6, 0}},
		{apart, two("left", "chords"), 1, 1, [3]int{8, 6, 0}},
		{cut, two("melody", "bass"), 1, 0.75, [3]int{6, 5, 0}},
		{one, two("melody", "bass"), 0.5, 1, [3]int{4, 7, 7}},
	} {
		given, inPart, onLine, own := read(c.line, c.part)
		if given != 8 || math.Abs(inPart-c.inPart) > 1e-9 || math.Abs(onLine-c.onLine) > 1e-9 || own != c.own {
			t.Errorf("parts %s and %s: %d given, %.3f in their part and %.3f on their line, own and changes %v, want 8, %.3f, %.3f and %v",
				c.part(0), c.part(1), given, inPart, onLine, own, c.inPart, c.onLine, c.own)
		}
	}
}

// TestAKeyIsReadByItsTonicItsScaleAndItsMiss: a rip in G minor names a
// truth's key of G at any octave, and not its scale where the truth's is
// major; it misses G's minor pentatonic in a scale that holds it, B♭ major and
// D phrygian by their tones under another tonic, and G major and A minor else
func TestAKeyIsReadByItsTonicItsScaleAndItsMiss(t *testing.T) {
	r := &Rip{Root: 43, Scale: ScaleMinor}
	for _, k := range []struct {
		root          int
		scale         ScaleID
		tonic, scaled bool
		miss          KeyMiss
	}{
		{31, ScaleMinor, true, true, KeyRight}, {55, ScaleMinorPent, true, false, KeyNested},
		{46, ScaleMajor, false, false, KeyRelative}, {38, ScalePhrygian, false, false, KeyRelative},
		{55, ScaleMajor, true, false, KeyOther}, {45, ScaleMinor, false, true, KeyOther},
	} {
		if tonic, scaled, miss := MatchKey(r, k.root, k.scale); tonic != k.tonic || scaled != k.scaled || miss != k.miss {
			t.Errorf("a key of %d in scale %d: tonic %v, scale %v, miss %d, want %v, %v and %d", k.root, k.scale, tonic, scaled, miss, k.tonic, k.scaled, k.miss)
		}
	}
	pent := &Rip{Root: 43, Scale: ScaleMinorPent}
	if _, _, miss := MatchKey(pent, 31, ScaleDorian); miss != KeyNested {
		t.Errorf("a minor pentatonic against its dorian: miss %d, want %d", miss, KeyNested)
	}
}

// builtChords hears, in place of a recording, bars of 4/4 at 136 a minute, a
// beat 38 frames: each a bass's pitch class then its chord's, each frame's
// chroma the bar's notes and the bass register's its bass, the beat and downbeat
// heads marking each beat and line a frame either side; and hears as it plays
type builtChords [][]int

func (b builtChords) frames() *RipFrames {
	const beat = 38
	n := len(b) * BeatsPerBar * beat
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, n), Salience: make([]float32, n*RipPitches), Chroma: make([][12]float64, n),
		BassChroma: make([][12]float64, n), Beat: slices.Repeat([]float64{0.01}, n), Downbeat: slices.Repeat([]float64{0.01}, n)}
	for d := range f.Onset {
		f.Onset[d] = make([]float64, n)
	}
	for t := range n {
		bar := b[t/(BeatsPerBar*beat)]
		if len(bar) > 0 {
			f.BassChroma[t][bar[0]] = 1
		}
		for _, pc := range bar {
			f.Chroma[t][pc]++
		}
	}
	for c := 0; c < n; c += beat {
		f.Flux[c] = 1
		for k := max(c-1, 0); k <= c+1; k++ {
			f.Beat[k] = 0.9
			if c%(BeatsPerBar*beat) == 0 {
				f.Downbeat[k] = 0.9
			}
		}
	}
	return f
}

func (b builtChords) Hear([]float64, int, RipParams) (*RipFrames, error) { return b.frames(), nil }

func (b builtChords) Ear(RipParams, bool) (RipEar, error) { return &builtEar{f: b.frames()}, nil }

// builtEar gives a frame once the samples up to its end are in
type builtEar struct {
	f       *RipFrames
	n, gave int
}

func (e *builtEar) Hear(x []float64) (*RipFrames, error) {
	e.n += len(x)
	return e.give(min(e.n/RipHop, e.f.frames())), nil
}

func (e *builtEar) Close() (*RipFrames, error) { return e.give(e.f.frames()), nil }

func (e *builtEar) give(to int) *RipFrames {
	g := *e.f
	g.cut(e.gave, max(to, e.gave))
	e.gave = max(to, e.gave)
	return &g
}

// TestAKeysTonicIsTheChordMostOfItsBarsRestOn: of the keys whose tones fit
// best, a rip names the one whose tonic chord most of its bars rest on, A minor
// over bars of A minor on a bass of C, where the chroma alone leans to C major;
// a stream names the key its first bars rest on and holds it through bars of C;
// and nothing pitched reads C major, as the chroma alone does
func TestAKeysTonicIsTheChordMostOfItsBarsRestOn(t *testing.T) {
	am, onC, f, g, c := []int{9, 9, 0, 4}, []int{0, 9, 0, 4}, []int{5, 5, 9, 0}, []int{7, 7, 11, 2}, []int{0, 0, 4, 7}
	rip := func(b builtChords) *Rip {
		t.Helper()
		r, err := Ripper{Params: DefaultRipParams(), FrontEnd: b}.Samples(make([]float64, b.frames().frames()*RipHop), RipRate)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	inversions := builtChords{onC, onC, f, g, onC, onC, f, g}
	if root, scale := keyOf(inversions.frames().chroma()); root%12 != 0 || scale != ScaleMajor {
		t.Fatalf("the chroma alone names %d in scale %d, want C major", root, scale)
	}
	if r := rip(inversions); r.Root%12 != 9 || r.Scale != ScaleMinor || r.Progression[0] != 0 {
		t.Errorf("bars of A minor on C: %d in scale %d, chords %v, want A minor, its first bar on its tonic", r.Root, r.Scale, r.Progression)
	}
	turning := builtChords{am, am, f, g, am, am, f, c, c, c, c, c}
	if r := rip(turning); r.Root%12 != 0 || r.Scale != ScaleMajor {
		t.Errorf("four bars of A minor and five of C: %d in scale %d, want C major", r.Root, r.Scale)
	}
	s, err := NewRipStream(Ripper{Params: DefaultRipParams(), FrontEnd: turning})
	if err != nil {
		t.Fatal(err)
	}
	x, first := make([]float64, turning.frames().frames()*RipHop), -1
	for at := 0; at < len(x); at += RipRate / 2 {
		if err := s.Write(x[at:min(at+RipRate/2, len(x))], RipRate); err != nil {
			t.Fatal(err)
		}
		if b := s.Bars(); b != nil && first < 0 {
			first = at + RipRate/2
			if b.Root%12 != 9 || b.Scale != ScaleMinor {
				t.Errorf("the stream's first bars name %d in scale %d, want A minor", b.Root, b.Scale)
			}
		}
	}
	r, err := s.Close()
	if err != nil {
		t.Fatal(err)
	}
	if first < 0 || first >= len(x) || r.Root%12 != 9 || r.Scale != ScaleMinor {
		t.Errorf("the stream named its key at sample %d of %d and closes on %d in scale %d, want before the end and A minor held", first, len(x), r.Root, r.Scale)
	}
	if r := rip(builtChords{{}, {}, {}, {}, {}, {}}); r.Root != 36 || r.Scale != ScaleMajor {
		t.Errorf("nothing pitched: %d in scale %d, want C major at 36", r.Root, r.Scale)
	}
}

// TestTheChordsAreReadByTheirRoots: a rip's bars' chords, each its degree's root
// in its key, are right over the seconds that root is the given chord's,
// whatever the chord's other tones, and wrong where no bar of the rip's lies
func TestTheChordsAreReadByTheirRoots(t *testing.T) {
	r := &Rip{Root: 43, Scale: ScaleMinor, Progression: []int{0, 5, 2, 6}}
	for i := range 4*BeatsPerBar + 1 {
		r.Beats = append(r.Beats, 1+0.5*float64(i))
	}
	given := []RipChord{{0, 3, []int{7, 10, 2}}, {3, 5, []int{3, 7, 10}}, {5, 7, []int{0, 3, 7}}, {7, 10, []int{5, 9, 0, 3}}}
	if c := MatchChords(r, given); c.Given != 10 || c.Right != 6 {
		t.Errorf("%.2f of %.2f s right, want 6 of 10: G before the first bar and past the last, C where the rip says Bb, wrong", c.Right, c.Given)
	}
}

// barGrid is a 4/4 rip of bars bars, beat seconds a beat from 0.3 s, and its
// beats every step-th from the first
func barGrid(bars int, beat float64, step int) (*Rip, []float64) {
	r := &Rip{}
	var every []float64
	for i := range BeatsPerBar*bars + 1 {
		r.Beats = append(r.Beats, 0.3+float64(i)*beat)
		if i%step == 0 {
			every = append(every, r.Beats[i])
		}
	}
	return r, every
}

// TestMatchBarsScoresTheSameDownbeatsOne: a 4/4 rip grid against its own beats
// and bar lines has every line on a downbeat and every beat on a beat, at phase 0
func TestMatchBarsScoresTheSameDownbeatsOne(t *testing.T) {
	r, downbeats := barGrid(8, 0.5, BeatsPerBar)
	if s := MatchBars(r, r.Beats, downbeats); s != (BarScore{Ratio: 1, Same: true, Downbeats: 1, Beats: 1}) {
		t.Errorf("%+v", s)
	}
}

// TestMatchBarsReadsDownbeatsABeatEarlyAsPhaseAQuarter: against downbeats a beat
// before its lines, on the same beats, a 4/4 grid has no line on a downbeat and
// its lines a quarter of a bar late
func TestMatchBarsReadsDownbeatsABeatEarlyAsPhaseAQuarter(t *testing.T) {
	r, _ := barGrid(8, 0.5, 1)
	var downbeats []float64
	for i := BeatsPerBar - 1; i < len(r.Beats); i += BeatsPerBar {
		downbeats = append(downbeats, r.Beats[i])
	}
	if s := MatchBars(r, r.Beats, downbeats); !s.Same || s.Downbeats != 0 || math.Abs(s.Phase-0.25) > 1e-9 || s.Beats != 1 {
		t.Errorf("%+v", s)
	}
}

// TestMatchBarsCountsTheBeatsAtTheGridsEdges: against a truth begun two beats
// into a bar and ended three beats past its last line, a grid from that line to
// the first lacks the two beats before the one and the three after the other,
// and one opened a bar either side lacks none
func TestMatchBarsCountsTheBeatsAtTheGridsEdges(t *testing.T) {
	var beats, downbeats []float64
	for i := range 22 {
		if beats = append(beats, 0.3+0.5*float64(i)); i%BeatsPerBar == 2 {
			downbeats = append(downbeats, beats[i])
		}
	}
	inner, outer := &Rip{Beats: beats[2:19]}, &Rip{}
	for i := -2; i <= 22; i++ {
		outer.Beats = append(outer.Beats, 0.3+0.5*float64(i))
	}
	if s := MatchBars(inner, beats, downbeats); s.Before != 2 || s.BeforeLost != 2 || s.After != 3 || s.AfterLost != 3 {
		t.Errorf("from the first line to the last: %+v, want 2 of 2 lost before and 3 of 3 after", s)
	}
	if s := MatchBars(outer, beats, downbeats); s.Before != 2 || s.BeforeLost != 0 || s.After != 3 || s.AfterLost != 0 {
		t.Errorf("a bar opened either side: %+v, want none of 2 lost before and none of 3 after", s)
	}
}

// TestMatchBarsCallsAHalfLengthGridNotSame: a 4/4 grid at twice the truth's
// tempo has a line on every truth downbeat, yet its bar is half the truth's, so
// no downbeat counts
func TestMatchBarsCallsAHalfLengthGridNotSame(t *testing.T) {
	r, _ := barGrid(16, 0.25, 1)
	_, beats := barGrid(8, 0.5, 1)
	_, downbeats := barGrid(8, 0.5, BeatsPerBar)
	if s := MatchBars(r, beats, downbeats); s.Same || math.Abs(s.Ratio-0.5) > 1e-9 || s.Downbeats != 0 {
		t.Errorf("%+v", s)
	}
}

// TestReadJAMSBeatsReadsBeatsAndDownbeats: a JAMS file in GuitarSet's form, its
// pitch contour's data arrays by field, reads its beat_position times as beats
// and those at position 1 as downbeats
func TestReadJAMSBeatsReadsBeatsAndDownbeats(t *testing.T) {
	const jams = `{"annotations": [
	{"namespace": "pitch_contour", "data": {"time": [0.1], "duration": [0.0], "value": [{"index": 0, "frequency": 196.0, "voiced": true}], "confidence": [null]}},
	{"namespace": "beat_position", "data": [
		{"time": 0.5, "duration": 0.0, "value": {"position": 3, "measure": 0, "num_beats": 3, "beat_units": 4}, "confidence": null},
		{"time": 1.0, "duration": 0.0, "value": {"position": 1, "measure": 1, "num_beats": 3, "beat_units": 4}, "confidence": null},
		{"time": 1.5, "duration": 0.0, "value": {"position": 2, "measure": 1, "num_beats": 3, "beat_units": 4}, "confidence": null},
		{"time": 2.0, "duration": 0.0, "value": {"position": 3, "measure": 1, "num_beats": 3, "beat_units": 4}, "confidence": null},
		{"time": 2.5, "duration": 0.0, "value": {"position": 1, "measure": 2, "num_beats": 3, "beat_units": 4}, "confidence": null}]}],
	"file_metadata": {"duration": 3.0, "jams_version": "0.3.1"}, "sandbox": {}}`
	beats, downbeats, err := ReadJAMSBeats(strings.NewReader(jams))
	if err != nil || !slices.Equal(beats, []float64{0.5, 1, 1.5, 2, 2.5}) || !slices.Equal(downbeats, []float64{1, 2.5}) {
		t.Errorf("beats %v, downbeats %v, %v", beats, downbeats, err)
	}
}

// TestNoteLevelsReadARecordingsLoudness: of two notes a recording plays 20 dB
// apart, under a map that places the given seconds on it, the softer reads
// 20 dB lower, and a note it does not play, two octaves up, reads far under both.
func TestNoteLevelsReadARecordingsLoudness(t *testing.T) {
	const rate = 22050
	x := make([]float64, 3*rate)
	for i := range rate / 2 {
		ph := 2 * math.Pi * NoteFreq(69) * float64(i) / rate
		x[rate/2+i], x[2*rate+i] = 0.5*math.Sin(ph), 0.05*math.Sin(ph)
	}
	notes := []RipNote{{Start: 0, MIDI: 69}, {Start: 1.5, MIDI: 69}, {Start: 1.5, MIDI: 93}}
	lv := NoteLevels(x, rate, notes, func(s float64) float64 { return s + 0.5 }, 0)
	if d := lv[0] - lv[1]; math.Abs(d-20) > 1 {
		t.Errorf("the softer note reads %.1f dB under the louder, want 20", d)
	}
	if lv[2] > lv[1]-40 {
		t.Errorf("A6 over a recording of A4 reads %.1f dB against A4's %.1f", lv[2], lv[1])
	}
}

// TestMIDIRoundTrip: a transcript written as a MIDI file reads back note for
// note and hit for hit within half a tick, each line from its named track and
// each drum from the drum channel on its key, a note that ends as the next of its
// pitch starts kept apart from it, each glide as written and every note unmeasured.
func TestMIDIRoundTrip(t *testing.T) {
	in := []RipNote{
		{Start: 0, End: 1.2, MIDI: 40, Vel: 1, Bass: true, Bend: -12, BendAt: 0.5},
		{Start: 0.1, End: 0.4, MIDI: 72, Vel: 0.8, Bright: 0.9},
		{Start: 0.4, End: 0.73, MIDI: 72, Vel: 0.5, Bend: 1.46, BendAt: 0.6},
		{Start: 0.5, End: 1.1, MIDI: 67, Vel: 0.6, Second: true},
		{Start: 0.77, End: 1.234, MIDI: 76, Vel: 0.3, Bend: -0.5},
	}
	hits := []RipHit{{Start: 0, Drum: InstrKick, Vel: 1}, {Start: 0.22, Drum: InstrHihat, Vel: 0.5, Key: 44}, {Start: 0.44, Drum: InstrSnare, Vel: 0.8}}
	var file bytes.Buffer
	if err := WriteMIDI(&file, in, nil, hits, 137, Meter{}); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMIDI(&file)
	if err != nil {
		t.Fatal(err)
	}
	out, outHits := m.Notes, m.Hits
	if len(out) != len(in) || len(outHits) != len(hits) {
		t.Fatalf("read %d note(s) of %d, %d hit(s) of %d", len(out), len(in), len(outHits), len(hits))
	}
	half := 0.5 / (137.0 / 60 * midiDivision)
	for i, n := range out {
		w := in[i]
		if n.MIDI != w.MIDI || n.Bass != w.Bass || n.Second != w.Second || n.Bright != RipUnmeasured || n.Bend != w.Bend || n.BendAt != w.BendAt ||
			math.Abs(n.Start-w.Start) > half || math.Abs(n.End-w.End) > half || math.Abs(n.Vel-w.Vel) > 0.5/127 {
			t.Errorf("note %d: read %+v, wrote %+v", i, n, w)
		}
	}
	for i, h := range outHits {
		if w := hits[i]; h.Drum != w.Drum || h.Key != cmp.Or(w.Key, int(midiInstruments[w.Drum].keys[0])) || math.Abs(h.Start-w.Start) > half || math.Abs(h.Vel-w.Vel) > 0.5/127 {
			t.Errorf("hit %d: read %+v, wrote %+v", i, h, w)
		}
	}
	// a rip's lines by player, a track each by its name, the melody's first, read
	// back as the melody, the under and a further part, the bass named apart
	in[2].Line, in[3].Line, in[4].Line, in[4].Second = 0, 1, 2, true
	file.Reset()
	if err := WriteMIDI(&file, in, []RipLine{{Name: "voice"}, {Name: "guitar"}, {Name: "piano"}}, nil, 137, Meter{}); err != nil {
		t.Fatal(err)
	}
	if m, err = ReadMIDI(&file); err != nil || len(m.Notes) != len(in) {
		t.Fatalf("lines by player: %v, %d note(s) of %d", err, len(m.Notes), len(in))
	}
	for i, n := range m.Notes {
		if w := in[i]; n.MIDI != w.MIDI || n.Bass != w.Bass || n.Second != (w.Line > 0) || n.Further != (w.Line == 2) {
			t.Errorf("lines by player, note %d: read %+v, wrote %+v", i, n, w)
		}
	}
}

// smf is a type-1 file's header for tracks tracks, 480 ticks a quarter
func smf(tracks byte) []byte {
	return []byte{'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 1, 0, tracks, 0x01, 0xE0}
}

// track is a track chunk of the events given
func track(events ...byte) []byte {
	return append(binary.BigEndian.AppendUint32([]byte("MTrk"), uint32(len(events))), events...)
}

// TestReadMIDITempoMap: a type-1 file whose first track halves the tempo two
// beats in reads in seconds under that map; of its unnamed tracks, the one
// centered under E3 is the bass and the other the melody, and the drum channel's
// key 36 is a kick. Its notes use running status and a note-on at velocity 0.
func TestReadMIDITempoMap(t *testing.T) {
	file := smf(4)
	file = append(file, track(
		0x00, 0xFF, 0x51, 3, 0x07, 0xA1, 0x20, // 120 bpm
		0x87, 0x40, 0xFF, 0x51, 3, 0x0F, 0x42, 0x40, // 960 ticks on, 60 bpm
		0x00, 0xFF, 0x2F, 0)...)
	file = append(file, track(
		0x00, 0xFF, 0x03, 4, 'L', 'e', 'a', 'd',
		0x00, 0x90, 72, 100, // C5 at 0s
		0x83, 0x60, 72, 0, // its end at 480, 0.5s
		0x00, 76, 90, // E5 at 0.5s
		0x87, 0x40, 0x80, 76, 0, // its end at 1440, 2s
		0x00, 0xFF, 0x2F, 0)...)
	file = append(file, track(
		0x87, 0x40, 0x91, 36, 80, // C2 at 960, 1s
		0x87, 0x40, 0x81, 36, 0, // its end at 1920, 3s
		0x00, 0xFF, 0x2F, 0)...)
	file = append(file, track(
		0x00, 0x99, 36, 100,
		0x83, 0x60, 0x89, 36, 0,
		0x00, 0xFF, 0x2F, 0)...)
	m, err := ReadMIDI(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	notes, hits := m.Notes, m.Hits
	if len(hits) != 1 || hits[0].Drum != InstrKick || hits[0].Start != 0 {
		t.Errorf("drums read %+v, want a kick at 0s", hits)
	}
	want := []RipNote{
		{Start: 0, End: 0.5, MIDI: 72},
		{Start: 0.5, End: 2, MIDI: 76},
		{Start: 1, End: 3, MIDI: 36, Bass: true},
	}
	if len(notes) != len(want) {
		t.Fatalf("read %+v", notes)
	}
	for i, n := range notes {
		w := want[i]
		if n.MIDI != w.MIDI || n.Bass != w.Bass || n.Second || math.Abs(n.Start-w.Start) > 1e-9 || math.Abs(n.End-w.End) > 1e-9 {
			t.Errorf("note %d: %+v, want %+v", i, n, w)
		}
	}
}

// TestMIDIScoreRipsAsTheLoop: the events a rendered loop plays, written as a
// MIDI file and read back as a rip, give the loop's own patterns, in its key,
// at its tempo, its first bar from the file's start.
func TestMIDIScoreRipsAsTheLoop(t *testing.T) {
	const bpm, bars = 140, 8
	_, slots := startLoopEngine(t)
	step := 60.0 / bpm / StepsPerBeat
	var notes []RipNote
	var hits []RipHit
	timeline, heads := steady(slots, bpm, Meter{}, bars)
	for _, e := range ExpectedEvents(timeline, heads, DefaultRootNote, ScalePhrygian, nil) {
		at := float64(e.Bar*StepsPerBar+e.Step) * step
		if e.Instr.IsDrum() {
			hits = append(hits, RipHit{Start: at, Drum: e.Instr, Vel: e.Vel})
			continue
		}
		notes = append(notes, RipNote{Start: at, End: at + float64(e.Dur)*step, MIDI: e.MIDI, Vel: e.Vel, Bass: e.MIDI < RipBassTop})
	}
	var file bytes.Buffer
	if err := WriteMIDI(&file, notes, nil, hits, bpm, Meter{}); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMIDI(&file)
	if err != nil {
		t.Fatal(err)
	}
	r, dropped := m.Rip()
	if r.BPM != bpm || r.Downbeat != 0 || len(r.Bars) != bars || r.Root != DefaultRootNote || r.Scale != ScalePhrygian || dropped != 0 {
		t.Fatalf("%d bpm from %.2fs, %d bars, root %d scale %d, %d dropped", r.BPM, r.Downbeat, len(r.Bars), r.Root, r.Scale, dropped)
	}
	// a velocity travels as one of 127 steps
	rounded := func(pats []*PatternDef) []*PatternDef {
		for _, p := range pats {
			for _, tr := range p.Track {
				for i := range tr.Event {
					tr.Event[i].Vel = math.Round(tr.Event[i].Vel*127) / 127
				}
			}
		}
		return pats
	}
	want := ExpectedRip(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil)
	if got, want := rounded(r.Patterns("loop", 4)), rounded(want.Patterns("loop", 4)); !reflect.DeepEqual(got, want) {
		t.Errorf("patterns\n%+v\nwant\n%+v", got, want)
	}
}

// TestMIDIScoreKeepsItsFirstTempo: a score in 4/4 that starts at 60 bpm and
// speeds to 120 two quarters in rips at its first tempo, 60 being in the
// sequencer's range, its bar its own; its beats and its notes follow its ticks
// under the tempo map, the change counted.
func TestMIDIScoreKeepsItsFirstTempo(t *testing.T) {
	file := append(smf(2), track(
		0x00, 0xFF, 0x51, 3, 0x0F, 0x42, 0x40, // 60 bpm
		0x87, 0x40, 0xFF, 0x51, 3, 0x07, 0xA1, 0x20, // 960 ticks on, 120 bpm
		0x00, 0xFF, 0x2F, 0)...)
	file = append(file, track(
		0x00, 0x90, 72, 100, // C5 for a quarter, 1s
		0x83, 0x60, 0x80, 72, 0,
		0x87, 0x40, 0x90, 74, 100, // D5 at 1440, 2.5s, for a quarter, 0.5s
		0x83, 0x60, 0x80, 74, 0,
		0x00, 0xFF, 0x2F, 0)...)
	m, err := ReadMIDI(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := m.Rip()
	if m.BPM != 60 || m.Changes != 1 || r.BPM != 60 || r.Meter != (Meter{}) || len(r.Bars) != 1 {
		t.Fatalf("file at %.1f bpm with %d change(s); rip at %d bpm in %s, %d bar(s)", m.BPM, m.Changes, r.BPM, r.Meter, len(r.Bars))
	}
	for i, want := range []float64{0, 1, 2, 2.5, 3} {
		if math.Abs(r.Beats[i]-want) > 1e-6 {
			t.Errorf("beat %d at %.3fs, want %.3fs", i, r.Beats[i], want)
		}
	}
	// a crotchet is a beat, four steps, before the change and after it
	if mel := r.Bars[0].Lines[0]; len(mel) != 2 || mel[0].Dur != 4 || mel[1].Pos != 12 || mel[1].Dur != 4 {
		t.Errorf("melody %+v", mel)
	}
}

// TestALineKeepsEveryPitchStruckAtAStep: a chord of three in one line rips as
// three steps at its step, and a pitch struck twice there as its louder one
func TestALineKeepsEveryPitchStruckAtAStep(t *testing.T) {
	m, err := ReadMIDI(bytes.NewReader(append(smf(1), track(
		0x00, 0x90, 60, 100, 0x00, 0x90, 64, 100, 0x00, 0x90, 67, 100, 0x00, 0x90, 67, 60, // C4 E4 G4, and G4 again
		0x83, 0x60, 0x80, 60, 0, 0x00, 0x80, 64, 0, 0x00, 0x80, 67, 0, 0x00, 0x80, 67, 0,
		0x00, 0xFF, 0x2F, 0)...)))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := m.Rip()
	var at0 []Step
	for _, s := range r.Bars[0].Lines[0] {
		if s.Pos == 0 {
			at0 = append(at0, s)
		}
	}
	if len(at0) != 3 || at0[2].Vel < 0.7 {
		t.Errorf("steps at the chord's step %+v, want C4, E4 and G4 once each", at0)
	}
}

// TestMIDIScoreBarsFromItsTimeSignature: a file that names no time signature is
// in 4/4 from its start; one whose first bar is shorter than its signature's,
// a pickup, rips in that signature with its first bar line where the full bars
// begin and a bar before it holding the pickup.
func TestMIDIScoreBarsFromItsTimeSignature(t *testing.T) {
	notes := []byte{
		0x00, 0x90, 72, 100, // C5 at 0 for a quarter
		0x83, 0x60, 0x80, 72, 0,
		0x00, 0x90, 74, 100, // D5 at 480 for a whole bar
		0x8F, 0x00, 0x80, 74, 0,
		0x00, 0xFF, 0x2F, 0}
	plain, err := ReadMIDI(bytes.NewReader(append(smf(1), track(notes...)...)))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := plain.Rip()
	if plain.Meter != (Meter{}) || r.Downbeat != 0 || len(r.Bars) != 2 || r.Bars[0].Lines[0][1].Pos != 4 {
		t.Errorf("no signature: %v, first bar from %.2fs, %d bar(s), melody %+v", plain.Meter, r.Downbeat, len(r.Bars), r.Bars[0].Lines[0])
	}
	meters := []byte{
		0x00, 0xFF, 0x58, 4, 1, 2, 24, 8, // 1/4 at 0
		0x83, 0x60, 0xFF, 0x58, 4, 3, 2, 24, 8, // 3/4 at 480
		0x00, 0xFF, 0x2F, 0}
	picked, err := ReadMIDI(bytes.NewReader(append(append(smf(2), track(meters...)...), track(notes...)...)))
	if err != nil {
		t.Fatal(err)
	}
	r, _ = picked.Rip()
	if picked.Meter != (Meter{3, 4}) || r.Meter != picked.Meter || math.Abs(r.Downbeat+1) > 1e-6 || len(r.Bars) != 3 {
		t.Fatalf("a pickup: %v ripped in %v, first bar from %.2fs, %d bar(s)", picked.Meter, r.Meter, r.Downbeat, len(r.Bars))
	}
	if mel := r.Bars[0].Lines[0]; len(mel) != 1 || mel[0].Pos != 8 || len(r.Bars[1].Lines[0]) != 1 || r.Bars[1].Lines[0][0].Pos != 0 {
		t.Errorf("pickup bar %+v, first full bar %+v", mel, r.Bars[1].Lines[0])
	}
}

// TestMIDIScoreDropsNotesOutOfRange: a note under E1 or over C7 is no note a
// rip holds, so a score's is dropped and counted, the rest kept.
func TestMIDIScoreDropsNotesOutOfRange(t *testing.T) {
	m := &MIDIScore{BPM: 120, division: 480, end: 1920, clock: []midiTempo{{perTick: 0.5 / 480}}, Notes: []RipNote{
		{Start: 0, End: 0.5, MIDI: RipMinMIDI - 1}, {Start: 0.5, End: 1, MIDI: 60, Vel: 1}, {Start: 1, End: 1.5, MIDI: RipMaxMIDI}}}
	r, dropped := m.Rip()
	if dropped != 2 || len(r.Notes) != 1 || r.Notes[0].MIDI != 60 || len(r.Bars[0].Lines[0]) != 1 {
		t.Errorf("%d dropped, transcript %+v, melody %+v", dropped, r.Notes, r.Bars[0].Lines[0])
	}
}

// TestRenderLinesPlaysOnlyTheInstrumentsNamed: the loop rendered with only the
// bass is quieter than with everything and not silent, and with no instrument
// named it is silence.
func TestRenderLinesPlaysOnlyTheInstrumentsNamed(t *testing.T) {
	ae, slots := startLoopEngine(t)
	tl := [][MusicSlots]PatternID{slots, slots}
	render := func(only []InstrumentType) float64 {
		buf, err := ae.RenderLines(tl, 120, Meter{}, DefaultRootNote, ScalePhrygian, nil, 1, only)
		if err != nil {
			t.Fatal(err)
		}
		var e float64
		for _, v := range buf {
			e += v * v
		}
		return math.Sqrt(e / float64(len(buf)))
	}
	all, bass, none := render(nil), render([]InstrumentType{InstrBass}), render([]InstrumentType{})
	if none != 0 || bass == 0 || bass >= all {
		t.Errorf("rms all %.4f, bass alone %.4f, nothing %.4f", all, bass, none)
	}
}

// TestNotesRingOnAcrossAChangedBarLine: a note held over a song's bar line into
// another pattern sounds as it does into its own pattern's next bar, sample for
// sample, until the new pattern's first note.
func TestNotesRingOnAcrossAChangedBarLine(t *testing.T) {
	ae, _ := startLoopEngine(t)
	held := RegisterPattern(&Pattern{Name: "held", Steps: 16, Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 8, Vel: 0.9, Dur: 16}}}}})
	late := RegisterPattern(&Pattern{Name: "late", Steps: 16, Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 8, Vel: 0.9, Deg: 4, Dur: 4}}}}})
	render := func(second PatternID) []float64 {
		buf, err := ae.RenderTimeline([][MusicSlots]PatternID{{slotBass: held}, {slotBass: second}}, 120, Meter{}, DefaultRootNote, ScalePhrygian, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		return buf
	}
	bar := SamplesPerBar(120, Meter{})
	ring := bar + 8*SamplesPerStep(120)
	same, other := render(held)[bar:ring], render(late)[bar:ring]
	if !slices.Equal(same, other) || slices.Max(same) <= 0 {
		t.Errorf("the held note under the next pattern differs from it under its own, peak %.3f", slices.Max(same))
	}
}

// TestRipParamsAreData is the rule the parameters live by: a [rip] document
// round-trips, a key outside its range or unknown is refused, and the gene vector
// is the parameters again but for the highest key, which no gene carries and a
// document holds only where it is set.
func TestRipParamsAreData(t *testing.T) {
	p := DefaultRipParams()
	data, err := MarshalRipParams(p)
	if err != nil {
		t.Fatal(err)
	}
	back, err := LoadRipParams(data)
	if err != nil || back != p || strings.Contains(string(data), "highest_key") {
		t.Fatalf("round trip: %v\n%s", err, data)
	}
	keyed := p
	keyed.HighestKey = 88
	if data, err := MarshalRipParams(keyed); err != nil || !strings.Contains(string(data), "highest_key = 88") {
		t.Errorf("a highest key written: %v\n%s", err, data)
	} else if back, err := LoadRipParams(data); err != nil || back != keyed {
		t.Errorf("a highest key read back: %v, %+v", err, back)
	}
	if _, err := LoadRipParams([]byte("[rip]\nhighest_key = 120\n")); err == nil {
		t.Error("a highest key over the piano's was accepted")
	}
	if again := RipParamsFromGenes(keyed.Genes()); again != p {
		t.Errorf("a gene carries the highest key: %+v", again)
	}
	if _, err := LoadRipParams([]byte("[rip]\nkick_share = 5\n")); err == nil {
		t.Error("a share of five was accepted")
	}
	if _, err := LoadRipParams([]byte("[rip]\nkick_shares = 0.1\n")); err == nil {
		t.Error("an unknown key was accepted")
	}
	partial, err := LoadRipParams([]byte("[rip]\nharmonics = 4\n"))
	if err != nil || partial.Harmonics != 4 || partial.Jump != p.Jump {
		t.Errorf("a partial document: %v, %+v", err, partial)
	}
	if again := RipParamsFromGenes(p.Genes()); again != p {
		t.Errorf("genes do not round-trip: %+v", again)
	}
	if len(RipGeneRanges()) != len(p.Genes()) {
		t.Error("ranges and genes differ in length")
	}
}

// TestANoteOverTheHighestKeyIsNotWritten: under a highest key a rip writes no
// note over it, in its transcript or its bars, and its stages say each went at
// the highest key; every other note, step, voice and stage is the rip's under
// none, offline and from a stream
func TestANoteOverTheHighestKeyIsNotWritten(t *testing.T) {
	ae, slots := startLoopEngine(t)
	buf, err := ae.RenderMusic(slots, 176, Meter{}, 4, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	ways := map[string]func(Ripper) (*Rip, error){
		"offline": func(rp Ripper) (*Rip, error) { return rp.Samples(buf, AudioSampleRate) },
		"from a stream": func(rp Ripper) (*Rip, error) {
			s, err := NewRipStream(rp)
			for at, block := 0, AudioSampleRate/2; err == nil && at < len(buf); at += block {
				err = s.Write(buf[at:min(at+block, len(buf))], AudioSampleRate)
			}
			if err != nil {
				return nil, err
			}
			return s.Close()
		},
	}
	for how, rip := range ways {
		rp := Ripper{Params: DefaultRipParams(), FrontEnd: struck{}, Stages: true}
		all, err := rip(rp)
		if err != nil || len(all.Notes) == 0 {
			t.Fatalf("%s: no notes to read a key over: %v", how, err)
		}
		rp.Params.HighestKey = slices.MaxFunc(all.Notes, func(a, b RipNote) int { return a.MIDI - b.MIDI }).MIDI - 1
		kept, err := rip(rp)
		if err != nil {
			t.Fatal(err)
		}
		over := func(midi int) bool { return midi > rp.Params.HighestKey }
		want := *all
		want.Params = rp.Params
		want.Notes = slices.DeleteFunc(slices.Clone(all.Notes), func(n RipNote) bool { return over(n.MIDI) })
		want.Bars = slices.Clone(all.Bars)
		for b := range want.Bars {
			step := func(s Step) bool { return over(StepPitch(all.Root, all.Scale, s.Deg, s.Oct, s.Acc)) }
			bar := &want.Bars[b]
			bar.Lines[0], bar.Lines[1], bar.Bass = slices.DeleteFunc(slices.Clone(bar.Lines[0]), step), slices.DeleteFunc(slices.Clone(bar.Lines[1]), step), slices.DeleteFunc(slices.Clone(bar.Bass), step)
		}
		var highest []RipChange
		want.Stages = slices.DeleteFunc(slices.Clone(kept.Stages), func(c RipChange) bool {
			if c.Stage == StageHighest {
				highest = append(highest, c)
			}
			return c.Stage == StageHighest
		})
		if !reflect.DeepEqual(want.Stages, all.Stages) {
			t.Errorf("%s: the stages but the highest key's are not the rip's under none", how)
		}
		want.Stages = kept.Stages
		switch dropped := len(all.Notes) - len(want.Notes); {
		case dropped == 0:
			t.Errorf("%s: no note of %d over key %d", how, len(all.Notes), rp.Params.HighestKey)
		case !reflect.DeepEqual(kept.Notes, want.Notes):
			t.Errorf("%s: %d notes under key %d, want the %d of the rip under none, in its order", how, len(kept.Notes), rp.Params.HighestKey, len(want.Notes))
		case !reflect.DeepEqual(kept.Bars, want.Bars):
			t.Errorf("%s: the bars under key %d are not those under none less their %d steps over it", how, rp.Params.HighestKey, dropped)
		case !reflect.DeepEqual(kept, &want):
			t.Errorf("%s: the rip under key %d, but its notes and bars, is not the rip under none", how, rp.Params.HighestKey)
		}
		for _, c := range highest {
			if c.Kind != RipDropped || !over(c.MIDI) {
				t.Errorf("%s: the highest key's stage %+v", how, c)
			}
		}
		if how == "offline" && len(highest) != len(all.Notes)-len(want.Notes) {
			t.Errorf("offline: the stages keep %d note(s) at the highest key, %d were not written", len(highest), len(all.Notes)-len(want.Notes))
		}
	}
}

// TestRipPatternsWindowTheBars is the rule Patterns writes by: a pattern per part
// per window of up to four bars, the last window as long as what is left.
func TestRipPatternsWindowTheBars(t *testing.T) {
	r := &Rip{Root: 40, Scale: ScalePhrygian, Bars: make([]RipBar, 6), Lines: []RipLine{{Name: "melody"}}}
	for b := range r.Bars {
		r.Bars[b].Drums[InstrKick] = []Step{{Pos: 0, Vel: 1}}
		r.Bars[b].Lines = [][]Step{{{Pos: 8, Vel: 0.5, Deg: b % 7, Oct: 2, Dur: 2}}}
	}
	pats := r.Patterns("x", 4)
	if len(pats) != 4 {
		t.Fatalf("%d patterns, want two windows of a beat and a melody", len(pats))
	}
	if pats[0].Name != "x_beat_1" || pats[0].Steps != 64 || pats[2].Name != "x_beat_2" || pats[2].Steps != 32 {
		t.Errorf("windows %s/%d and %s/%d", pats[0].Name, pats[0].Steps, pats[2].Name, pats[2].Steps)
	}
	if ev := pats[3].Track[0].Event; len(ev) != 2 || ev[1].Pos != 24 || ev[1].Deg != 5 {
		t.Errorf("second melody window: %+v", ev)
	}
	for _, p := range pats {
		if _, err := p.Pattern(); err != nil {
			t.Errorf("%s: %v", p.Name, err)
		}
	}
}

// TestRipSongIsADictionaryAndATimeline: bars within the threshold of one another
// share a pattern, each group's medoid standing for it, the song plays them in
// the rip's order at its tempo and key, and the document carries it with the
// patterns, validated, resolvable to a timeline and back to the same song.
func TestRipSongIsADictionaryAndATimeline(t *testing.T) {
	r := &Rip{BPM: 120, Root: 40, Scale: ScaleMinor, Progression: []int{0, 5}, Bars: make([]RipBar, 6), Lines: []RipLine{{Name: "melody"}}}
	for b := range r.Bars {
		r.Bars[b].Drums[InstrKick] = []Step{{Pos: 0, Vel: 1}, {Pos: 8, Vel: 1}}
		if b%3 == 2 { // every third bar a snare joins: one hit in three differs
			r.Bars[b].Drums[InstrSnare] = []Step{{Pos: 4, Vel: 0.9}}
		}
		if b < 4 {
			r.Bars[b].Lines = [][]Step{{{Pos: 0, Vel: 0.8, Deg: b % 2, Oct: 2, Dur: 4}}}
		}
	}
	// four items a tenth apart: the pairs join at 0.1 and the pairs at 0.2 by
	// their mean, so a threshold between keeps two groups and one above makes one
	assign, medoids := Cluster(4, func(i, j int) float64 { return math.Abs(float64(i-j)) / 10 }, 0.15)
	if !slices.Equal(assign, []int{0, 0, 1, 1}) || len(medoids) != 2 {
		t.Errorf("items a tenth apart clustered %v with medoids %v under 0.15", assign, medoids)
	}
	if assign, medoids = Cluster(4, func(i, j int) float64 { return math.Abs(float64(i-j)) / 10 }, 0.25); !slices.Equal(assign, []int{0, 0, 0, 0}) || (medoids[0] != 1 && medoids[0] != 2) {
		t.Errorf("items a tenth apart clustered %v with medoids %v under 0.25", assign, medoids)
	}
	beat := r.Cluster(RipBeat, 0.05)
	if !slices.Equal(beat, []int{0, 0, 2, 0, 0, 2}) {
		t.Errorf("beat groups %v, want the snare bars apart", beat)
	}
	if loose := r.Cluster(RipBeat, 0.5); !slices.Equal(loose, []int{0, 0, 0, 0, 0, 0}) {
		t.Errorf("within a half every bar is one group: %v", loose)
	}
	melody := r.Cluster(RipMelody, 0.05)
	if !slices.Equal(melody, []int{0, 1, 0, 1, -1, -1}) {
		t.Errorf("melody groups %v, want two alternating and the silent bars out", melody)
	}
	pats, song := r.Song("x", [RipParts][]int{beat, melody, r.Cluster(RipBass, 0.05)})
	if len(pats) != 4 || pats[0].Name != "x_beat_a" || pats[1].Name != "x_beat_b" || pats[2].Name != "x_melody_a" || pats[3].Name != "x_melody_b" {
		names := make([]string, len(pats))
		for i, p := range pats {
			names[i] = p.Name
		}
		t.Fatalf("dictionary %v", names)
	}
	if song.BPM != 120 || song.Scale != "minor" || len(song.Bars) != 6 || song.Bars[2][0] != "x_beat_b" || song.Bars[4][1] != "" || song.Bars[3][1] != "x_melody_b" {
		t.Errorf("song %+v", song)
	}
	if err := ValidateSong(song); err != nil {
		t.Fatal(err)
	}
	data, err := MarshalPatternFile(&PatternSpecFile{Pattern: pats, Song: []*SongDef{song}})
	if err != nil {
		t.Fatal(err)
	}
	f, err := LoadPatternFile(data)
	if err != nil || len(f.Pattern) != 4 || len(f.Song) != 1 || !reflect.DeepEqual(f.Song[0], song) {
		t.Fatalf("the document came back as %v, %+v", err, f)
	}
	ids := map[string]PatternID{"x_beat_a": 3, "x_beat_b": 4, "x_melody_a": 5, "x_melody_b": 6}
	tl, err := song.Timeline(func(n string) PatternID { return ids[n] })
	if err != nil || len(tl) != 6 || tl[2][0] != 4 || tl[1][1] != 6 || tl[5][1] != PatternSilence {
		t.Errorf("timeline %v: %v", tl, err)
	}
	if _, err := song.Timeline(func(string) PatternID { return PatternSilence }); err == nil {
		t.Error("an unregistered name resolved")
	}
	if letters(0) != "a" || letters(25) != "z" || letters(26) != "aa" || letters(27) != "ab" {
		t.Errorf("letters %s %s %s %s", letters(0), letters(25), letters(26), letters(27))
	}
}

// TestReadWAVReadsWhatWriteWAVWrote is the round trip of the two, and the other
// widths a recording comes in.
func TestReadWAVReadsWhatWriteWAVWrote(t *testing.T) {
	src := make([]float64, 1000)
	for i := range src {
		src[i] = 0.5 * math.Sin(float64(i)/10)
	}
	var b bytes.Buffer
	if err := WriteWAV(&b, src); err != nil {
		t.Fatal(err)
	}
	got, rate, err := ReadWAV(&b)
	if err != nil || rate != AudioSampleRate || len(got) != len(src) {
		t.Fatalf("read: %v, %d Hz, %d samples", err, rate, len(got))
	}
	for i := range src {
		if math.Abs(got[i]-src[i]) > 2.0/32768 { // the writer scales by 32767 and truncates
			t.Fatalf("sample %d: %g, wrote %g", i, got[i], src[i])
		}
	}
	// a 24-bit mono file at 48 kHz with a chunk the reader does not know
	var w bytes.Buffer
	le := binary.LittleEndian
	w.WriteString("RIFF")
	binary.Write(&w, le, uint32(0))
	w.WriteString("WAVE")
	w.WriteString("LIST")
	binary.Write(&w, le, uint32(3))
	w.Write([]byte{1, 2, 3, 0}) // padded to even
	w.WriteString("fmt ")
	binary.Write(&w, le, uint32(16))
	binary.Write(&w, le, uint16(1))
	binary.Write(&w, le, uint16(1))
	binary.Write(&w, le, uint32(48000))
	binary.Write(&w, le, uint32(48000*3))
	binary.Write(&w, le, uint16(3))
	binary.Write(&w, le, uint16(24))
	w.WriteString("data")
	binary.Write(&w, le, uint32(6))
	w.Write([]byte{0, 0, 0x40, 0, 0, 0xC0}) // +0.5, -0.5
	got, rate, err = ReadWAV(&w)
	if err != nil || rate != 48000 || len(got) != 2 || got[0] != 0.5 || got[1] != -0.5 {
		t.Fatalf("24-bit: %v, %d Hz, %v", err, rate, got)
	}
}

// TestStepAccidentalKeepsAPitchOffTheKey: a step's accidental is the semitones
// its pitch sits off the nearest degree, so every pitch reads back as itself
// through a key, a document carries it, and a rip tells it from the degree alone.
func TestStepAccidentalKeepsAPitchOffTheKey(t *testing.T) {
	for midi := RipMinMIDI; midi < RipMaxMIDI; midi++ {
		deg, oct, acc := PitchStep(40, ScalePhrygian, midi)
		if back := StepPitch(40, ScalePhrygian, deg, oct, acc); back != midi || acc < -1 || acc > 1 {
			t.Fatalf("midi %d reads as degree %d octave %d accidental %d, back %d", midi, deg, oct, acc, back)
		}
	}
	pats, err := LoadPatternsTOML([]byte("[[pattern]]\nname = \"sharp\"\nsteps = 16\n[[pattern.track]]\ninstr = \"lead\"\nevent = [{pos = 0, vel = 0.9, deg = 1, oct = 1, acc = 1}]\n"))
	if err != nil || len(pats) != 1 || len(pats[0].Tracks) != 1 || pats[0].Tracks[0].Events[0].Acc != 1 {
		t.Fatalf("a document's acc: %v %+v", err, pats)
	}
	plain := &RipBar{Lines: [][]Step{{{Pos: 0, Vel: 0.9, Deg: 1, Oct: 1}}}}
	sharp := &RipBar{Lines: [][]Step{{{Pos: 0, Vel: 0.9, Deg: 1, Oct: 1, Acc: 1}}}}
	a := &Rip{BPM: 120, Root: 40, Scale: ScalePhrygian, Bars: []RipBar{*plain}}
	b := &Rip{BPM: 120, Root: 40, Scale: ScalePhrygian, Bars: []RipBar{*sharp}}
	if d := BarDistance(plain, sharp); d <= 0 || CompareRips(a, b).Melody >= 1 || CompareRips(b, b).Melody != 1 {
		t.Errorf("a sharp is another note: distance %.2f, melody %.2f", d, CompareRips(a, b).Melody)
	}
}

// TestRipReadsADetunedRecording: a recording tuned forty cents flat of A440 is
// heard on its own tuning, so its notes read as they do in tune rather than
// wobbling between the two semitones each sits between.
func TestRipReadsADetunedRecording(t *testing.T) {
	const bpm, bars = 140, 8
	ae, slots := startLoopEngine(t)
	buf, err := ae.RenderMusic(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	// the engine's own tuning: the loop rendered forty cents flat, as a corpus
	// loop standing in for such a recording is
	ae.SetTuning(-40)
	low, err := ae.RenderMusic(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	ae.SetTuning(0)
	if err != nil {
		t.Fatal(err)
	}
	want := ExpectedRip(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil)
	plainOnly(t)
	inTune, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}.Samples(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	// the same render read as if sampled slower: every pitch forty cents flat,
	// the tempo slower by the same ratio
	flat := math.Pow(2, -40.0/1200)
	rate := int(math.Round(AudioSampleRate * flat))
	detuned, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: int(math.Round(bpm * flat))}}.Samples(buf, rate)
	if err != nil {
		t.Fatal(err)
	}
	a, b := CompareRips(inTune, want), CompareRips(detuned, want)
	t.Logf("in tune %+.1f cents %+v; detuned %+.1f cents %+v", inTune.Tuning, a, detuned.Tuning, b)
	if inTune.Tuning < -8 || inTune.Tuning > 8 || detuned.Tuning < -48 || detuned.Tuning > -32 {
		t.Errorf("tuning heard %+.1f and %+.1f cents, want about 0 and -40", inTune.Tuning, detuned.Tuning)
	}
	if b.Melody < a.Melody-0.1 || b.Bass < a.Bass-0.1 {
		t.Errorf("detuned melody %.2f bass %.2f against %.2f and %.2f in tune", b.Melody, b.Bass, a.Melody, a.Bass)
	}
	// the loop rendered flat reads so and keeps its notes
	lowRip, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}.Samples(low, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	c := CompareRips(lowRip, want)
	t.Logf("rendered flat %+.1f cents %+v", lowRip.Tuning, c)
	if lowRip.Tuning < -48 || lowRip.Tuning > -32 || c.Melody < a.Melody-0.1 || c.Bass < a.Bass-0.1 || ae.Tuning() != 0 {
		t.Errorf("rendered flat: tuning %+.1f, melody %.2f bass %.2f, engine back at %+.0f", lowRip.Tuning, c.Melody, c.Bass, ae.Tuning())
	}
}

// TestTheBarsReachWhatTheRecordingHolds: eight whole bars of the loop, and eight
// begun and cut two beats into a bar, their heads marking the beats and lines,
// lay every hit heard in a bar, but the click of the cut on the last frames, and
// a beat on every beat marked, under either decoder, offline and streamed, the
// first bar and the last holding their kicks; beats marked alone open bars too
func TestTheBarsReachWhatTheRecordingHolds(t *testing.T) {
	for _, margin := range eitherPath { // two beats before the first line and after the last, nothing struck
		p := DefaultRipParams()
		p.GridMargin = margin
		g, _, _, err := Ripper{}.grid(headFrames(500, 1000, 40, 0, 4, 2), ripEvents{}, p, true)
		if err != nil || len(g.lines) != 5 || !every(g.lines, -80, 160) {
			t.Errorf("grid_margin %g: %v, lines %v: want five, every 160 frames from -80 to 560", margin, err, g.lines)
		}
	}
	const bpm, bars = 160, 8
	ae, slots := startLoopEngine(t)
	full, _ := heardLoop(t, ae, slots, Meter{}, bpm, bpm, bars+3, func(int) (float64, float64) { return 0, 0 })
	beat := 60.0 / bpm
	for _, from := range []int{4, 6} { // beats into the render, past its first bar's fade
		x := full[int(float64(from)*beat*RipRate):int(float64(from+bars*BeatsPerBar)*beat*RipRate)]
		f, err := RipTestHarness().Hear(x, RipRate, DefaultRipParams())
		if err != nil {
			t.Fatal(err)
		}
		n := f.frames()
		f.Beat, f.Downbeat = slices.Repeat([]float64{0.01}, n), slices.Repeat([]float64{0.01}, n)
		var marks []float64
		for i := from; ; i++ {
			c := int(math.Round((float64(i-from)*beat)/f.Hop)) - ripOnsetLead
			if c >= n {
				break
			}
			if c >= 0 {
				marks = append(marks, float64(c)*f.Hop)
			}
			for k := max(c-1, 0); k <= c+1 && k < n; k++ {
				if f.Beat[k] = 0.98; i%BeatsPerBar == 0 {
					f.Downbeat[k] = 0.98
				}
			}
		}
		for _, margin := range eitherPath {
			for _, stream := range []bool{false, true} {
				p := DefaultRipParams()
				p.GridMargin = margin
				g := *f
				r, err := framesRip(Ripper{Params: p, Stages: true}, &g, x, stream)
				if err != nil {
					t.Fatal(err)
				}
				name := fmt.Sprintf("from beat %d, grid_margin %g, streamed %v", from, margin, stream)
				want := bars + min(from%BeatsPerBar, 1) // a pickup and a closing bar about seven whole
				kicked := func(b, pos int) bool {
					return slices.ContainsFunc(r.Bars[b].Drums[InstrKick], func(s Step) bool { return s.Pos == pos })
				}
				first := 4 * (from % BeatsPerBar) // the first kick's step
				if len(r.Bars) != want || len(r.Progression) != want || !kicked(0, first) || !kicked(len(r.Bars)-1, 0) || !kicked(len(r.Bars)-1, 4) {
					t.Errorf("%s: %d bars, %d chords, the first bar's kicks %v, the last's %v: want %d bars and chords, a kick on step %d first and on 0 and 4 last",
						name, len(r.Bars), len(r.Progression), r.Bars[0].Drums[InstrKick], r.Bars[len(r.Bars)-1].Drums[InstrKick], want, first)
				}
				if s := MatchBars(r, marks, nil); s.Beats != 1 {
					t.Errorf("%s: %.3f of the beats marked have a beat, the rip's %v", name, s.Beats, r.Beats)
				}
				for _, c := range r.Stages {
					if c.Stage == StageBars && c.Why == WhyOutside && c.Start < float64(len(x)-RipN/2)/RipRate {
						t.Errorf("%s: a hit heard at %.2fs lies outside the bars", name, c.Start)
					}
				}
			}
		}
	}
}

// TestRipOpensAPickupBar: a recording that begins inside a bar, notes leading
// into the first full one, gets a bar before it holding them, opening before
// the recording starts; the comparison skips it against a truth without one,
// and the notes' lag against the beats is taken out before they are quantized.
func TestRipOpensAPickupBar(t *testing.T) {
	const bpm, bars = 140, 8
	ae, slots := startLoopEngine(t)
	buf, err := ae.RenderMusic(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := ExpectedRip(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil)
	cut := 10 * SamplesPerBar(bpm, Meter{}) / StepsPerBar // the recording starts on the tenth step
	plainOnly(t)
	r, err := harnessRip(buf[cut:], AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	score := CompareRips(r, want)
	t.Logf("downbeat %.2fs bars %d score %+v, pickup melody %v", r.Downbeat, len(r.Bars), score, r.Bars[0].Lines[0])
	if r.Downbeat >= 0 || len(r.Bars) != bars || len(r.Bars[0].Lines[0]) < 2 {
		t.Fatalf("downbeat %.2fs, %d bars, pickup melody %v", r.Downbeat, len(r.Bars), r.Bars[0].Lines[0])
	}
	for _, st := range r.Bars[0].Lines[0] {
		if st.Pos < 8 {
			t.Errorf("a note at step %d of the pickup bar, before the recording starts", st.Pos)
		}
	}
	if score.Melody < 0.7 || score.Bass < 0.7 {
		t.Errorf("score %+v", score)
	}
	// a truth with the same pickup bar grades itself perfect
	with := &Rip{BPM: bpm, Root: want.Root, Scale: want.Scale, Downbeat: -float64(BeatsPerBar*60) / bpm, Bars: append([]RipBar{{}}, want.Bars...)}
	if s := CompareRips(with, want); s.Total != 1 {
		t.Errorf("a pickup bar against none grades %+v", s)
	}
	g := ripGrid{lines: []int{0, 64}}
	if lag := g.lag([]ripNote{{start: 1}, {start: 17}, {start: 33}, {start: 49}}); lag != 0.25 {
		t.Errorf("lag %.2f steps, want 0.25", lag)
	}
	if _, ok := g.phase(70); ok {
		t.Error("a frame past the last beat has no phase")
	}
}

// startFrames is n frames of a recording whose bar lines fall every per beats of
// beat frames from frame line, before the start where negative, the heads marking
// the beats and lines that fall on its frames a frame either side; a kick and an
// A4 sound at frame at, and a kick and a C5 on every line heard past it
func startFrames(n, beat, per, line, at int) *RipFrames {
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, n), Chroma: make([][12]float64, n), BassChroma: make([][12]float64, n),
		Salience: make([]float32, n*RipPitches), Beat: slices.Repeat([]float64{0.01}, n), Downbeat: slices.Repeat([]float64{0.01}, n)}
	for d := range f.Onset {
		f.Onset[d] = make([]float64, n)
	}
	sound := func(t, midi int, kick bool) {
		if kick {
			f.Onset[InstrKick][t], f.Flux[t] = 1, 1
		}
		for k := t; k < min(t+15, n); k++ {
			f.Salience[k*RipPitches+midi-RipMinMIDI], f.Chroma[k][midi%12] = 1, 1
		}
	}
	sound(at, 69, true)
	for i, c := 0, line; c < n; i, c = i+1, c+beat {
		if c < 0 {
			continue
		}
		for k := max(c-1, 0); k <= c+1 && k < n; k++ {
			if f.Beat[k] = 0.98; i%per == 0 {
				f.Downbeat[k] = 0.98
			}
		}
		if f.Flux[c] = 1; c >= 20 && i%per == 0 {
			sound(c, 72, true)
		}
	}
	return f
}

// TestWhatIsHeardAtTheStartKeepsItsNearestStep: a kick and a note heard at
// frame 0 to 2, under a pickup line laid a frame or two before the start, in a
// recording begun part way through a bar, or after a first line at or after 0,
// lie on their nearest steps, stated at the start where those lie before it;
// every hit and note within half a step of where it was heard, and its MIDI file
// read back as written, under either decoder, offline and streamed.
func TestWhatIsHeardAtTheStartKeepsItsNearestStep(t *testing.T) {
	const beat, per, n = 40, 4, 3*40*4 + 30
	x := make([]float64, n*RipHop)
	for i := range x {
		x[i] = 0.3 * math.Sin(float64(i)*2*math.Pi*220/RipRate)
	}
	for _, c := range []struct{ line, at int }{{-1, 0}, {-1, 1}, {-2, 0}, {-2, 1}, {0, 2}, {-42, 0}, {-103, 0}} {
		kicks := []float64{float64(c.at) * RipFrameSec} // where startFrames sounds them
		for i, l := 0, c.line; l < n; i, l = i+1, l+beat {
			if l >= 20 && i%per == 0 {
				kicks = append(kicks, float64(l)*RipFrameSec)
			}
		}
		for _, margin := range eitherPath {
			for _, stream := range []bool{false, true} {
				p := DefaultRipParams()
				p.GridMargin = margin
				r, err := framesRip(Ripper{Params: p}, startFrames(n, beat, per, c.line, c.at), x, stream)
				if err != nil {
					t.Fatal(err)
				}
				name := fmt.Sprintf("the first line at frame %d, the first hit at %d, grid_margin %g, streamed %v", c.line, c.at, margin, stream)
				sub, half := r.Meter.Beat(), 30/float64(r.BPM)/StepsPerBeat
				sums := func(b, pos int) float64 { // a step's time before stepAt's floor
					i := b*r.Meter.Beats() + pos/sub
					return r.Beats[i] + (r.Beats[i+1]-r.Beats[i])/float64(sub)*float64(pos%sub)
				}
				var starts []float64 // the melody register's notes, where the transcript starts them
				for _, nt := range r.Notes {
					if !nt.Bass {
						starts = append(starts, nt.Start)
					}
				}
				for part, c := range []struct {
					of    func(*RipBar) []Step
					heard []float64
				}{{func(b *RipBar) []Step { return b.Drums[InstrKick] }, kicks}, {func(b *RipBar) []Step { return append(slices.Clone(b.Lines[0]), b.Lines[1]...) }, starts}} {
					heard := slices.DeleteFunc(slices.Clone(c.heard), func(at float64) bool { return at >= r.Beats[len(r.Beats)-1]-half })
					var stated []float64
					first, fb, fs := math.Inf(1), -1, Step{}
					for b := range r.Bars {
						for _, s := range c.of(&r.Bars[b]) {
							at, _ := r.stepAt(b, s.Pos)
							if stated = append(stated, at); at < first {
								first, fb, fs = at, b, s
							}
						}
					}
					slices.Sort(stated)
					near := len(stated) == len(heard) // the last bar's line holds none
					for i := 0; near && i < len(stated); i++ {
						near = math.Abs(stated[i]-heard[i]) <= half+1e-9
					}
					// the first heard lies on its nearest step, its time floored at 0
					nb, ns := 0, 0
					for b := range min(2, len(r.Bars)) {
						for pos := range r.Meter.Steps() {
							if math.Abs(sums(b, pos)-c.heard[0]) < math.Abs(sums(nb, ns)-c.heard[0]) {
								nb, ns = b, pos
							}
						}
					}
					if !near || fb != nb || fs.Pos != ns || first != max(sums(nb, ns), 0) {
						t.Errorf("%s: part %d stated at %v, heard at %v; its first on bar %d step %d at %.4fs, its nearest bar %d step %d at %.4fs", name, part, stated, heard, fb, fs.Pos, first, nb, ns, sums(nb, ns))
					}
				}
				var file bytes.Buffer
				hits := r.Hits()
				if err := WriteMIDI(&file, r.Notes, r.Lines, hits, r.BPM, r.Meter); err != nil {
					t.Errorf("%s: %v", name, err)
					continue
				}
				m, err := ReadMIDI(&file)
				if err != nil {
					t.Fatal(err)
				}
				tick := 0.5 / (float64(r.BPM) / 60 * midiDivision)
				same := len(m.Hits) == len(hits) && len(m.Notes) == len(r.Notes)
				for i := 0; same && i < len(hits); i++ {
					same = m.Hits[i].Drum == hits[i].Drum && math.Abs(m.Hits[i].Start-hits[i].Start) <= tick
				}
				for i := 0; same && i < len(r.Notes); i++ {
					same = m.Notes[i].MIDI == r.Notes[i].MIDI && math.Abs(m.Notes[i].Start-r.Notes[i].Start) <= tick
				}
				if !same {
					t.Errorf("%s: %d hits and %d notes written, %d and %d read back", name, len(hits), len(r.Notes), len(m.Hits), len(m.Notes))
				}
			}
		}
	}
}

// TestRipHearsNothingBeforeTheMusic: what a front end hears in the silence before
// the music goes, and the music starts at its soft opening, not at its loudest.
func TestRipHearsNothingBeforeTheMusic(t *testing.T) {
	x := make([]float64, 100*RipHop)
	for i := range x {
		if i >= 40*RipHop {
			x[i] = 0.01 * math.Sin(0.1*float64(i)) // a soft opening, 40 dB down
		}
		if i >= 60*RipHop {
			x[i] = math.Sin(0.1 * float64(i))
		}
	}
	start := musicStart(x)
	if start != 40 {
		t.Fatalf("the music starts at frame %d, want 40", start)
	}
	hits, bass, melody := heardFrom(start, [InstrClap][]ripHit{InstrKick: {{frame: 12}, {frame: 38}, {frame: 50}}},
		[]ripNote{{start: 20}, {start: 41}}, []ripNote{{start: 39}})
	if len(hits[InstrKick]) != 2 || hits[InstrKick][0].frame != 38 || len(bass) != 1 || bass[0].start != 41 || len(melody) != 1 {
		t.Errorf("kept hits %v, bass %v, melody %v", hits[InstrKick], bass, melody)
	}
}

// TestMendPickupGivesAPartialFirstBarItsBeat: a first bar that starts partway
// takes the beat of the bar most like it over the steps it holds, its false hits
// gone, when one lies within the threshold; a first bar from its downbeat keeps
// its own.
func TestMendPickupGivesAPartialFirstBarItsBeat(t *testing.T) {
	at := func(pos ...int) []Step {
		out := make([]Step, len(pos))
		for i, p := range pos {
			out[i] = Step{Pos: p, Vel: 1}
		}
		return out
	}
	var first, full RipBar
	first.Drums = [DrumCount][]Step{at(8), at(8, 12), at(6, 8, 10, 12, 14)}
	full.Drums = [DrumCount][]Step{at(0, 8), at(4, 12), at(0, 2, 4, 8, 10, 12, 14)}
	r := &Rip{Bars: []RipBar{first, full, full}}
	got := r.MendPickup(0.4).Bars[0].Drums
	if want := [DrumCount][]Step{at(8), at(12), at(8, 10, 12, 14)}; !reflect.DeepEqual(got, want) {
		t.Errorf("mended to %v, want %v", got, want)
	}
	if !reflect.DeepEqual(r.Bars[0], first) || r.MendPickup(0.2) != r {
		t.Error("the rip changed, or mended past the threshold")
	}
	r.Bars[0].Drums[InstrKick] = at(0, 8)
	if r.MendPickup(0.4) != r {
		t.Error("a first bar from its downbeat was mended")
	}
}

// kitRip registers stand-in drums and returns a rip of eight bars of a beat on
// them at 120 bpm, a kick on one and three, a snare on two and four, and eighth
// hats, half of them where no other drum lands
func kitRip(t *testing.T) *Rip {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	for _, d := range []*SoundDef{
		{Name: "kick", Duration: 0.4, Norm: 0.95, Layer: []Layer{
			{Source: Source{Kind: "sweep", Wave: "sine", Freq: 160, FreqEnd: 50, Curve: "exp"}, Chain: []Proc{{Kind: "decay", Tau: 0.12}}},
			{Gain: 0.3, Length: 0.02, Source: Source{Kind: "noise"}, Chain: []Proc{{Kind: "decay", Tau: 0.004}}}}},
		{Name: "snare", Duration: 0.3, Norm: 0.75, Layer: []Layer{
			{Gain: 0.6, Source: Source{Kind: "osc", Wave: "sine", Freq: 190}, Chain: []Proc{{Kind: "decay", Tau: 0.05}}},
			{Source: Source{Kind: "noise"}, Chain: []Proc{{Kind: "bp", Freq: 2500, Q: 0.4}, {Kind: "decay", Tau: 0.07}}}}},
		{Name: "hihat", Duration: 0.15, Norm: 0.55, Layer: []Layer{
			{Source: Source{Kind: "noise"}, Chain: []Proc{{Kind: "hp", Freq: 5000}, {Kind: "decay", Tau: 0.02}}}}},
	} {
		if _, err := RegisterSound(d); err != nil {
			t.Fatal(err)
		}
	}
	at := func(vel float64, pos ...int) []Step {
		out := make([]Step, len(pos))
		for i, p := range pos {
			out[i] = Step{Pos: p, Vel: vel}
		}
		return out
	}
	r := &Rip{BPM: 120, Bars: make([]RipBar, 8), Beats: make([]float64, 33)}
	for i := range r.Beats {
		r.Beats[i] = 0.5 + 0.5*float64(i)
	}
	for b := range r.Bars {
		r.Bars[b].Drums = [DrumCount][]Step{at(1, 0, 8), at(0.9, 4, 12), at(0.7, 0, 2, 4, 6, 8, 10, 12, 14)}
	}
	return r
}

// toneOfHits reads the tone of y, a render of the rip's hits at AudioSampleRate,
// at the hits placed early seconds before they sound
func toneOfHits(r *Rip, y []float64, early float64) [InstrClap]RipTone {
	var at [InstrClap][]float64
	for _, h := range r.Hits() {
		at[h.Drum] = append(at[h.Drum], h.Start-early)
	}
	x := resample(y, AudioSampleRate, RipRate)
	return drumTones(x, y, AudioSampleRate, hitStarts(x, at))
}

// TestToneReadsBackAnEQ: a kit's hits rendered through a known curve, the eq a
// matched drum plays through, read back as that curve by the tone a rip reads at
// hits a front end placed three frames early, within 2 dB in each band a drum
// fills, within 15 dB of its strongest; a weaker band reads the window's leakage.
func TestToneReadsBackAnEQ(t *testing.T) {
	r := kitRip(t)
	var drums [InstrClap]*SoundDef
	for d := range drums {
		drums[d] = SoundDefByName(drumSoundNames[d])
	}
	for b := range r.Bars { // a drum a beat, each alone
		r.Bars[b].Drums = [DrumCount][]Step{}
		for beat := range 4 {
			d := (4*b + beat) % 3
			r.Bars[b].Drums[d] = append(r.Bars[b].Drums[d], Step{Pos: 4 * beat, Vel: 1})
		}
	}
	plain := beat(r.Hits(), drums)
	curve := make([]Band, ToneBands)
	for b := range curve {
		curve[b] = Band{Freq: toneCenter(b), DB: 6 * math.Sin(float64(b)/2)}
	}
	eqd := slices.Clone(plain)
	equalize(eqd, curve)
	own, got := toneOfHits(r, plain, 0), toneOfHits(r, eqd, 3*RipFrameSec)
	for d := range own {
		if own[d].Hits == 0 || got[d].Hits != own[d].Hits {
			t.Fatalf("%s read over %d and %d hits", drumSoundNames[d], own[d].Hits, got[d].Hits)
		}
		loudest := slices.Max(own[d].Bands[:])
		for b, c := range curve {
			if read := got[d].Bands[b] - own[d].Bands[b]; own[d].Bands[b] >= loudest-15 && math.Abs(read-c.DB) > 2 {
				t.Errorf("%s at %.0f Hz reads %+.1f dB through %+.1f", drumSoundNames[d], c.Freq, read, c.DB)
			}
		}
	}
}

// kitRecording is the rip's hits played on drums with the snare 6 dB up and the
// hats 12 dB down, as a recording's stand
func kitRecording(r *Rip, drums [InstrClap]*SoundDef) (rec []float64) {
	for d, gain := range [InstrClap]float64{1, 2, 0.25} {
		var one [InstrClap]*SoundDef
		one[d] = drums[d]
		y := beat(r.Hits(), one)
		rec = append(rec, make([]float64, max(len(y)-len(rec), 0))...)
		for i, v := range y {
			rec[i] += gain * v
		}
	}
	return rec
}

// TestKitStandsAsTheRecordingsDrums: a rip's kit is the registered drums each with
// an eq, under the names its song plays them by and through a sound document, at
// the recording's balance against the kick within the bounds.
func TestKitStandsAsTheRecordingsDrums(t *testing.T) {
	r := kitRip(t)
	var drums [InstrClap]*SoundDef
	for d := range drums {
		drums[d] = SoundDefByName(drumSoundNames[d])
	}
	r.Tone = toneOfHits(r, kitRecording(r, drums), 0)
	kit := r.Kit("x")
	if len(kit) != 3 || kit[0].Name != "x_kick" || kit[1].Name != "x_snare" || kit[2].Name != "x_hihat" {
		t.Fatalf("kit %v", kit)
	}
	var matched [InstrClap]*SoundDef
	for d, s := range kit {
		if last := s.Chain[len(s.Chain)-1]; last.Kind != "eq" || len(last.Bands) != ToneBands {
			t.Errorf("%s ends its chain with %+v", s.Name, last)
		}
		matched[d] = s
	}
	lv := toneOfHits(r, beat(r.Hits(), matched), 0)
	for d := InstrSnare; d < InstrClap; d++ {
		want := min(max(r.Tone[d].Level-r.Tone[InstrKick].Level, kitMatch[d].lo), kitMatch[d].hi)
		if got := lv[d].Level - lv[InstrKick].Level; math.Abs(got-want) > 0.5 {
			t.Errorf("%s stands %+.1f dB against the kick, the recording %+.1f", drumSoundNames[d], got, want)
		}
	}
	data, err := MarshalSounds(kit)
	if err != nil {
		t.Fatal(err)
	}
	back, err := LoadSoundsTOML(data)
	if err != nil || !reflect.DeepEqual(back.Sound, kit) {
		t.Errorf("the kit's document came back as %v", err)
	}
	_, song := r.Song("x", [RipParts][]int{r.Cluster(RipBeat, 0.4)})
	if want := map[string]string{"kick": "x_kick", "snare": "x_snare", "hihat": "x_hihat"}; !reflect.DeepEqual(song.Kit, want) || ValidateSong(song) != nil {
		t.Errorf("the song plays the kit %v", song.Kit)
	}
}

// TestAKitsLoudestSoundSitsAtANormOfOne: a snare too short to stand against the
// kick as the recording's does under a norm of one is the kit's loudest, at a
// norm of exactly one with the kick brought down beside it, and the kit's
// document loads: lowered by its own level in dB it lands a rounding off one
func TestAKitsLoudestSoundSitsAtANormOfOne(t *testing.T) {
	r := kitRip(t)
	short := SoundDefByName("snare").Clone()
	short.Layer[0].Chain[0].Tau, short.Layer[1].Chain[1].Tau = 0.015, 0.015
	if _, err := RegisterSound(short); err != nil {
		t.Fatal(err)
	}
	var drums [InstrClap]*SoundDef
	for d := range drums {
		drums[d] = SoundDefByName(drumSoundNames[d])
	}
	r.Tone = toneOfHits(r, kitRecording(r, drums), 0)
	kit := r.Kit("x")
	if len(kit) != 3 || kit[InstrSnare].Norm != 1 || kit[InstrKick].Norm >= drums[InstrKick].Norm {
		t.Fatalf("the kit's norms %v, want the snare at 1 and the kick under its own %v", []float64{kit[0].Norm, kit[1].Norm, kit[2].Norm}, drums[InstrKick].Norm)
	}
	if data, err := MarshalSounds(kit); err != nil {
		t.Fatal(err)
	} else if _, err := LoadSoundsTOML(data); err != nil {
		t.Errorf("the kit's document: %v", err)
	}
}

// TestFidelityHearsTheDifference: a render heard beside itself is wholly alike;
// the same bars with every melody note a semitone sharp are less alike in pitch
// while their onsets still are; a sound on a rip's beats reads as one on a grid;
// a sound needs one or the other; a Ripper of zero parameters rips with the
// defaults.
func TestFidelityHearsTheDifference(t *testing.T) {
	const bpm, bars = 140, 4
	ae, slots := startLoopEngine(t)
	same, err := ae.RenderMusic(slots, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	sharp, err := ae.DefinePattern(&Pattern{Name: "tune_sharp", Steps: 16, Tracks: []Track{{Instr: InstrLead, Events: []Step{
		{Pos: 0, Vel: 0.9, Deg: 0, Oct: 2, Acc: 1, Dur: 2}, {Pos: 2, Vel: 0.8, Deg: 1, Oct: 2, Acc: 1, Dur: 2}, {Pos: 4, Vel: 0.8, Deg: 2, Oct: 2, Acc: 1, Dur: 2}, {Pos: 6, Vel: 0.8, Deg: 3, Oct: 2, Acc: 1, Dur: 2},
		{Pos: 8, Vel: 0.9, Deg: 4, Oct: 2, Acc: 1, Dur: 2}, {Pos: 10, Vel: 0.8, Deg: 5, Oct: 2, Acc: 1, Dur: 2}, {Pos: 12, Vel: 0.8, Deg: 6, Oct: 2, Acc: 1, Dur: 2}, {Pos: 14, Vel: 0.9, Deg: 0, Oct: 3, Acc: 1, Dur: 2}}}}})
	if err != nil {
		t.Fatal(err)
	}
	moved := slots
	moved[1] = sharp
	other, err := ae.RenderMusic(moved, bpm, Meter{}, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	plainOnly(t)
	rp := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}
	a, err := rp.Sound(same, AudioSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := rp.Sound(other, AudioSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	self, diff := Fidelity(a, a), Fidelity(b, a)
	t.Logf("itself %+v; a semitone sharp %+v", self, diff)
	if self.Total < 0.99 || diff.Pitch > self.Pitch-0.1 || diff.Onset < 0.8 {
		t.Errorf("itself %+v, a semitone sharp %+v", self, diff)
	}
	r, err := rp.Samples(same, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness()}.Sound(same, AudioSampleRate, r.Beats)
	if err != nil {
		t.Fatal(err)
	}
	if f := Fidelity(c, a); f.Total < 0.99 {
		t.Errorf("on the rip's beats %+v", f)
	}
	if _, err := (Ripper{FrontEnd: RipTestHarness()}).Sound(same, AudioSampleRate, nil); err == nil {
		t.Error("a sound with neither beats nor a grid was heard")
	}
	if z, err := (Ripper{FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: bpm}}).Samples(same, AudioSampleRate); err != nil || len(z.Bars) != bars || len(z.Notes) == 0 {
		t.Errorf("zero parameters: %v, %d bars", err, len(z.Bars))
	}
}

// TestABarPlaysInTheMeterAndTempoItNames: a song's bar that names 2/8 renders
// a quarter of a 4/4 bar and one naming 60bpm half as long again as at 120,
// the words holding until another bar names, and they survive its MIDI file
// TestARenderedBarStartsOnItsHead: a bar's first step sounds where its head
// puts it, after a slower and a faster bar alike
func TestARenderedBarStartsOnItsHead(t *testing.T) {
	ae, _ := startLoopEngine(t)
	id, err := ae.DefinePattern(&Pattern{Name: "tick", Steps: 16, Tracks: []Track{{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}}}}})
	if err != nil {
		t.Fatal(err)
	}
	heads := []BarHead{{Meter: Meter{}, BPM: 120}, {Meter: Meter{}, BPM: 60}, {Meter: Meter{}, BPM: 60}, {Meter: Meter{}, BPM: 180}, {Meter: Meter{}, BPM: 90}}
	timeline := make([][MusicSlots]PatternID, len(heads))
	for b := range timeline {
		timeline[b] = [MusicSlots]PatternID{id, PatternSilence, PatternSilence, PatternSilence}
	}
	buf, err := ae.RenderBars(timeline, heads, DefaultRootNote, ScaleMajor, nil, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	at := 0
	for b, h := range heads {
		n := SamplesPerBar(h.BPM, h.Meter)
		first := -1
		for i := at; i < at+n; i++ {
			if math.Abs(buf[i]) > 0.05 {
				first = i
				break
			}
		}
		if first < 0 || first-at > AudioSampleRate/100 {
			t.Errorf("bar %d at %d bpm: its kick sounds %d samples after its line", b, h.BPM, first-at)
		}
		at += n
	}
}

// TestASongKeepsItsTime: five minutes at a tempo whose step is no whole number
// of samples, steady and with a tempo a beat, end within a sample of their exact
// time, and the last bar's kick sounds as long after its line as the first's
func TestASongKeepsItsTime(t *testing.T) {
	ae, _ := startLoopEngine(t)
	id, err := ae.DefinePattern(&Pattern{Name: "tick", Steps: 16, Tracks: []Track{{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, beats := range [][]int{nil, {97, 101, 103, 98}} {
		heads := slices.Repeat([]BarHead{{BPM: 97, Beats: beats}}, 5*97/BeatsPerBar+1)
		var exact, line float64 // samples: the song's end, and its last bar's line
		for _, h := range heads {
			line = exact
			for b := range BeatsPerBar {
				exact += AudioSampleRate * 60 / float64(h.Tempo(b))
			}
		}
		timeline := slices.Repeat([][MusicSlots]PatternID{{id, PatternSilence, PatternSilence, PatternSilence}}, len(heads))
		buf, err := ae.RenderBars(timeline, heads, DefaultRootNote, ScaleMajor, nil, 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		sounds := func(from int) int {
			return from + slices.IndexFunc(buf[from:], func(v float64) bool { return math.Abs(v) > 0.05 })
		}
		last := sounds(int(line)-AudioSampleRate/10) - sounds(0)
		if math.Abs(float64(len(buf))-exact) > 1 || math.Abs(float64(last)-line) > 1 {
			t.Errorf("beats %v: ends %.1f samples off its time, its last bar's kick %.1f", beats, float64(len(buf))-exact, float64(last)-line)
		}
	}
}

// TestALateStepSoundsWhereItsEventSays: hats late by shares of a step, in bars
// whose tempo drifts a beat at a time and in a bar of 7/8, read from a document's
// late and written back to one, each sound on the sample ExpectedEvents gives,
// and the render ends where BeatStarts' last beat does
func TestALateStepSoundsWhereItsEventSays(t *testing.T) {
	ae, _ := startLoopEngine(t)
	doc := `
[[pattern]]
name = "even"
steps = 16
[[pattern.track]]
instr = "hihat"
event = [{ pos = 0, vel = 1 }, { pos = 9, vel = 1, late = 0.5 }]
[[pattern]]
name = "behind"
steps = 16
[[pattern.track]]
instr = "hihat"
event = [{ pos = 5, vel = 1, late = 0.25 }, { pos = 14, vel = 1, late = 0.75 }]
[[pattern]]
name = "seven"
steps = 14
meter = "7/8"
[[pattern.track]]
instr = "hihat"
event = [{ pos = 3, vel = 1, late = 0.5 }, { pos = 12, vel = 1, late = 0.1 }]
[[pattern]]
name = "three"
steps = 12
meter = "3/4"
[[pattern.track]]
instr = "hihat"
event = [{ pos = 0, vel = 1 }, { pos = 7, vel = 1, late = 0.9 }]
`
	pats, err := LoadPatternsTOML([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	data, err := MarshalPatterns(pats)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := LoadPatternsTOML(data); err != nil || !reflect.DeepEqual(back, pats) {
		t.Fatalf("written and read again: %v\n%s", err, data)
	}
	heads := []BarHead{
		{BPM: 120},
		{BPM: 120, Beats: []int{120, 126, 131, 128}},
		{Meter: Meter{7, 8}, BPM: 110, Beats: []int{110, 104, 98, 101, 107, 113, 116}},
		{Meter: Meter{3, 4}, BPM: 96},
	}
	timeline := make([][MusicSlots]PatternID, len(pats))
	for b, p := range pats {
		id, err := ae.DefinePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		timeline[b][0] = id
	}
	buf, err := ae.RenderBars(timeline, heads, DefaultRootNote, ScaleMajor, nil, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if starts := BeatStarts(heads); len(buf) != starts[len(starts)-1] {
		t.Fatalf("%d samples rendered, the beats end at %d", len(buf), starts[len(starts)-1])
	}
	var onsets []int // a sample sounding after 10 ms of silence
	for i, v := range buf {
		if v != 0 && slices.IndexFunc(buf[max(i-441, 0):i], func(x float64) bool { return x != 0 }) < 0 {
			onsets = append(onsets, i)
		}
	}
	evs := ExpectedEvents(timeline, heads, DefaultRootNote, ScaleMajor, nil)
	if len(onsets) != len(evs) {
		t.Fatalf("%d onsets for %d events", len(onsets), len(evs))
	}
	for i, e := range evs {
		if d := onsets[i] - e.At; d < 0 || d > 1 {
			t.Errorf("bar %d step %d: sounds at %d, its event says %d", e.Bar, e.Step, onsets[i], e.At)
		}
	}
}

func TestABarPlaysInTheMeterAndTempoItNames(t *testing.T) {
	ae, _ := startLoopEngine(t)
	bass := &PatternDef{Name: "wbass", Steps: 16, Role: "bass", Track: []TrackDef{{Instr: "bass", Event: []StepDef{{Pos: 0, Vel: 1, Dur: 4}, {Pos: 8, Vel: 0.8, Deg: 4, Dur: 4}}}}}
	if p, err := bass.Pattern(); err != nil {
		t.Fatal(err)
	} else if _, err := ae.DefinePattern(p); err != nil {
		t.Fatal(err)
	}
	d := &SongDef{Name: "words", BPM: 120, Root: DefaultRootNote, Scale: "phrygian", Bars: [][]string{
		{"", "", "", bass.Name}, {"2/8", "", "", "", bass.Name}, {"4/4", "60bpm", "", "", "", bass.Name}, {"", "", "", bass.Name}}}
	if err := ValidateSong(d); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSong(&SongDef{Name: "x", BPM: 120, Scale: "major", Bars: [][]string{{"999bpm", bass.Name}}}); err == nil {
		t.Error("a tempo out of range validates")
	}
	tl, err := d.Timeline(PatternIDByName)
	if err != nil {
		t.Fatal(err)
	}
	buf, err := ae.RenderBars(tl, d.Heads(), d.Root, d.ScaleID(), nil, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := SamplesPerBar(120, Meter{}) + SamplesPerBar(120, Meter{2, 8}) + 2*SamplesPerBar(60, Meter{})
	if len(buf) != want {
		t.Errorf("rendered %d samples, want %d", len(buf), want)
	}
	var file bytes.Buffer
	if err := WriteSongMIDI(&file, d, lookup(bass)); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMIDI(bytes.NewReader(file.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	_, back, _ := m.Song("back")
	var words []string
	for _, bar := range back.Bars {
		words = append(words, strings.Join(bar[:len(bar)-MusicSlots], " "))
	}
	if back.BPM != 120 || !slices.Equal(words, []string{"", "2/8", "4/4 60bpm", ""}) {
		t.Errorf("read back at %d bpm with bar words %q", back.BPM, words)
	}
}

// paced is a rip at bpm whose bars of 4/4 last secs, each beat on the frame it falls
// nearest, and pacedSong its song with the tempo each bar names, "" for none
func paced(bpm int, secs ...float64) *Rip {
	r, at := &Rip{BPM: bpm, Root: DefaultRootNote, Scale: ScaleMajor, Bars: make([]RipBar, len(secs)), Beats: []float64{0}}, 0.0
	for _, s := range secs {
		for j := range BeatsPerBar {
			r.Beats = append(r.Beats, math.Round((at+s*float64(j+1)/BeatsPerBar)/RipFrameSec)*RipFrameSec)
		}
		at += s
	}
	return r
}

func pacedSong(r *Rip) (song *SongDef, words []string) {
	_, song = r.Song("paced", [RipParts][]int{})
	for _, bar := range song.Bars {
		words = append(words, strings.Join(bar[:len(bar)-MusicSlots], " "))
	}
	return song, words
}

// TestARipsSongNamesTheTempoWhereItsBarsMove: a rip whose bars slow by a
// tenth names the slowed bar's tempo and the recovered one's, and none for a
// bar within three per cent
func TestARipsSongNamesTheTempoWhereItsBarsMove(t *testing.T) {
	if _, words := pacedSong(paced(120, 2, 2.02, 2.2, 2)); !slices.Equal(words, []string{"", "", "109bpm", "120bpm"}) {
		t.Errorf("bar words %q", words)
	}
}

// TestARipsSongHoldsATempoPastTheRangeAtItsBound: a bar of the recording slower than
// the sequencer plays takes MinBPM in the rip's song and one faster MaxBPM, neither
// the tempo last named, which lies farther off
func TestARipsSongHoldsATempoPastTheRangeAtItsBound(t *testing.T) {
	for _, c := range []struct {
		bpm, past int
		want      string
	}{{44, 36, "40bpm"}, {190, 230, "200bpm"}} {
		if _, words := pacedSong(paced(c.bpm, 240/float64(c.bpm), 240/float64(c.past))); !slices.Equal(words, []string{"", c.want}) {
			t.Errorf("a bar at %d after one at %d: bar words %q, want the second's %s", c.past, c.bpm, words, c.want)
		}
	}
}

// TestARipsSongKeepsTheRecordingsTime: each bar at the time its tempo says, a rip's
// song holds every bar line within twice ripSongStray of the recording's. Between two
// whole tempos it takes the one on either side by turns, some bars each, at a whole
// one no bar names any, and where the tempo moves under ripSongTempo a bar names what
// its line needs.
func TestARipsSongKeepsTheRecordingsTime(t *testing.T) {
	const bars = 80
	for _, c := range []struct {
		what  string
		tempo func(bar float64) float64
		turns []string // the tempos named by turns, any where nil
		most  int      // bars that name one
	}{
		{"between two whole tempos", func(float64) float64 { return 137.2 }, []string{"138bpm", "137bpm"}, bars / 8},
		{"at a whole tempo", func(float64) float64 { return 137 }, nil, 0},
		{"where the tempo moves", func(bar float64) float64 { return 120 + 3*math.Sin(bar/3) }, nil, bars},
	} {
		var secs []float64
		for b := range bars {
			secs = append(secs, 240/c.tempo(float64(b)))
		}
		r := paced(int(math.Round(c.tempo(0))), secs...)
		song, words := pacedSong(r)
		words = slices.DeleteFunc(words, func(w string) bool { return w == "" })
		if len(words) > c.most || c.turns != nil && len(words) < 2 {
			t.Errorf("%s: %d bars of %d name a tempo, want %d at most: %v", c.what, len(words), bars, c.most, words)
		}
		for i, w := range words {
			if c.turns != nil && w != c.turns[i%len(c.turns)] {
				t.Errorf("%s: the tempos named are %v, want %v by turns", c.what, words, c.turns)
				break
			}
		}
		line, worst := 0.0, 0.0
		for b, h := range song.Heads() {
			line += 240 / float64(h.BPM)
			worst = math.Max(worst, math.Abs(line-r.Beats[(b+1)*BeatsPerBar]))
		}
		if worst > 2*ripSongStray {
			t.Errorf("%s: a bar line %.0f ms off the recording's", c.what, 1000*worst)
		}
	}
}

// TestABarIsNamedByItsBeats: a bar of eight tracked beats is 4/4 at half the
// tempo and of six 3/4, of two beats 4/4 at double where that fits, of nine
// tracked triplets at a fast tempo 3/4 at two thirds; a bar of three beats with
// no drum part and no note on a sixteenth is 3/8 at half the tempo, a 6/8 so
// too, with a drum part or a sixteenth as read; four beats
// keep their quarter
func TestABarIsNamedByItsBeats(t *testing.T) {
	for _, c := range []struct {
		m                 Meter
		tempo             float64
		k                 int
		drums, sixteenths bool
		want              Meter
		wantTempo         float64
		heard             bool
	}{
		{Meter{4, 2}, 140, 2, true, true, Meter{}, 70, false},
		{Meter{3, 2}, 130, 2, false, false, Meter{3, 4}, 65, false},
		{Meter{2, 4}, 90, 1, true, false, Meter{}, 180, false},
		{Meter{2, 4}, 120, 1, true, false, Meter{2, 4}, 120, false},
		{Meter{9, 8}, 180, 1, true, false, Meter{3, 4}, 120, false},
		{Meter{3, 4}, 147, 2, false, false, Meter{3, 8}, 73.5, false},
		{Meter{3, 4}, 147, 2, true, false, Meter{3, 4}, 147, false},
		{Meter{3, 4}, 147, 2, false, true, Meter{3, 4}, 147, false},
		{Meter{}, 147, 2, false, false, Meter{}, 147, false},
		{Meter{6, 8}, 150, 3, false, false, Meter{3, 8}, 75, false},
		{Meter{6, 8}, 150, 3, true, false, Meter{6, 8}, 150, false},
		// beats that were heard keep their count: six stay 6/8, two stay 2/4, and
		// a drumless three with no sixteenth stays 3/4, the head marking its quarters
		{Meter{6, 8}, 150, 3, false, false, Meter{6, 8}, 150, true},
		{Meter{6, 8}, 180, 1, true, false, Meter{6, 8}, 180, true},
		{Meter{2, 4}, 90, 1, true, false, Meter{2, 4}, 90, true},
		{Meter{3, 4}, 147, 1, false, false, Meter{3, 4}, 147, true},
		{Meter{3, 4}, 147, 1, true, false, Meter{3, 4}, 147, true},
	} {
		if m, tempo := name(c.m, c.tempo, c.k, c.drums, c.sixteenths, c.heard); m != c.want || tempo != c.wantTempo {
			t.Errorf("%s at %.0f, %d a beat, drums %v sixteenths %v heard %v: named %s at %.1f, want %s at %.1f", c.m, c.tempo, c.k, c.drums, c.sixteenths, c.heard, m, tempo, c.want, c.wantTempo)
		}
	}
}

// TestRipHearsThreeEight: a piece in 3/8 whose melody runs in sixteenths over
// a bass note on each bar, no drums, rips in 3/8 at its own tempo, the bar
// lines on the render's
func TestRipHearsThreeEight(t *testing.T) {
	ae, _ := startLoopEngine(t)
	define := func(p *Pattern) PatternID {
		id, err := ae.DefinePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	three := Meter{3, 8}
	tune := []Step{{Pos: 0, Vel: 0.9, Oct: 2, Dur: 1}, {Pos: 1, Vel: 0.7, Deg: 1, Oct: 2, Dur: 1}, {Pos: 2, Vel: 0.8, Deg: 2, Oct: 2, Dur: 1}, {Pos: 3, Vel: 0.7, Deg: 4, Oct: 2, Dur: 1}, {Pos: 4, Vel: 0.8, Deg: 3, Oct: 2, Dur: 1}, {Pos: 5, Vel: 0.7, Deg: 1, Oct: 2, Dur: 1}}
	slots := [MusicSlots]PatternID{PatternSilence,
		define(&Pattern{Name: "run", Steps: 6, Meter: three, Tracks: []Track{{Instr: InstrLead, Events: tune}}}),
		PatternSilence,
		define(&Pattern{Name: "run_low", Steps: 12, Meter: three, Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.9, Dur: 3}, {Pos: 6, Vel: 0.9, Deg: 4, Dur: 3}}}}}),
	}
	const bpm, bars = 75, 24
	buf, err := ae.RenderMusic(slots, bpm, three, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	plainOnly(t)
	r, err := harnessRip(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	score := CompareRips(r, ExpectedRip(slots, bpm, three, bars, DefaultRootNote, ScalePhrygian, nil))
	if r.Meter != three || r.BPM < bpm-2 || r.BPM > bpm+2 || score.Bars < 0.85 {
		t.Errorf("ripped %s at %d bpm, %d bar(s), score %+v", r.Meter, r.BPM, len(r.Bars), score)
	}
}

// TestRipFollowsABarThatSlows: a waltz rendered with two bars a fifth slower
// in its middle keeps its bar lines on the render's through them, within a
// step, and its song names the slowed bars' tempo
func TestRipFollowsABarThatSlows(t *testing.T) {
	ae, _ := startLoopEngine(t)
	define := func(p *Pattern) PatternID {
		id, err := ae.DefinePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	three := Meter{3, 4}
	slots := [MusicSlots]PatternID{
		define(&Pattern{Name: "slow", Steps: 12, Meter: three, Tracks: []Track{
			{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}}}, {Instr: InstrSnare, Events: []Step{{Pos: 4, Vel: 0.8}, {Pos: 8, Vel: 0.8}}}, {Instr: InstrHihat, Events: []Step{{Pos: 2, Vel: 0.5}, {Pos: 6, Vel: 0.5}, {Pos: 10, Vel: 0.5}}}}}),
		define(&Pattern{Name: "slow_tune", Steps: 12, Meter: three, Tracks: []Track{{Instr: InstrLead, Events: []Step{
			{Pos: 0, Vel: 0.9, Oct: 2, Dur: 4}, {Pos: 4, Vel: 0.8, Deg: 2, Oct: 2, Dur: 2}, {Pos: 6, Vel: 0.8, Deg: 4, Oct: 2, Dur: 2}, {Pos: 8, Vel: 0.8, Deg: 3, Oct: 2, Dur: 4}}}}}),
		PatternSilence,
		define(&Pattern{Name: "slow_low", Steps: 12, Meter: three, Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.9, Dur: 8}}}}}),
	}
	const bars = 20
	timeline := make([][MusicSlots]PatternID, bars)
	heads := make([]BarHead, bars)
	for b := range timeline {
		timeline[b], heads[b] = slots, BarHead{Meter: three, BPM: 130}
		if b == 9 || b == 10 {
			heads[b].BPM = 104
		}
	}
	buf, err := ae.RenderBars(timeline, heads, DefaultRootNote, ScalePhrygian, nil, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	plainOnly(t)
	r, err := harnessRip(buf, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	lines := []float64{0}
	for _, h := range heads {
		lines = append(lines, lines[len(lines)-1]+float64(SamplesPerBar(h.BPM, h.Meter))/AudioSampleRate)
	}
	off := 0
	for b := range r.Bars {
		at := r.Beats[b*r.Meter.Beats()]
		i, _ := slices.BinarySearch(lines, at)
		near := math.Inf(1)
		for _, k := range []int{i - 1, i} {
			if k >= 0 && k < len(lines) {
				near = math.Min(near, math.Abs(at-lines[k]))
			}
		}
		if near > 60.0/130/StepsPerBeat {
			off++
		}
	}
	if r.Meter != three || off > 1 {
		t.Errorf("ripped %s, %d of %d bar lines more than a step off the render's", r.Meter, off, len(r.Bars))
	}
	pats, song := r.Song("slow", [RipParts][]int{nil, nil, slices.Repeat([]int{0}, len(r.Bars))})
	for _, d := range pats {
		if p, err := d.Pattern(); err != nil {
			t.Fatal(err)
		} else {
			define(p)
		}
	}
	named := 0
	for _, bar := range song.Bars {
		if strings.HasSuffix(bar[0], "bpm") {
			named++
		}
	}
	if named < 2 {
		t.Errorf("the song names a tempo on %d bar(s), want the slowed bars' and the recovered one's", named)
	}
	// the song's render, read on the grid its bars' tempos lay (RipGrid.Beats),
	// shares the rip's bar lines
	tl2, err := song.Timeline(PatternIDByName)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ae.RenderBars(tl2, song.Heads(), song.Root, song.ScaleID(), nil, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Ripper{Params: DefaultRipParams(), FrontEnd: RipTestHarness(), Grid: &RipGrid{BPM: song.BPM, Beats: song.BeatSeconds()}, Meter: &three}.Samples(again, AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	if sc := CompareRips(back, r); back.Meter != three || sc.Bars < 0.9 {
		t.Errorf("the song read on its own beats: %s, score %+v", back.Meter, sc)
	}
}

// A bar line in a recording's first beats hears the change from the silence
// before it, as a line later hears the change from the four beats before.
func TestABarLineAtTheStartHearsTheSilenceBeforeIt(t *testing.T) {
	const n, span = 400, 100
	c := &ripLineCues{kick: make([]float64, n), snare: make([]float64, n), bass: make([]float64, n), bassChroma: make([][12]float64, n+1), chroma: make([][12]float64, n+1), beat: make([]float64, n), p: DefaultRipParams()}
	for f := range n { // one chord from the first frame
		for pc := range c.chroma[f] {
			c.bassChroma[f+1][pc] = c.bassChroma[f][pc]
			c.chroma[f+1][pc] = c.chroma[f][pc]
		}
		c.chroma[f+1][0] += 1
		c.chroma[f+1][4] += 1
	}
	o := make([]float64, n)
	_, start, _ := c.bar(o, Meter{}, 0, 0, span, span)
	_, later, _ := c.bar(o, Meter{}, span, span, span, span)
	if math.Abs(start-later-1) > 1e-9 {
		t.Fatalf("a line at the start scores %.3f and one after four beats of the same chord %.3f, want the start a whole chroma change over the other", start, later)
	}
}

// TestTempoReadsNoLagFasterThan240BPM: three notes twenty frames apart on every
// beat of a slow pulse repeat most at their own spacing, 258 bpm, which folds to
// 129; the search starts at 240, and reads the pulse's half, 70, as 140. Onsets
// 199 frames apart, past the slowest lag, read a tempo in the tracker's range,
// where a search from lag 0 took that lag and its fold never returned.
func TestTempoReadsNoLagFasterThan240BPM(t *testing.T) {
	const figure, pulse = 20, 148
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, 30*pulse)}
	for at := 0; at+2*figure < f.frames(); at += pulse {
		f.Flux[at], f.Flux[at+figure], f.Flux[at+2*figure] = 1, 1, 1
	}
	if bpm, _ := f.tempo(DefaultRipParams()); math.Abs(bpm-140) > 2 {
		t.Errorf("tempo %.1f, want 140, the pulse's half doubled", bpm)
	}
	sparse := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, 30*199)}
	for at := 0; at < sparse.frames(); at += 199 {
		sparse.Flux[at] = 1
	}
	if bpm, _ := sparse.tempo(DefaultRipParams()); bpm < ripTempoMin || bpm > ripTempoMax {
		t.Errorf("onsets 199 frames apart: tempo %.1f, outside %d..%d", bpm, ripTempoMin, ripTempoMax)
	}
}

// TestTempoAtTheSearchsBoundIsReadBetweenItsNeighbors: pairs of onsets 21.2
// frames apart, the only repetition within the search, peak at its first lag,
// 21, and are read between it and the lags either side, at the pair's own
// tempo folded, 121.9, not lag 21's 123.0
func TestTempoAtTheSearchsBoundIsReadBetweenItsNeighbors(t *testing.T) {
	const pair, every = 21.2, 151.0
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, 3000)}
	at := func(x float64) { // an onset between two frames, shared by them
		i := int(x)
		f.Flux[i], f.Flux[i+1] = f.Flux[i]+float64(i+1)-x, f.Flux[i+1]+x-float64(i)
	}
	for k := 0; float64(k)*every+pair+1 < 3000; k++ {
		at(float64(k)*every + 0.3)
		at(float64(k)*every + 0.3 + pair)
	}
	if bpm, _ := f.tempo(DefaultRipParams()); math.Abs(bpm-60/(pair*f.Hop)/2) > 0.5 {
		t.Errorf("tempo %.2f, want the pair's %.2f folded", bpm, 60/(pair*f.Hop)/2)
	}
}

// headFrames is n frames with an onset every on frames and heads that mark a
// beat every beat frames from first and a bar line on every per-th of them from
// the line-th, a mark a frame either side as the trainer's target is
func headFrames(n, on, beat, first, per, line int) *RipFrames {
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, n), Chroma: make([][12]float64, n), BassChroma: make([][12]float64, n),
		Beat: make([]float64, n), Downbeat: make([]float64, n)}
	for t := range n {
		f.Beat[t], f.Downbeat[t] = 0.01, 0.01
		if t%on == 0 {
			f.Flux[t] = 1
		}
	}
	for i, t := 0, first; t < n; i, t = i+1, t+beat {
		for k := max(t-1, 0); k <= t+1 && k < n; k++ {
			if f.Beat[k] = 0.98; i%per == line {
				f.Downbeat[k] = 0.98
			}
		}
	}
	return f
}

// eitherPath is the grid margins that give the tracked path's grid alone and
// the joint path's wherever it gives one
var eitherPath = []float64{ripGridAlone, -2}

// every reports whether each frame of at lies within a frame of first plus a
// whole number of step
func every(at []int, first, step int) bool {
	for _, t := range at {
		if d := ((t-first)%step + step) % step; d > 1 && d < step-1 {
			return false
		}
	}
	return len(at) > 0
}

// TestTheTempoAndTheBeatsAreTheBeatHeads: onsets every twenty frames repeat most
// at forty, 129 bpm; a beat head marking every sixty sets the tempo at 86 and
// the beats on its marks, and the pulses are those beats cut in the three the
// onsets hold to a beat
func TestTheTempoAndTheBeatsAreTheBeatHeads(t *testing.T) {
	f := headFrames(3000, 20, 60, 20, 4, 0)
	bpm, tr := Ripper{}.track(f, DefaultRipParams())
	if math.Abs(bpm-60/(60*f.Hop)) > 1 || tr.k != 3 || !every(tr.pulses, 20, 20) {
		t.Fatalf("tracked %.1f bpm, %d pulses a beat, pulses %v: want 86.1, 3, every 20 frames", bpm, tr.k, tr.pulses[:min(len(tr.pulses), 8)])
	}
	if beats := tr.beats(); !every(beats, 20, 60) || len(beats) < 48 {
		t.Errorf("%d beats %v, want the head's, every 60 frames from 20", len(beats), beats[:min(len(beats), 8)])
	}
}

// heardLoop is a loop the engine renders in meter m, at RipRate, and its frames
// through the analysis with heads written by hand: at(i) the beat and downbeat
// heads' marks on the i-th of beats a minute, a frame either side as the
// trainer's target is, over 0.01 elsewhere
func heardLoop(t *testing.T, ae *AudioEngine, slots [MusicSlots]PatternID, m Meter, bpm, beats, bars int, at func(i int) (beat, down float64)) ([]float64, *RipFrames) {
	t.Helper()
	buf, err := ae.RenderMusic(slots, bpm, m, bars, DefaultRootNote, ScalePhrygian, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	plainOnly(t)
	x := resample(buf, AudioSampleRate, RipRate)
	f, err := RipTestHarness().Hear(x, RipRate, DefaultRipParams())
	if err != nil {
		t.Fatal(err)
	}
	n := f.frames()
	f.Beat, f.Downbeat = make([]float64, n), make([]float64, n)
	for k := range n {
		f.Beat[k], f.Downbeat[k] = 0.01, 0.01
	}
	for i := 0; ; i++ {
		c := int(math.Round(float64(i)*60/float64(beats)/f.Hop)) - ripOnsetLead
		if c > n {
			break
		}
		b, d := at(i)
		for k := max(c-1, 0); k <= c+1 && k < n; k++ {
			f.Beat[k], f.Downbeat[k] = max(f.Beat[k], b), max(f.Downbeat[k], d)
		}
	}
	return x, f
}

// ripHeard rips x through the frames given, f.plain() for the cues' rip,
// offline or streamed
func ripHeard(t *testing.T, x []float64, f *RipFrames, stream bool) *Rip {
	t.Helper()
	r, err := framesRip(Ripper{}, f, x, stream)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestTheTempoIsTheBeatHeadsWhereTheOnsetsMisleadIt: a loop at 70 whose eighths
// the onsets read as the beat, at 140, and one at 162 whose half notes they read
// as the beat, at 81, rip at 70 and 162 from a beat head marking the quarters, a
// tenth as high on the eighths
func TestTheTempoIsTheBeatHeadsWhereTheOnsetsMisleadIt(t *testing.T) {
	ae, slots := startLoopEngine(t)
	half, err := ae.DefinePattern(&Pattern{Name: "halftime", Steps: 16, Tracks: []Track{
		{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}}}, {Instr: InstrSnare, Events: []Step{{Pos: 8, Vel: 0.9}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		slots      [MusicSlots]PatternID
		bpm, onset int
	}{{slots, 70, 140}, {[MusicSlots]PatternID{half}, 162, 81}} {
		x, f := heardLoop(t, ae, c.slots, Meter{}, c.bpm, 2*c.bpm, 8, func(i int) (float64, float64) { return 0.98 - 0.88*float64(i%2), 0.01 })
		if plain, heard := ripHeard(t, x, f.plain(), false), ripHeard(t, x, f, false); plain.BPM != c.onset || heard.BPM != c.bpm {
			t.Errorf("a loop at %d: the onsets read %d, want %d; the head %d", c.bpm, plain.BPM, c.onset, heard.BPM)
		}
	}
}

// barsOf decodes the bars of frames with no events but the hits given
func barsOf(t *testing.T, f *RipFrames, hits [InstrClap][]ripHit) (ripGrid, float64) {
	t.Helper()
	g, bpm, _, err := Ripper{}.grid(f, ripEvents{hits: hits}, DefaultRipParams(), true)
	if err != nil {
		t.Fatal(err)
	}
	return g, bpm
}

// hitsEvery is a hit on every per-th beat from the first-th, beats beat frames apart
func hitsEvery(n, beat, per, first int) (hits []ripHit) {
	for i, t := 0, 0; t < n; i, t = i+1, t+beat {
		if i%per == first {
			hits = append(hits, ripHit{frame: t, strength: 1})
		}
	}
	return hits
}

// TestTheBarLineIsWhereTheDownbeatHeadSumsHighest: over a loop of a hihat on
// every beat, which cues no line, a head marking the first beat loud on every
// third bar and a hair under the third on the others puts every line on the
// first, offline and streamed, where most single bars rank the third first
func TestTheBarLineIsWhereTheDownbeatHeadSumsHighest(t *testing.T) {
	ae, _ := startLoopEngine(t)
	hats, err := ae.DefinePattern(&Pattern{Name: "hats", Steps: 16, Tracks: []Track{{Instr: InstrHihat, Events: []Step{{Pos: 0, Vel: 0.6}, {Pos: 4, Vel: 0.6}, {Pos: 8, Vel: 0.6}, {Pos: 12, Vel: 0.6}}}}})
	if err != nil {
		t.Fatal(err)
	}
	const bpm = 136 // a beat of 38 frames
	x, f := heardLoop(t, ae, [MusicSlots]PatternID{hats}, Meter{}, bpm, bpm, 12, func(i int) (float64, float64) {
		loud := i/4%3 == 0
		switch {
		case i%4 == 0 && loud:
			return 0.9, 0.95
		case i%4 == 0:
			return 0.9, 0.45
		case i%4 == 2 && !loud:
			return 0.9, 0.5
		}
		return 0.9, 0.03
	})
	for _, stream := range []bool{false, true} {
		r := ripHeard(t, x, f, stream)
		if lines := headLines(r); r.Meter != (Meter{}) || len(lines) < 11 || !every(lines[1:len(lines)-1], -ripOnsetLead, 152) {
			t.Errorf("streamed %v: %s, lines %v: want 4/4 on the first beats, every 152 frames", stream, r.Meter, lines)
		}
	}
}

// TestAHeadOfSmallMarginLeavesTheBarLineToTheCues: over a loop with the kick and
// the bass's root on the first beat and the snare on the backbeats, a head
// marking the third beat a little over the first leaves the lines on the kick,
// where the cues alone put them, and one marking it far over moves them there
func TestAHeadOfSmallMarginLeavesTheBarLineToTheCues(t *testing.T) {
	ae, _ := startLoopEngine(t)
	define := func(p *Pattern) PatternID {
		id, err := ae.DefinePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	slots := [MusicSlots]PatternID{
		define(&Pattern{Name: "rock", Steps: 16, Tracks: []Track{
			{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}}}, {Instr: InstrSnare, Events: []Step{{Pos: 4, Vel: 0.9}, {Pos: 12, Vel: 0.9}}},
			{Instr: InstrHihat, Events: []Step{{Pos: 2, Vel: 0.5}, {Pos: 6, Vel: 0.5}, {Pos: 10, Vel: 0.5}, {Pos: 14, Vel: 0.5}}}}}),
		PatternSilence, PatternSilence,
		define(&Pattern{Name: "rock_low", Steps: 16, Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.9, Dur: 6}}}}}),
	}
	const bpm = 136 // a beat of 38 frames
	for _, c := range []struct {
		first, third float64
		at           int
	}{{0.27, 0.33, 0}, {0.05, 0.9, 76}} {
		x, f := heardLoop(t, ae, slots, Meter{}, bpm, bpm, 12, func(i int) (float64, float64) {
			switch i % 4 {
			case 0:
				return 0.9, c.first
			case 2:
				return 0.9, c.third
			}
			return 0.9, 0.25
		})
		within := func(r *Rip) []int { // a closing bar's line past the recording left out
			return slices.DeleteFunc(headLines(r), func(l int) bool { return l > len(x)/RipHop })
		}
		cues, lines := within(ripHeard(t, x, f.plain(), false)), within(ripHeard(t, x, f, false))
		if len(cues) < 11 || len(lines) < 11 || !every(cues[1:len(cues)-1], -ripOnsetLead, 152) || !every(lines[1:len(lines)-1], c.at-ripOnsetLead, 152) {
			t.Errorf("the head %.2f on the first beat, %.2f on the third: lines %v, the cues' %v; want them every 152 frames from beat %d", c.first, c.third, lines, cues, c.at/38)
		}
	}
}

// TestSixHeardBeatsAreABarWhereTheDownbeatHeadMarksEverySixth: four bars of a
// 4/4 beat whose kick and snare fall alike in bars of four and of six read 4/4
// from a head marking every fourth beat, and from one marking the half bar too
// whose marks six beats apart are its highest; a 6/8 beat whose head marks
// every sixth eighth reads 6/8. Offline and streamed.
func TestSixHeardBeatsAreABarWhereTheDownbeatHeadMarksEverySixth(t *testing.T) {
	ae, _ := startLoopEngine(t)
	define := func(p *Pattern) [MusicSlots]PatternID {
		id, err := ae.DefinePattern(p)
		if err != nil {
			t.Fatal(err)
		}
		return [MusicSlots]PatternID{id}
	}
	rock := define(&Pattern{Name: "rock", Steps: 16, Tracks: []Track{
		{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}, {Pos: 8, Vel: 1}}}, {Instr: InstrSnare, Events: []Step{{Pos: 4, Vel: 0.9}, {Pos: 12, Vel: 0.9}}},
		{Instr: InstrHihat, Events: []Step{{Pos: 2, Vel: 0.5}, {Pos: 6, Vel: 0.5}, {Pos: 10, Vel: 0.5}, {Pos: 14, Vel: 0.5}}}}})
	jig := define(&Pattern{Name: "jig", Steps: 12, Meter: Meter{6, 8}, Tracks: []Track{
		{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}}}, {Instr: InstrSnare, Events: []Step{{Pos: 6, Vel: 0.9}}},
		{Instr: InstrHihat, Events: []Step{{Pos: 2, Vel: 0.5}, {Pos: 4, Vel: 0.5}, {Pos: 8, Vel: 0.5}, {Pos: 10, Vel: 0.5}}}}})
	marking := func(per int) func(int) float64 {
		return func(i int) float64 {
			if i%per == 0 {
				return 0.9
			}
			return 0.03
		}
	}
	for _, c := range []struct {
		name  string
		slots [MusicSlots]PatternID
		m     Meter
		bpm   int // the engine's quarters; the head marks 136 beats a minute, 38 frames
		down  func(i int) float64
	}{
		{"every fourth beat", rock, Meter{}, 136, marking(4)},
		{"the half bar too", rock, Meter{}, 136, func(i int) float64 {
			switch {
			case i%6 == 0:
				return 0.9
			case i%4 == 0:
				return 0.5
			case i%2 == 0:
				return 0.2
			}
			return 0.03
		}},
		{"every sixth eighth", jig, Meter{6, 8}, 68, marking(6)},
	} {
		x, f := heardLoop(t, ae, c.slots, c.m, c.bpm, 136, 4, func(i int) (float64, float64) { return 0.9, c.down(i) })
		for _, stream := range []bool{false, true} {
			r := ripHeard(t, x, f, stream)
			if lines := headLines(r); r.Meter != c.m || r.BPM != c.bpm || len(lines) < 4 || !every(lines[1:len(lines)-1], -ripOnsetLead, 38*c.m.Beats()) {
				t.Errorf("a head marking %s, streamed %v: %s at %d, lines %v; want %s at %d, a line every %d frames", c.name, stream, r.Meter, r.BPM, lines, c.m, c.bpm, 38*c.m.Beats())
			}
		}
	}
}

// TestTheDownbeatHeadIsNotReadOnTheRecordingsLastFrames: sixteen beats whose
// seventeenth is the recording's last frame, the head a little higher on the
// first beats than on the third and silent on the last, which it has not heard,
// have their lines on the first beats: counted there, the last would sink them
func TestTheDownbeatHeadIsNotReadOnTheRecordingsLastFrames(t *testing.T) {
	const beat, n = 40, 16*40 + 1
	f := headFrames(n, beat, beat, 0, 4, 0)
	for i := 0; i*beat < n; i++ {
		level := 0.01
		switch {
		case i%4 == 0 && i < 16:
			level = 0.6
		case i%4 == 2:
			level = 0.55
		}
		for k := max(i*beat-1, 0); k <= i*beat+1 && k < n; k++ {
			f.Downbeat[k] = level
		}
	}
	if g, _ := barsOf(t, f, [InstrClap][]ripHit{InstrHihat: hitsEvery(n, beat, 1, 0)}); g.m != (Meter{}) || !every(g.lines, 0, 4*beat) {
		t.Errorf("%s, lines %v: want 4/4 on the first beats, every %d frames from 0", g.m, g.lines, 4*beat)
	}
}

// TestARecordingUnderSixBarsIsNotToldByItsRepetition: four bars of a hihat on
// every beat, their beats heard and no line marked, read 4/4, as the cues' own
// reading of so few bars does: they repeat at three beats as at four, and how a
// reading repeats says nothing before six bars of 4/4
func TestARecordingUnderSixBarsIsNotToldByItsRepetition(t *testing.T) {
	ae, _ := startLoopEngine(t)
	hats, err := ae.DefinePattern(&Pattern{Name: "hats", Steps: 16, Tracks: []Track{{Instr: InstrHihat, Events: []Step{{Pos: 0, Vel: 0.6}, {Pos: 4, Vel: 0.6}, {Pos: 8, Vel: 0.6}, {Pos: 12, Vel: 0.6}}}}})
	if err != nil {
		t.Fatal(err)
	}
	const bpm = 136
	x, f := heardLoop(t, ae, [MusicSlots]PatternID{hats}, Meter{}, bpm, bpm, 4, func(int) (float64, float64) { return 0.9, 0.25 })
	if r := ripHeard(t, x, f, false); r.Meter != (Meter{}) || r.BPM != bpm {
		t.Errorf("four bars with no line marked read %s at %d, want 4/4 at %d", r.Meter, r.BPM, bpm)
	}
}

// TestAMeterIsTheBeatsHeardToItsBar: heard beats take a meter by the margins the
// cues' readings do, and its bar holds the meter's own beats: three heard beats
// 3/4 and four 4/4 at the beats' tempo, six 6/8 and twelve 12/8 at half of it,
// the quarter two of its eighths
func TestAMeterIsTheBeatsHeardToItsBar(t *testing.T) {
	for _, c := range []struct {
		beat, per int
		want      Meter
		tempo     float64
	}{{40, 4, Meter{}, 129.2}, {40, 3, Meter{3, 4}, 129.2}, {36, 6, Meter{6, 8}, 71.8}, {36, 12, Meter{12, 8}, 71.8}} {
		const n = 3000
		f := headFrames(n, c.beat, c.beat, 0, c.per, 2)
		g, bpm := barsOf(t, f, [InstrClap][]ripHit{InstrHihat: hitsEvery(n, c.beat, 1, 0)})
		if g.m != c.want || math.Abs(bpm-c.tempo) > 1.5 || !every(g.lines, 2*c.beat, c.per*c.beat) {
			t.Errorf("a line every %d beats of %d frames: %s at %.1f bpm, lines %v, want %s at %.1f", c.per, c.beat, g.m, bpm, g.lines[:min(len(g.lines), 5)], c.want, c.tempo)
		}
	}
}

// TestALongerHeardBarNeedsTheHeadAndIsNeverThreeOfTheBests: with no margin,
// heard beats with a kick on every twelfth and the head marking every sixth alike
// read 6/8, as two of its bars are read only where the head stands at their lines
// over its; and the head at 0.5 every fourth beat and 0.98 every twelfth reads
// 4/4, which a bar of three of its own never takes
func TestALongerHeardBarNeedsTheHeadAndIsNeverThreeOfTheBests(t *testing.T) {
	const n, beat = 3000, 36
	p := DefaultRipParams()
	p.MeterMargin = 0
	twelfth := headFrames(n, beat, beat, 0, 12, 0)
	for i := 4; i*beat < n; i += 4 {
		for k := i*beat - 1; k <= i*beat+1 && k < n && i%12 != 0; k++ {
			twelfth.Downbeat[k] = 0.5
		}
	}
	hats := hitsEvery(n, beat, 1, 0)
	for _, c := range []struct {
		f    *RipFrames
		hits [InstrClap][]ripHit
		want Meter
	}{
		{headFrames(n, beat, beat, 0, 6, 0), [InstrClap][]ripHit{InstrKick: hitsEvery(n, beat, 12, 0), InstrHihat: hats}, Meter{6, 8}},
		{twelfth, [InstrClap][]ripHit{InstrHihat: hats}, Meter{}},
	} {
		if g, _, _, err := (Ripper{}).grid(c.f, ripEvents{hits: c.hits}, p, true); err != nil || g.m != c.want {
			t.Errorf("%s (%v), lines %v: want %s", g.m, err, g.lines[:min(len(g.lines), 5)], c.want)
		}
	}
}

// TestTheTempoIsTheFinestBeatTheHeadMarks: a head marking every beat 27 frames
// apart, each second one at 0.8, reads 191, where the prior took the pairs at 96;
// one marking a 6/8's eighths 20 frames apart, the dotted quarters at 0.98 and
// the eighths between at 0.45, reads them, 6/8 at 129, where the search stopped
// at the dotted quarter's 86; a 4/4's eighths at 0.55 past 240 a minute are no beat
func TestTheTempoIsTheFinestBeatTheHeadMarks(t *testing.T) {
	const n = 3000
	for _, c := range []struct {
		step, line int // frames between marks, marks between lines
		low        float64
		every      int // marks from one at 0.98 to the next, those between at low
		want       Meter
		tempo      float64
	}{{27, 4, 0.8, 2, Meter{}, 191.4}, {20, 6, 0.45, 3, Meter{6, 8}, 129.2}, {20, 8, 0.55, 2, Meter{}, 129.2}} {
		f := headFrames(n, c.step, c.step, 0, c.line, 0)
		for i := 0; i*c.step < n; i++ {
			for k := max(i*c.step-1, 0); k <= i*c.step+1 && k < n && i%c.every != 0; k++ {
				f.Beat[k] = c.low
			}
		}
		g, bpm := barsOf(t, f, [InstrClap][]ripHit{InstrHihat: hitsEvery(n, c.step, 1, 0)})
		if g.m != c.want || math.Abs(bpm-c.tempo) > 1.5 {
			t.Errorf("marks every %d frames, all but every %d-th at %.2f: %s at %.1f, want %s at %.1f", c.step, c.every, c.low, g.m, bpm, c.want, c.tempo)
		}
	}
}

// TestATempoGivenReadsTheMeterOfTheNoteTheHeadMarks: with the quarter given as
// 129, a head marking the quarters and a line every third reads 3/4, as the
// same frames read free, and one marking the eighths and a line every sixth
// reads 6/8 over the same bar
func TestATempoGivenReadsTheMeterOfTheNoteTheHeadMarks(t *testing.T) {
	const n = 3000
	for _, c := range []struct {
		beat, per int
		want      Meter
	}{{40, 3, Meter{3, 4}}, {20, 6, Meter{6, 8}}} {
		f := headFrames(n, c.beat, c.beat, 0, c.per, 1)
		hits := [InstrClap][]ripHit{InstrHihat: hitsEvery(n, c.beat, 1, 0)}
		g, bpm, _, err := Ripper{Grid: &RipGrid{BPM: 129, Downbeat: -1}}.grid(f, ripEvents{hits: hits}, DefaultRipParams(), true)
		if err != nil || g.m != c.want || bpm != 129 || !every(g.lines, c.beat, c.per*c.beat) {
			t.Errorf("a head marking every %d frames, a line every %d: %s at %.1f, lines %v, %v; want %s at 129, a line every %d frames", c.beat, c.per, g.m, bpm, g.lines[:min(len(g.lines), 4)], err, c.want, c.per*c.beat)
		}
	}
}

// TestFiveHeardBeatsHoldABarWhateverTheOnsetsInsideThem: five beats heard 80
// frames apart, a line on the first and the fifth, are one bar of 4/4 read from
// the heads, the onsets on the beats alone or on their quarters too
func TestFiveHeardBeatsHoldABarWhateverTheOnsetsInsideThem(t *testing.T) {
	for _, on := range []int{80, 20} {
		g, _, tr, err := Ripper{}.grid(headFrames(380, on, 80, 0, 4, 0), ripEvents{}, DefaultRipParams(), true)
		if err != nil || !tr.heard || g.bars() != 1 || !every(g.lines, 0, 320) {
			t.Errorf("an onset every %d frames, %d pulses a beat: %v, heard %v, lines %v, want one bar from the heads, lines 320 frames apart", on, tr.k, err, tr.heard, g.lines)
		}
	}
}

// TestTheJointPathReadsEveryMeterTheCorpusStates: under the joint path a head
// marking beats and a line every so many reads the bar of that many as its
// meter, 2/4, 5/4 and 7/8 as 4/4, 3/4, 6/8 and 12/8, at the tempo its beats make,
// a line on every mark and the last on the recording's last frame, unheard
func TestTheJointPathReadsEveryMeterTheCorpusStates(t *testing.T) {
	p := DefaultRipParams()
	p.GridMargin = -2
	const bars = 6
	for _, c := range []struct {
		beat, per int
		want      Meter
		tempo     float64
	}{{40, 4, Meter{}, 129.2}, {40, 3, Meter{3, 4}, 129.2}, {40, 2, Meter{2, 4}, 129.2}, {40, 5, Meter{5, 4}, 129.2},
		{24, 6, Meter{6, 8}, 107.7}, {24, 12, Meter{12, 8}, 107.7}, {24, 7, Meter{7, 8}, 107.7}} {
		f := headFrames(c.beat*(bars*c.per+1)+1, c.beat, c.beat, c.beat, c.per, 0)
		g, bpm, tr, err := Ripper{}.grid(f, ripEvents{}, p, true)
		if err != nil || !tr.heard || g.m != c.want || math.Abs(bpm-c.tempo) > 1.5 || g.bars() != bars || !every(g.lines, c.beat, c.per*c.beat) {
			t.Errorf("a line every %d beats of %d frames: %s at %.1f bpm, lines %v (%v); want %s at %.1f, %d bars", c.per, c.beat, g.m, bpm, g.lines, err, c.want, c.tempo, bars)
		}
	}
}

// TestTheGridIsTheOneTheHeadsAgreeWithMore: heads marking a line every fifth
// beat, which the tracked path reads in no meter of its own, give the joint
// path's 5/4 at grid_margin 0 and the tracked path's grid at the default,
// offline and streamed, each rip saying which; with no head the cues'
func TestTheGridIsTheOneTheHeadsAgreeWithMore(t *testing.T) {
	const beat, bars = 40, 8
	for _, c := range []struct {
		margin float64
		path   RipPath
	}{{0, PathJoint}, {DefaultRipParams().GridMargin, PathTracked}, {0, PathCues}} {
		for _, stream := range []bool{false, true} {
			p := DefaultRipParams()
			p.GridMargin = c.margin
			f := headFrames(beat*(bars*5+1)+1, beat, beat, beat, 5, 0)
			if c.path == PathCues {
				f.Beat, f.Downbeat = nil, nil
			}
			r, err := headRip(Ripper{Params: p}, f, stream)
			if err != nil || r.Path != c.path || (r.Meter == Meter{5, 4}) != (c.path == PathJoint) {
				t.Errorf("grid_margin %g, streamed %v, want %s: %s from %s (%v)", c.margin, stream, c.path, r.Meter, r.Path, err)
			}
		}
	}
}

// TestTheJointPathFollowsATempoThatMoves: beats slowing from 38 frames apart to
// 60 over sixteen bars, a line every fourth, read 4/4 under the joint path with
// a line within a frame of every mark, offline and streamed, the stream going
// on from each frozen line at its last bar's tempo, which the beats tracked at
// its first bars' period lose
func TestTheJointPathFollowsATempoThatMoves(t *testing.T) {
	const beats = 16*4 + 1
	var at []int
	for i, b := 0, 30.0; i < beats; i++ {
		at, b = append(at, int(math.Round(b))), b+38+22*float64(i)/(beats-1)
	}
	n := at[beats-1] + 60
	f := &RipFrames{Hop: RipFrameSec, Flux: make([]float64, n), Chroma: make([][12]float64, n), BassChroma: make([][12]float64, n),
		Beat: slices.Repeat([]float64{0.01}, n), Downbeat: slices.Repeat([]float64{0.01}, n)}
	var lines []int
	for i, b := range at {
		for k := b - 1; k <= b+1; k++ {
			f.Flux[k], f.Beat[k] = 1, 0.98
			if i%4 == 0 {
				f.Downbeat[k] = 0.98
			}
		}
		if i%4 == 0 {
			lines = append(lines, b)
		}
	}
	p := DefaultRipParams()
	p.GridMargin = -2
	for _, stream := range []bool{false, true} {
		r, err := headRip(Ripper{Params: p}, f, stream)
		if err != nil {
			t.Fatal(err)
		}
		got := headLines(r)
		on := len(got) == len(lines)
		for i := 0; on && i < len(got); i++ {
			on = math.Abs(float64(got[i]-lines[i])) <= 1
		}
		if r.Meter != (Meter{}) || !on {
			t.Errorf("streamed %v: %s, lines %v; want 4/4, the marks' %v", stream, r.Meter, got, lines)
		}
	}
}

// TestAMeterBesides44NeedsTheJointMargin: eight bars of 4/4 whose downbeat head
// marks the half bar a little over joint_line read 2/4 with no margin and 4/4
// at the default's, which 2/4's path scores under by more than it gains
func TestAMeterBesides44NeedsTheJointMargin(t *testing.T) {
	const beat, bars = 40, 8
	f := headFrames(beat*(bars*4+1)+1, beat, beat, beat, 4, 0)
	for i := 2; i < bars*4; i += 4 {
		for k := beat*(i+1) - 1; k <= beat*(i+1)+1; k++ {
			f.Downbeat[k] = 0.35
		}
	}
	for _, c := range []struct {
		margin float64
		want   Meter
	}{{0, Meter{2, 4}}, {DefaultRipParams().JointMargin, Meter{}}} {
		p := DefaultRipParams()
		p.GridMargin, p.JointMargin = -2, c.margin
		if g, _, _, err := (Ripper{}).grid(f, ripEvents{}, p, true); err != nil || g.m != c.want {
			t.Errorf("joint_margin %g: %s (%v), want %s", c.margin, g.m, err, c.want)
		}
	}
}

// TestFramesWithoutTheHeadsDecodeByTheOnsetsAndTheCues: the frames of the head
// tests with neither head, or with one alone, are read as before there were
// any, under either decoder: the tempo the onsets repeat at, and the line on the kick
func TestFramesWithoutTheHeadsDecodeByTheOnsetsAndTheCues(t *testing.T) {
	for _, keep := range []string{"neither", "the beat head", "the downbeat head"} {
		f := headFrames(3000, 20, 60, 20, 4, 0)
		if keep != "the beat head" {
			f.Beat = nil
		}
		if keep != "the downbeat head" {
			f.Downbeat = nil
		}
		if bpm, tr := (Ripper{}).track(f, DefaultRipParams()); math.Abs(bpm-60/(40*f.Hop)) > 1 || !every(tr.pulses, 0, 20) {
			t.Errorf("with %s: tracked %.1f bpm, %d pulses a beat, want the onsets' 129.2", keep, bpm, tr.k)
		}
	}
	const n, beat = 3000, 40
	f := headFrames(n, beat, beat, 0, 4, 1)
	f.Beat, f.Downbeat = nil, nil
	hits := [InstrClap][]ripHit{InstrKick: hitsEvery(n, beat, 4, 0), InstrSnare: hitsEvery(n, beat, 4, 2)}
	for _, margin := range eitherPath {
		p := DefaultRipParams()
		p.GridMargin = margin
		g, bpm, _, err := Ripper{}.grid(f, ripEvents{hits: hits}, p, true)
		if err != nil || g.m != (Meter{}) || math.Abs(bpm-60/(beat*f.Hop)) > 1 || !every(g.lines, 0, 4*beat) {
			t.Errorf("grid_margin %g: %s at %.1f bpm, lines %v (%v): want 4/4 on the kicks, every %d frames from 0", margin, g.m, bpm, g.lines[:min(len(g.lines), 6)], err, 4*beat)
		}
	}
}

// cymbalFrames are n frames of four beats a bar, forty frames a beat, the kick
// and the snare on alternate beats, the hihat's line on each of hats, the
// cymbal's head over its bar and the hat's under it on those named, and the
// struck head on each of those and of own, the cymbal's peaks off the line
func cymbalFrames(n int, hats, named, own []int) *RipFrames {
	const beat = 40
	f := headFrames(n, beat, beat, 0, 4, 0)
	f.Salience = make([]float32, n*RipPitches)
	mark := func(v []float64, at int, to float64) {
		for k := max(at-1, 0); k <= at+1 && k < n; k++ {
			v[k] = to
		}
	}
	for d := range f.Onset {
		f.Onset[d] = slices.Repeat([]float64{0.01}, n)
	}
	for at := 0; at < n; at += beat {
		mark(f.Onset[[2]InstrumentType{InstrKick, InstrSnare}[at/beat%2]], at, 0.98)
	}
	f.Struck, f.StruckVel = slices.Repeat([]float64{0.01}, n), slices.Repeat([]float64{0.7}, n)
	for k := range f.Pieces {
		f.Pieces[k] = slices.Repeat([]float64{0.01}, n)
	}
	hat, cym := f.Pieces[1], f.Pieces[2]
	for _, at := range hats {
		mark(f.Onset[InstrHihat], at, 0.98)
		mark(hat, at, 0.9)
	}
	for _, at := range named {
		mark(hat, at, 0.5)
	}
	for _, at := range slices.Concat(named, own) {
		mark(cym, at, 0.97)
		mark(f.Struck, at, 0.99)
	}
	return f
}

// cymbalTake is x, a quiet sine as long as n frames, with a cymbal's wash struck
// at each frame of rings, a white noise falling by a third of a second
func cymbalTake(n int, rings ...int) []float64 {
	x := make([]float64, n*RipHop)
	for i := range x {
		x[i] = 0.1 * math.Sin(float64(i)*2*math.Pi*220/RipRate)
	}
	rng := rand.New(rand.NewSource(1))
	for _, at := range rings {
		for i := at * RipHop; i < len(x); i++ {
			x[i] += 0.2 * rng.NormFloat64() * math.Exp(-float64(i-at*RipHop)/RipRate/0.3)
		}
	}
	return x
}

// framesBy is every step-th frame from a up to b
func framesBy(a, b, step int) []int {
	var out []int
	for at := a; at < b; at += step {
		out = append(out, at)
	}
	return out
}

// TestACymbalIsNamedByItsSurestHead: where a front end tells the cymbals apart a
// cymbal's hit, the line's or one of its own, is a crash where the crash's head is
// the surest within two frames and a ride else, a bell's too; every one keeps the
// time, the velocity and the length it has where none is told, a ride's
func TestACymbalIsNamedByItsSurestHead(t *testing.T) {
	const n = 1200
	hats, named, own := framesBy(0, n, 20), []int{400, 600, 800, 900}, []int{1010}
	rip := func(told bool) []RipHit {
		f := cymbalFrames(n, hats, named, own)
		if told {
			for k := range f.Cymbals {
				f.Cymbals[k] = slices.Repeat([]float64{0.01}, n)
			}
			for at, v := range map[int][3]float64{400: {0.9, 0.3, 0.1}, 600: {0.4, 0.8, 0.1}, 800: {0.4, 0.3, 0.9}, 901: {0.7, 0.2, 0.1}, 1010: {0.6, 0.5, 0.2}} {
				for k := range v {
					f.Cymbals[k][at] = v[k]
				}
			}
		}
		r, err := framesRip(Ripper{}, f, cymbalTake(n, 400, 600), false)
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(r.Hits(), func(h RipHit) bool { return h.Drum < InstrCrash })
	}
	want := []InstrumentType{InstrCrash, InstrRide, InstrRide, InstrCrash, InstrCrash}
	got, plain := rip(true), rip(false)
	if len(got) != len(want) || len(plain) != len(want) {
		t.Fatalf("cymbals %v, and with none told %v; want %d", got, plain, len(want))
	}
	for i, h := range got {
		if h.Drum != want[i] || plain[i].Drum != InstrRide {
			t.Errorf("the cymbal at %.2f s is a %s, and with none told a %s; want a %s and a ride", h.Start, h.Drum, plain[i].Drum, want[i])
		}
		if h.Drum = InstrRide; h != plain[i] {
			t.Errorf("%v with the cymbals told apart, %v without", h, plain[i])
		}
	}
}

// TestTwoDrumsStruckAtOnceAreBothWritten: a hit of the hihat's line where the
// cymbal's head and the hat's are both over the cymbal's bar is a hihat and a
// cymbal at one time and at the line's velocity, one where the hat's is under it
// the cymbal alone and one where the cymbal's is a hihat alone; the kick, the
// snare and the toms are as with the hat's head under its bar at every one
func TestTwoDrumsStruckAtOnceAreBothWritten(t *testing.T) {
	const n = 1200
	hats, named := framesBy(0, n, 20), []int{400, 600, 800}
	rip := func(hat, cym [3]float64) map[InstrumentType][]RipHit {
		f := cymbalFrames(n, hats, named, nil)
		for i, at := range named {
			for k := at - 1; k <= at+1; k++ {
				f.Pieces[1][k], f.Pieces[2][k] = hat[i], cym[i]
			}
		}
		r, err := framesRip(Ripper{}, f, cymbalTake(n), false)
		if err != nil {
			t.Fatal(err)
		}
		out := map[InstrumentType][]RipHit{}
		for _, h := range r.Hits() {
			out[h.Drum] = append(out[h.Drum], h)
		}
		return out
	}
	alone := rip([3]float64{0.5, 0.5, 0.5}, [3]float64{0.97, 0.97, 0.97})
	got := rip([3]float64{0.99, 0.5, 0.99}, [3]float64{0.95, 0.97, 0.8}) // both, the cymbal, the hihat
	at := func(hs []RipHit) (out []int) {
		for _, h := range hs {
			if k := int(math.Round(h.Start / RipFrameSec)); slices.ContainsFunc(named, func(a int) bool { return k-a >= -1 && k-a <= 1 }) {
				out = append(out, (k+1)/20*20)
			}
		}
		return out
	}
	if c := at(got[InstrRide]); !slices.Equal(c, []int{400, 600}) || len(got[InstrRide]) != 2 {
		t.Errorf("cymbals at %v of %d, want those at 400 and 600", c, len(got[InstrRide]))
	}
	if h := at(got[InstrHihat]); !slices.Equal(h, []int{400, 800}) || len(got[InstrHihat]) != len(hats)-1 {
		t.Errorf("hihats at %v and %d in all, want those at 400 and 800 and %d", h, len(got[InstrHihat]), len(hats)-1)
	}
	if c, a := got[InstrRide], alone[InstrRide]; len(c) > 0 && len(a) > 0 && (c[0].Start != a[0].Start || c[0].Vel != a[0].Vel) {
		t.Errorf("the cymbal beside a hihat is %v, want it as it is alone, %v", c[0], a[0])
	}
	for _, d := range []InstrumentType{InstrKick, InstrSnare, InstrTom} {
		if !reflect.DeepEqual(got[d], alone[d]) {
			t.Errorf("a hihat beside a cymbal moved drum %d", d)
		}
	}
}

// TestAClapIsWrittenOnceWhereItsHeadStands: where a clap's head is over its bar and
// the struck head strikes, a rip writes a clap as hard as that head says, and a snare's
// or a kick's hit within two frames is the same stroke and leaves its line, unless the
// snare's head is the surer of the two or the kick's is over the clap's bar too; a clap's head over its bar where nothing is
// struck writes none, and with no such head, or no bar, the rip is the one without
func TestAClapIsWrittenOnceWhereItsHeadStands(t *testing.T) {
	const n, bar = 1200, 0.9
	rip := func(claps map[int]float64, bar float64) *Rip {
		f := cymbalFrames(n, framesBy(0, n, 20), nil, nil) // a kick at 0, 80, ..., a snare at 40, 120, ...
		set := func(v []float64, at int, to float64) { v[at-1], v[at], v[at+1] = to, to, to }
		if claps != nil {
			f.Clap = slices.Repeat([]float64{0.01}, n)
		}
		set(f.Onset[InstrSnare], 360, 0.95) // over the clap's bar and under the clap
		set(f.Onset[InstrSnare], 440, 0.8)
		set(f.Onset[InstrKick], 560, 0.8)
		set(f.Onset[InstrKick], 640, 0.93)
		for _, at := range []int{360, 400, 440, 560, 600, 640, 700} {
			set(f.Struck, at, 0.99)
		}
		for at, v := range claps {
			set(f.Clap, at, v)
		}
		p := DefaultRipParams()
		p.Clap = bar
		r, err := framesRip(Ripper{Params: p, Stages: true}, f, cymbalTake(n), false)
		if err != nil {
			t.Fatal(err)
		}
		r.Params.Clap = 0
		return r
	}
	on := func(r *Rip, d InstrumentType) (out []int) {
		for _, h := range r.Hits() {
			if h.Drum == d {
				out = append(out, int(math.Round(h.Start/RipFrameSec)))
			}
		}
		return out
	}
	near := func(got, want []int) bool {
		return slices.EqualFunc(got, want, func(a, b int) bool { return a-b >= -1 && a-b <= 1 })
	}
	without := rip(nil, 0)
	// over a snare it takes, one under the bar, over a kick it takes, over a surer snare, over a kick over the bar, over no line, and where nothing is struck
	heads := map[int]float64{361: 0.97, 441: 0.85, 560: 0.97, 600: 0.97, 640: 0.97, 700: 0.97, 760: 0.97}
	got := rip(heads, bar)
	if c := on(got, InstrClap); !near(c, []int{361, 560, 600, 640, 700}) {
		t.Errorf("claps on %v, want them on 361, 560, 600, 640 and 700", c)
	}
	gone := func(from []int, at int) []int {
		return slices.DeleteFunc(slices.Clone(from), func(k int) bool { return k-at >= -1 && k-at <= 1 })
	}
	for d, at := range map[InstrumentType]int{InstrSnare: 360, InstrKick: 560, InstrHihat: -9} {
		if h, want := on(got, d), gone(on(without, d), at); !near(h, want) {
			t.Errorf("drum %s on %v, want it on %v", d, h, want)
		}
	}
	for _, h := range got.Hits() {
		if h.Drum == InstrClap && h.Vel != 0.7 {
			t.Errorf("a clap as hard as %g, want the struck head's 0.7", h.Vel)
		}
	}
	named := slices.DeleteFunc(slices.Clone(got.Stages), func(c RipChange) bool { return c.Why != WhyClap })
	if len(named) != 2 {
		t.Errorf("the stages name %d hits a clap, want the snare's and the kick's: %v", len(named), named)
	}
	if steps := got.Bars[0].Drums; len(got.Bars) == 0 || steps[InstrClap] != nil && len(steps[InstrClap]) > len(on(got, InstrClap)) {
		t.Errorf("the first bar holds %v", steps[InstrClap])
	}
	for name, r := range map[string]*Rip{"a head and no bar": rip(heads, 0), "a bar and no head": rip(nil, bar)} {
		if !reflect.DeepEqual(r, without) {
			t.Errorf("%s moved the rip", name)
		}
	}
}

// TestAHitIsGivenWhereItWasHeard: hits off their steps are given at the frames
// they were heard on, two that share a step both, while the bars hold them on
// their steps, one a step; a rip that keeps none (a score, a stream's bars)
// gives its steps
func TestAHitIsGivenWhereItWasHeard(t *testing.T) {
	const n = 1200
	hats := slices.Concat(framesBy(0, n, 40), []int{606, 613, 727}) // a step is ten frames
	slices.Sort(hats)
	r, err := framesRip(Ripper{}, cymbalFrames(n, hats, nil, nil), cymbalTake(n), false)
	if err != nil {
		t.Fatal(err)
	}
	hat := func(r *Rip) (out []float64) {
		for _, h := range r.Hits() {
			if h.Drum == InstrHihat {
				out = append(out, h.Start/RipFrameSec)
			}
		}
		return out
	}
	given := hat(r)
	if near := slices.EqualFunc(given, hats, func(a float64, b int) bool { return math.Abs(a-float64(b)) < 1.01 }); !near {
		t.Errorf("hats on frames %v, want them where they were struck, %v", given, hats)
	}
	steps := *r
	steps.Drums = nil
	if s := hat(&steps); len(s) != len(hats)-1 || slices.Equal(s, given) {
		t.Errorf("the bars hold %d hats, want one of the two that share a step of %d", len(s), len(hats))
	}
}

// TestACymbalKeepsTheNameTheHeadsGiveIt: over a hihat's line in eighths the hits
// the cymbal's head alone is over its bar on are cymbals, turn about with hats, in
// a run or two alone, ringing or not, and no other hit is; every hit keeps its time
func TestACymbalKeepsTheNameTheHeadsGiveIt(t *testing.T) {
	const n = 1200
	hats := framesBy(0, n, 20)
	for _, c := range []struct {
		what         string
		named, rings []int
	}{
		{"turn about", framesBy(400, 740, 40), nil},
		{"a run but one", slices.Delete(framesBy(440, 640, 20), 5, 6), nil},
		{"two that ring", []int{600, 640}, []int{600, 640}},
		{"two that do not", []int{600, 640}, nil},
	} {
		r, err := framesRip(Ripper{}, cymbalFrames(n, hats, c.named, nil), cymbalTake(n, c.rings...), false)
		if err != nil {
			t.Fatal(err)
		}
		var cymbals []int
		line := 0
		for _, h := range r.Hits() {
			switch h.Drum {
			case InstrRide:
				cymbals = append(cymbals, int(math.Round(h.Start/RipFrameSec)))
			case InstrHihat:
				line++
			}
		}
		near := slices.EqualFunc(cymbals, c.named, func(a, b int) bool { return a-b >= -1 && a-b <= 1 })
		if !near || line+len(cymbals) != len(hats) {
			t.Errorf("%s: cymbals on frames %v and %d hats, want %v and the rest of the line's %d", c.what, cymbals, line, c.named, len(hats))
		}
	}
}

// TestANoteHeldThroughAHitDoesNotMakeItRing: a note whose harmonics reach
// through the treble, held through a hit and swelling at it, stands 14 dB over
// the treble before the hit; with its harmonics left out, under 4
func TestANoteHeldThroughAHitDoesNotMakeItRing(t *testing.T) {
	const at = 2.0
	x := make([]float64, 4*RipRate)
	rng := rand.New(rand.NewSource(1))
	for i := range x {
		sec := float64(i) / RipRate
		v := 0.005 * rng.NormFloat64()
		swell := 1 + 4*min(max((sec-at+0.01)/0.04, 0), 1)
		for h := 1.0; h*440 < 11000; h++ {
			v += swell * 0.2 / h * math.Sin(2*math.Pi*440*h*sec)
		}
		x[i] = v
	}
	from, to := (at-1)/RipFrameSec, (at+1)/RipFrameSec
	held := ripNote{start: int(from), end: int(to), midi: 69}
	if r := newRingReader(x, nil, 0, RipFrameSec).read(at); r.db() < 8 {
		t.Fatalf("the note's treble read alone stands %.1f dB over the sound before, want it well over", r.db())
	}
	if r := newRingReader(x, []ripNote{held}, 0, RipFrameSec).read(at); r.db() > 4 {
		t.Errorf("with the note held, the treble's ring stands %.1f dB over %d free bins, want under 4", r.db(), len(r.bins))
	}
}

// TestAShortAndARingingCymbalArePlayedApart: in one bar a lone crash that rings
// and one that falls under the wash before it are read whole and cut to
// shortHit, keep those lengths through the song's document, part the bar from
// one where both ring, and play apart: the cut one is 40 dB quieter past 0.3 s
func TestAShortAndARingingCymbalArePlayedApart(t *testing.T) {
	const n = 1200
	ResetRegistries()
	r, err := framesRip(Ripper{}, cymbalFrames(n, framesBy(0, n, 20), []int{340, 420}, nil), cymbalTake(n, 340), false)
	if err != nil {
		t.Fatal(err)
	}
	var lengths []float64
	for _, h := range r.Hits() {
		if h.Drum == InstrRide {
			lengths = append(lengths, h.Length)
		}
	}
	if !slices.Equal(lengths, []float64{0, shortHit}) {
		t.Fatalf("the crashes' lengths %v, want the ringing one whole and the other %g s", lengths, shortHit)
	}
	pats, song := r.Song("c", [RipParts][]int{r.Cluster(RipBeat, 0)})
	data, err := MarshalPatternFile(&PatternSpecFile{Pattern: pats, Song: []*SongDef{song}})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := LoadPatternFile(data)
	if err != nil || !reflect.DeepEqual(doc.Pattern, pats) {
		t.Fatalf("the song's patterns came back as %v (%v)", doc.Pattern, err)
	}
	bar := slices.IndexFunc(r.Bars, func(b RipBar) bool { return len(b.Drums[InstrRide]) == 2 })
	whole := r.Bars[bar]
	whole.Drums[InstrRide] = []Step{{Pos: whole.Drums[InstrRide][0].Pos, Vel: 1}, {Pos: whole.Drums[InstrRide][1].Pos, Vel: 1}}
	if BarDistance(&r.Bars[bar], &whole) == 0 {
		t.Error("a bar whose crash is cut is the same as one whose crashes both ring")
	}
	ae := startNullEngine(t, func(c *AudioConfig) {
		c.BaseSounds = append(c.BaseSounds, &SoundDef{Name: "ride", Duration: 1, Norm: 0.8, Layer: []Layer{
			{Source: Source{Kind: "noise"}, Chain: []Proc{{Kind: "hp", Freq: 3000}, {Kind: "decay", Tau: 0.3}}}}})
	})
	for _, d := range doc.Pattern {
		p, err := d.Pattern()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ae.DefinePattern(p); err != nil {
			t.Fatal(err)
		}
	}
	back := doc.Song[0]
	tl, err := back.Timeline(PatternIDByName)
	if err != nil {
		t.Fatal(err)
	}
	heads := back.Heads()
	out, err := ae.RenderBars(tl, heads, back.Root, back.ScaleID(), back.Chords, 1, []InstrumentType{InstrRide})
	if err != nil {
		t.Fatal(err)
	}
	beats := BeatStarts(heads)
	var tail []float64
	for _, s := range r.Bars[bar].Drums[InstrRide] {
		at := beats[bar*r.Meter.Beats()+s.Pos/r.Meter.Beat()] + s.Pos%r.Meter.Beat()*SamplesPerStep(heads[bar].Tempo(s.Pos/r.Meter.Beat()))
		var e float64
		for _, v := range out[at+AudioSampleRate*3/10 : at+AudioSampleRate*8/10] {
			e += v * v
		}
		tail = append(tail, e)
	}
	if len(tail) != 2 || tail[0] == 0 || tail[1] > 1e-4*tail[0] {
		t.Errorf("past 0.3 s the ringing crash and the cut one sound %v, want the cut one 40 dB quieter", tail)
	}
}

// TestACymbalPlaysAsLoudAsHeard: lone rides, or crashes where one is told, struck at a
// gain of their registered sound's own take move from the line's velocity by that gain
// over the recording's mean power against a rip's song's, a ringing one by its ring and
// short ones by their strokes' median where four are read, down 12 dB at most and never
// up; three short ones keep the line's velocity
func TestACymbalPlaysAsLoudAsHeard(t *testing.T) {
	for _, drum := range []InstrumentType{InstrRide, InstrCrash} {
		cymbalLoudness(t, drum)
	}
}

func cymbalLoudness(t *testing.T, drum InstrumentType) {
	ResetRegistries()
	t.Cleanup(ResetRegistries)
	cym := &SoundDef{Name: drum.String(), Duration: 1, Norm: 0.8, Variants: 1, Layer: []Layer{
		{Source: Source{Kind: "noise"}, Chain: []Proc{{Kind: "hp", Freq: 3000}, {Kind: "decay", Tau: 0.3}}}}}
	if _, err := RegisterSound(cym); err != nil {
		t.Fatal(err)
	}
	take, err := RenderHit(cym, SoundShape{}, 1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	y := resample(take, AudioSampleRate, RipRate)
	const n, ring = 1200, 900
	for _, c := range []struct {
		gain   float64 // of the take, in dB
		shorts []int   // the frames struck short, before the ringing one's
		moves  bool    // whether the short ones move
	}{
		{-14, nil, false}, {12, nil, false}, {-40, nil, false},
		{-14, []int{100, 260, 420, 580}, true}, {-14, []int{100, 260, 420}, false},
	} {
		g := math.Pow(10, c.gain/20)
		x := cymbalTake(n)
		rng := rand.New(rand.NewSource(2))
		for i, v := range y {
			x[ring*RipHop+i] += g * v
		}
		for _, at := range c.shorts {
			for i := range y[:int(ringStroke*RipRate)] {
				x[at*RipHop+i] += g * y[i]
			}
			for i := (at - 26) * RipHop; i < at*RipHop+RipRate/2; i++ { // the wash of a hit before, falling under it
				x[i] += 0.01 * rng.NormFloat64() * math.Exp(-float64(i-(at-26)*RipHop)/RipRate/0.15)
			}
		}
		var mean float64
		for _, v := range x {
			mean += v * v / float64(len(x))
		}
		moved := min(max(c.gain+10*math.Log10(math.Pow(10, ripPlays/10)/mean), cymbalFloor), 0)
		f := cymbalFrames(n, framesBy(20, n, 40), append(slices.Clone(c.shorts), ring), nil)
		if drum == InstrCrash {
			f.Cymbals = [len(RipCymbals)][]float64{slices.Repeat([]float64{0.9}, n), slices.Repeat([]float64{0.1}, n), slices.Repeat([]float64{0.1}, n)}
		}
		r, err := framesRip(Ripper{}, f, x, false)
		if err != nil {
			t.Fatal(err)
		}
		var vels []float64
		for _, h := range r.Hits() {
			if h.Drum == drum {
				vels = append(vels, h.Vel)
			}
		}
		for i, v := range vels {
			want := 0.0
			if i == len(vels)-1 || c.moves {
				want = moved
			}
			if len(vels) != len(c.shorts)+1 || math.Abs(20*math.Log10(v)-want) > 0.5 {
				t.Errorf("%s at %+g dB, %d short: velocities %v, want %.3f for those moved", drum, c.gain, len(c.shorts), vels, math.Pow(10, moved/20))
				break
			}
		}
	}
}

// TestAResampleIsItsTapsSums: each sample out is the low-pass's sums over the
// recording at the two input samples about it, to the bit, whatever rates, lengths
// and blocks, a whole ratio's passed over or not
func TestAResampleIsItsTapsSums(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	long := make([]float64, 3000)
	for i := range long {
		long[i] = 2*rng.Float64() - 1
	}
	for _, rates := range [][2]int{{44100, 22050}, {2, 1}, {48000, 22050}, {66150, 22050}, {22050, 44100}} {
		from, to := rates[0], rates[1]
		for _, n := range []int{0, 1, 2, 15, 16, 31, 32, 40, 41, 97, 3000} {
			x, h := long[:n], newResampler(from, to)
			y := slices.Clone(x)
			for i := range y {
				if h.h == nil {
					break
				}
				var acc float64
				for k, c := range h.h {
					if j := i + k - resampleTaps/2; j >= 0 && j < n {
						acc += c * x[j]
					}
				}
				y[i] = acc / h.sum
			}
			ratio := float64(from) / float64(to)
			want := make([]float64, int(float64(n)/ratio))
			for o := range want {
				pos := float64(o) * ratio
				j := int(pos)
				if want[o] = y[j]; j+1 < n {
					want[o] = y[j]*(1-(pos-float64(j))) + y[j+1]*(pos-float64(j))
				}
			}
			for _, block := range []int{1, 7, 64, 3000} {
				r, got := newResampler(from, to), []float64(nil)
				for i := 0; i < n; i += block {
					got = r.write(got, x[i:min(i+block, n)])
				}
				if got = r.close(got); !slices.EqualFunc(got, want, func(a, b float64) bool { return math.Float64bits(a) == math.Float64bits(b) }) {
					t.Fatalf("%d samples from %d to %d in blocks of %d are not the taps' sums", n, from, to, block)
				}
			}
		}
	}
}

// TestABankCymbalIsReadOnceASound: a rip's reading of a registered cymbal is kept
// for the next rip's, and one registered in its place is read anew
func TestABankCymbalIsReadOnceASound(t *testing.T) {
	t.Cleanup(ResetRegistries)
	register := func(hz float64) {
		t.Helper()
		if _, err := RegisterSound(&SoundDef{Name: drumSoundNames[InstrCrash], Duration: 0.5, Chain: []Proc{{Kind: "hp", Freq: hz}}, Layer: []Layer{{Source: Source{Kind: "noise"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	register(4000)
	read := func() *cymbalRef { return newRingReader(nil, nil, 0, RipFrameSec).bankCymbal(InstrCrash) }
	first := read()
	if again := read(); first == nil || again != first {
		t.Fatal("one registered cymbal is read twice")
	}
	register(9000)
	if other := read(); other == first || slices.Equal(other.stroke[0], first.stroke[0]) {
		t.Error("a cymbal registered in another's place is read as the other")
	}
}
