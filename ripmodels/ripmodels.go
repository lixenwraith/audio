// Package ripmodels is the rip's learned front end: a frame model, a transformer
// over the band frames whose heads say, per frame, whether anything, which drum and
// what of no pitch struck, which pitches sound, are struck or let go and how hard,
// the note's wave, genes and family, a beat or a bar line there, and a notes model
// that may give the notes and what plays each. stapes' rip-train trains both.
package ripmodels

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"reflect"
	"runtime"
	"slices"
	"sync"

	"github.com/lixenwraith/audio"
	"github.com/lixenwraith/transformer"
)

// The heads a decoder reads, by name wherever a file lays them (heads)
const (
	HeadOnset    = "onset"    // anything struck or started at this frame
	HeadDrums    = "drums"    // kick, snare, hihat
	HeadPitch    = "pitch"    // each of the rip's pitches sounding
	HeadVoicing  = "voicing"  // any note sounding
	HeadWave     = "wave"     // the sounding note's wave, one score per VoiceWaves entry
	HeadVoice    = "voice"    // its voice genes
	HeadStrike   = "strike"   // each of the rip's pitches struck at this frame
	HeadRelease  = "release"  // each of the rip's pitches let go at this frame
	HeadVelocity = "velocity" // how hard each pitch struck at this frame was struck
	HeadFamily   = "family"   // what plays the highest note sounding, one score per RipFamilies entry
	HeadBeat     = "beat"     // a beat of the meter falls on this frame
	HeadDownbeat = "downbeat" // a bar line falls on this frame
	// HeadCents is a notes model's alone: where in its cell each pitch's sound sits,
	// in cells from the center, then the log of the error it states for each
	HeadCents = "cents"
	// A notes model's alone, what plays each pitch: a score for each family of
	// RipFamilies but unknown, one for each of VoiceWaves, and the voice's genes
	HeadPitchFamily = "pitchfamily"
	HeadPitchWave   = "pitchwave"
	HeadPitchVoice  = "pitchvoice"
	// HeadSure is the share a family must pass over a note to name it, a notes
	// model's: a head of no weights, the same at every frame, its trainer's measure
	HeadSure = "sure"
	// A frame model's after FrameSpec's, what is struck of no pitch, a drum's or
	// no drum's: something at this frame, and how hard; a file has both or neither
	HeadStruck    = "struck"
	HeadStruckVel = "struckvel"
	// A frame model's after those, a kit's pieces beside the drums' lines, each
	// struck at this frame: the trainer's PIECES (stapes' tool/rip-train), whose
	// names these must be; a file has all three or none
	HeadTom    = "tom"
	HeadHat    = "hat"
	HeadCymbal = "cymbal"
	// A frame model's after those, which cymbal is struck at this frame: the
	// trainer's CYMBALS; a file has all three or none
	HeadCrash = "crash"
	HeadRide  = "ride"
	HeadBell  = "bell"
	// A frame model's after those, a clap is struck at this frame: the trainer's CLAPS
	HeadClap = "clap"
)

// pieceHeads are the heads of a kit's pieces in audio.RipPieces' order, and
// cymbalHeads those of its cymbals in audio.RipCymbals'
var (
	pieceHeads  = [len(audio.RipPieces)]string{HeadTom, HeadHat, HeadCymbal}
	cymbalHeads = [len(audio.RipCymbals)]string{HeadCrash, HeadRide, HeadBell}
)

// Layout names the constant a weight file states the layout of the frames it was
// built for by, audio.RipLayout: a file of another layout, or of none, is refused
const Layout = "layout"

// layoutName is audio.RipLayout as a refusal names it
const layoutName = "315 bands three a semitone from G#0, a fine plane and a sharp one"

// FrameSpec is the frame model the trainer builds: its inputs, the piano's
// pitches, each plane's bands in dB in two channels, fine then sharp, or the PCEN
// planes after them in four (features), the twelve heads a weight file must hold
// by name wherever it lays them, and its layout. Its width, depth and window may
// differ, and a head the decoders do not read is ignored.
func FrameSpec() transformer.Config {
	var out []transformer.Head
	for _, h := range heads {
		if h.frameCore {
			out = append(out, h.of())
		}
	}
	return transformer.Config{
		Inputs: audio.RipBands + 1, Channels: 2, Dim: 256, Heads: 8, Layers: 4, FFN: 1024, Window: 64,
		Outputs: out, Constants: []transformer.Constant{{Name: Layout, Value: audio.RipLayout}},
	}
}

// NotesSpec is the notes model the trainer builds (PitchNet), a cell net over the
// piano's harmonic stack (stacked) whose cells are its pitches, which a weight
// file must match in its inputs, layout and the notes' core heads (heads); its
// other sizes may differ.
func NotesSpec() transformer.Config {
	n := audio.RipPiano.Len()
	scalars := make([]int, stackPlanes)
	for p := range scalars { // each plane's scalar ends its first channel
		scalars[p] = p*len(stackShifts)*(stackBins+1) + stackBins
	}
	cells := &transformer.Cells{Bins: stackBins, Reduce: 8, Wide: 16, WideTime: 3, WideFreq: 39, Cell: 32, CellTime: 7, CellFreq: 3,
		Stride: stackStride, Depth: 1, NearTime: 7, NearFreq: 3, First: 1, Read: n, Heads: 8, Regions: 16,
		Scalars: scalars, Frame: 64, FrameTime: 5, AgainTime: 9, Dilation: 2}
	return transformer.Config{
		Inputs: stackBins + 1, Channels: stackChannels,
		Outputs: []transformer.Head{named(HeadPitch), named(HeadStrike), named(HeadRelease), named(HeadVelocity), named(HeadCents),
			named(HeadPitchFamily), named(HeadPitchWave), named(HeadPitchVoice),
			named(HeadOnset), named(HeadDrums), named(HeadVoicing), named(HeadWave), named(HeadVoice), named(HeadSure)},
		Cells: cells, Constants: FrameSpec().Constants,
	}
}

// head is a head the decoders read: its values a pitch and its values a frame;
// whether a model over the harmonic stack gives it, in the frame model's place
// where that has one too; whether the frame model, or the notes once a model over
// the stack gives them, are refused without it; and what it is read with, all of
// it from one model or none
type head struct {
	name                 string
	per, frame           int
	stack                bool
	frameCore, notesCore bool
	with                 string
}

// heads is a row a head the decoders read. One added from now on is no core's:
// a file without it loads, and its decoder runs without it.
var heads = []head{
	{name: HeadOnset, frame: 1, frameCore: true},
	{name: HeadDrums, frame: int(audio.InstrClap), frameCore: true},
	{name: HeadPitch, per: 1, stack: true, frameCore: true, notesCore: true},
	{name: HeadVoicing, frame: 1, stack: true, frameCore: true, notesCore: true},
	{name: HeadWave, frame: len(audio.VoiceWaves), frameCore: true},
	{name: HeadVoice, frame: audio.VoiceGeneCount, frameCore: true},
	{name: HeadStrike, per: 1, stack: true, frameCore: true, notesCore: true},
	{name: HeadRelease, per: 1, stack: true, frameCore: true, notesCore: true},
	{name: HeadVelocity, per: 1, stack: true, frameCore: true, notesCore: true},
	{name: HeadFamily, frame: len(audio.RipFamilies), frameCore: true},
	{name: HeadBeat, frame: 1, frameCore: true},
	{name: HeadDownbeat, frame: 1, frameCore: true},
	{name: HeadStruck, frame: 1, with: "what is struck"},
	{name: HeadStruckVel, frame: 1, with: "what is struck"},
	{name: HeadTom, frame: 1, with: "a kit's pieces"},
	{name: HeadHat, frame: 1, with: "a kit's pieces"},
	{name: HeadCymbal, frame: 1, with: "a kit's pieces"},
	{name: HeadCrash, frame: 1, with: "which cymbal"},
	{name: HeadRide, frame: 1, with: "which cymbal"},
	{name: HeadBell, frame: 1, with: "which cymbal"},
	{name: HeadClap, frame: 1},
	{name: HeadCents, per: 2, stack: true}, // a probe's notes model has none, and rips as its start did
	{name: HeadPitchFamily, per: len(audio.RipFamilies) - 1, stack: true, notesCore: true},
	{name: HeadPitchWave, per: len(audio.VoiceWaves), stack: true, notesCore: true},
	{name: HeadPitchVoice, per: audio.VoiceGeneCount, stack: true, notesCore: true},
	{name: HeadSure, frame: 1, stack: true, notesCore: true},
}

// of is the head as a weight file names it
func (h head) of() transformer.Head {
	return transformer.Head{Name: h.name, Size: h.per*audio.RipPiano.Len() + h.frame}
}

// named is the head of that name as a weight file names it
func named(name string) transformer.Head {
	return heads[slices.IndexFunc(heads, func(h head) bool { return h.name == name })].of()
}

// rowHeads are the heads a judge's row reads (audio.RipRowVersion), of the notes
// and of the frame model: the planes it lays and the notes it is read against
var rowHeads = [2][]string{{HeadPitch, HeadStrike, HeadRelease, HeadVelocity, HeadCents}, {HeadOnset}}

// FrontEnd hears with its models, the frame model first, each head read from
// the one model that gives it (New)
type FrontEnd struct {
	Models []*transformer.Model
	// Ahead is the seconds a frame of an Ear waits for those after it before the
	// frame model hears it, when under its reach: its blocks share the wait, and
	// its heads are no longer Hear's. Zero waits the reach.
	Ahead float64
	// Weights names what a judge's row is read through (audio.LoadRipJudge): the
	// digests of the heads it reads, which New sets, and the checksum the file of
	// the model that gives the notes ends in, which Load sets
	Weights audio.RipWeights
	from    map[string]int // the model each head given is read from
	stack   []bool         // whether each model hears the harmonic stack
	alone   *FrontEnd      // the frame model's alone, where others give heads: what hears a lifted recording's kit (Hear)
}

// Load reads the frame model's weight file and any others', and checks they
// hear and say what the rip expects (New).
func Load(frame io.Reader, others ...io.Reader) (*FrontEnd, error) {
	models, sums := make([]*transformer.Model, 1+len(others)), make([]uint64, 1+len(others))
	for i, r := range append([]io.Reader{frame}, others...) {
		t := &tail{r: r}
		m, err := transformer.Load(t)
		if err != nil {
			if i > 0 {
				return nil, fmt.Errorf("model %d: %w", i+1, err)
			}
			return nil, err
		}
		models[i], sums[i] = m, binary.LittleEndian.Uint64(t.last[:])
	}
	fe, err := New(models[0], models[1:]...)
	if err != nil {
		return nil, err
	}
	fe.Weights.NotesSum = sums[fe.from[HeadPitch]]
	return fe, nil
}

// tail reads through r and keeps the last eight bytes read, the checksum a
// weight file ends in
type tail struct {
	r    io.Reader
	last [8]byte
}

func (t *tail) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if k := min(n, len(t.last)); k > 0 {
		copy(t.last[:], t.last[k:])
		copy(t.last[len(t.last)-k:], p[n-k:n])
	}
	return n, err
}

// New wraps a frame model and any others, each head read from the one model
// that gives it: the frame model's own, or a model's over the harmonic stack in
// their place where one gives the notes. It refuses a model whose file states no
// layout or another, one that hears neither the band frames nor the stack, a
// frame model that hears the stack or lacks one of FrameSpec's heads by name, two
// models that give one head, a head given of another size, a head of a set read
// together without the rest of it, and notes that lack one of their core.
func New(frame *transformer.Model, others ...*transformer.Model) (*FrontEnd, error) {
	models := append([]*transformer.Model{frame}, others...)
	fe := &FrontEnd{Models: models, from: map[string]int{}, stack: make([]bool, len(models))}
	names := make([]string, len(models))
	for i, m := range models {
		names[i] = fmt.Sprintf("model %d", i+1)
		c := m.Config()
		bands := c.Inputs == audio.RipBands+1 && (c.Channels == 2 || c.Channels == 4)
		switch {
		case i == 0 && !bands:
			return nil, fmt.Errorf("ripmodels: frame model reads %d inputs in %d channels, want %d in two, each plane's bands in dB over its level and the level, fine then sharp, or four, then each plane's PCEN and their mean", c.Inputs, c.Channels, audio.RipBands+1)
		case i == 0:
			names[i] = "frame model"
		case c.Inputs == stackBins+1 && c.Channels == stackChannels:
			if fe.stack[i] = true; !slices.Contains(fe.stack[:i], true) {
				names[i] = "notes model"
			}
		case !bands:
			return nil, fmt.Errorf("ripmodels: %s reads %d inputs in %d channels, neither the band frames' %d in two or four nor the harmonic stack's %d in %d", names[i], c.Inputs, c.Channels, audio.RipBands+1, stackBins+1, stackChannels)
		}
		switch v, ok := c.Constant(Layout); {
		case !ok:
			return nil, fmt.Errorf("ripmodels: the %s's file states no frame layout, these frames are layout %d (%s)", names[i], audio.RipLayout, layoutName)
		case v != audio.RipLayout:
			return nil, fmt.Errorf("ripmodels: the %s's file states frame layout %g, these frames are layout %d (%s)", names[i], v, audio.RipLayout, layoutName)
		}
	}
	stacked := slices.Contains(fe.stack, true)
	sized := func(i int, h head) (bool, error) { // whether model i names h, and of its size
		k := slices.IndexFunc(models[i].Config().Outputs, func(o transformer.Head) bool { return o.Name == h.name })
		if k < 0 {
			return false, nil
		}
		if got := models[i].Config().Outputs[k].Size; got != h.of().Size {
			return true, fmt.Errorf("ripmodels: %s has no head %q of %d, its is of %d", names[i], h.name, h.of().Size, got)
		}
		return true, nil
	}
	for _, h := range heads {
		if has, err := sized(0, h); h.frameCore && (err != nil || !has) {
			return nil, cmp.Or(err, fmt.Errorf("ripmodels: frame model has no head %q of %d", h.name, h.of().Size))
		}
		for i := range models {
			if fe.stack[i] != (h.stack && stacked) { // a model of the other side's is read for none of it
				continue
			}
			if has, err := sized(i, h); err != nil {
				return nil, err
			} else if !has {
				continue
			}
			if was, ok := fe.from[h.name]; ok {
				return nil, fmt.Errorf("ripmodels: the %s and %s both give head %q", names[was], names[i], h.name)
			}
			fe.from[h.name] = i
		}
		if _, ok := fe.from[h.name]; h.notesCore && stacked && !ok {
			return nil, fmt.Errorf("ripmodels: no model over the harmonic stack gives head %q of %d", h.name, h.of().Size)
		}
	}
	with := map[string]int{} // the model each set of heads read together is read from: its first given head's
	for _, h := range heads {
		if i, ok := fe.from[h.name]; ok && h.with != "" {
			if _, seen := with[h.with]; !seen {
				with[h.with] = i
			}
		}
	}
	for _, h := range heads {
		at, set := with[h.with]
		if i, ok := fe.from[h.name]; set && (!ok || i != at) {
			return nil, fmt.Errorf("ripmodels: %s has no head %q of %d: %s is read from one model or from none", names[at], h.name, h.of().Size, h.with)
		}
	}
	if i, ok := fe.from[HeadSure]; ok {
		if lo, hi := sureSpread(models[i]); lo != hi {
			return nil, fmt.Errorf("ripmodels: %s's %q head says %g to %g as what it hears changes; the trainer's export writes its row zero, the measure its bias", names[i], HeadSure, lo, hi)
		}
	}
	var err error
	if fe.Weights.Notes, err = fe.digest(rowHeads[0]); err == nil {
		fe.Weights.Frame, err = fe.digest(rowHeads[1])
	}
	if len(models) > 1 && err == nil {
		fe.alone, _ = New(frame) // none where the frame model cannot hear alone: fe hears the kit
	}
	return fe, err
}

// digest is what the heads of names that the models give read
// (transformer.Model.Digest): one model's digest of those it gives, and of
// several each one's digest in their order through FNV-1a 64
func (fe *FrontEnd) digest(names []string) (uint64, error) {
	var sums []uint64
	for i, m := range fe.Models {
		var given []string
		for _, name := range names {
			if at, ok := fe.from[name]; ok && at == i {
				given = append(given, name)
			}
		}
		if len(given) == 0 {
			continue
		}
		d, err := m.Digest(given...)
		if err != nil {
			return 0, err
		}
		sums = append(sums, d)
	}
	if len(sums) == 1 {
		return sums[0], nil
	}
	h := fnv.New64a()
	for _, d := range sums {
		h.Write(binary.LittleEndian.AppendUint64(nil, d))
	}
	return h.Sum64(), nil
}

// Gives says whether a head by that name is read, from whichever model gives it:
// frames kept before a head was read lack it
func (fe *FrontEnd) Gives(head string) bool {
	_, ok := fe.from[head]
	return ok
}

// gives says whether model i gives any head the decoders read
func (fe *FrontEnd) gives(i int) bool {
	for _, at := range fe.from {
		if at == i {
			return true
		}
	}
	return false
}

// sureSpread is the least and the most a model's sure head says over a probe of
// frames unlike each other, one number where its row is zero as the export
// writes it
func sureSpread(notes *transformer.Model) (lo, hi float32) {
	probe := make([][]float32, 4)
	for t := range probe {
		probe[t] = make([]float32, notes.Config().Channels*notes.Config().Inputs)
		for i := range probe[t] {
			probe[t][i] = float32(math.Sin(float64((t + 1) * (i + 1))))
		}
	}
	for t, out := range notes.Forward(probe) {
		v := notes.Slice(out, HeadSure)[0]
		if t == 0 {
			lo, hi = v, v
		}
		lo, hi = min(lo, v), max(hi, v)
	}
	return lo, hi
}

// Hear hears a recording through the ear (Ear) a step at a time, every frame
// scaled by the recording's loudest sample, read first, but where RipLift lifts a
// passage to its own, and each model waiting its reach, so each head is what the
// model gives over the whole; each step's heads are read into the frames and let
// go, so neither the stack nor a model's outputs are held for the whole recording.
func (fe *FrontEnd) Hear(x []float64, rate int, _ audio.RipParams) (*audio.RipFrames, error) {
	return fe.hearing(audio.Resample(x, rate, audio.RipRate), fe.all()), nil
}

// HearHalf is Hear's frames where kept is the same recording's through a front end
// whose models are fe's but model own: own alone hears, and what every other model
// gives is taken from kept, the same to the bit. It refuses frames of another
// length or range of pitches, and one model that hears all there is.
func (fe *FrontEnd) HearHalf(x []float64, rate, own int, kept *audio.RipFrames) (*audio.RipFrames, error) {
	if own < 0 || own >= len(fe.Models) || !fe.gives(own) || len(fe.Models) < 2 {
		return nil, fmt.Errorf("ripmodels: no model %d hears beside another", own+1)
	}
	x = audio.Resample(x, rate, audio.RipRate)
	if n := (len(x) + audio.RipHop - 1) / audio.RipHop; len(kept.Flux) != n || kept.Range != audio.RipPiano {
		return nil, fmt.Errorf("ripmodels: %d frames kept over keys %d to %d, and the recording has %d over %d to %d", len(kept.Flux), kept.Range.Min, kept.Range.Max, n, audio.RipPiano.Min, audio.RipPiano.Max)
	}
	models := make([]bool, len(fe.Models))
	models[own] = true
	f := fe.hearing(x, models)
	fe.take(f, kept, func(i int) bool { return i != own })
	return f, nil
}

// all is every model hearing
func (fe *FrontEnd) all() []bool {
	return slices.Repeat([]bool{true}, len(fe.Models))
}

// hearing is x's frames, x at RipRate, by the models named, a head of another's empty
func (fe *FrontEnd) hearing(x []float64, models []bool) *audio.RipFrames {
	lift := audio.RipLift(x)
	if lift == nil {
		return fe.hear(x, nil, models)
	}
	if !models[0] { // what is struck is the frame model's
		return fe.hear(x, lift, models)
	}
	// its drums at the recording's own level, as a kit plays under the rest: the
	// frame model's heads alone, heard beside the lifted hearing where it may
	var whole *audio.RipFrames
	var wg sync.WaitGroup
	kit := func() {
		by := cmp.Or(fe.alone, fe)
		whole = by.hear(x, nil, by.all())
	}
	if side() {
		wg.Go(kit)
	} else {
		kit()
	}
	f := fe.hear(x, lift, models)
	wg.Wait()
	f.Onset, f.Struck, f.StruckVel, f.Pieces, f.Cymbals, f.Clap = whole.Onset, whole.Struck, whole.StruckVel, whole.Pieces, whole.Cymbals, whole.Clap
	return f
}

// fields are the frames' by the head each is read from (readInto): what one model
// gives of a pair's
var fields = []struct {
	head string
	take func(to, from *audio.RipFrames)
}{
	{HeadOnset, func(to, from *audio.RipFrames) { to.Flux = from.Flux }},
	{HeadDrums, func(to, from *audio.RipFrames) { to.Onset = from.Onset }},
	{HeadPitch, func(to, from *audio.RipFrames) {
		to.Salience, to.Chroma, to.BassChroma = from.Salience, from.Chroma, from.BassChroma
	}},
	{HeadWave, func(to, from *audio.RipFrames) { to.Wave = from.Wave }},
	{HeadVoice, func(to, from *audio.RipFrames) { to.Voice = from.Voice }},
	{HeadStrike, func(to, from *audio.RipFrames) { to.Strike = from.Strike }},
	{HeadRelease, func(to, from *audio.RipFrames) { to.Release = from.Release }},
	{HeadVelocity, func(to, from *audio.RipFrames) { to.Velocity = from.Velocity }},
	{HeadFamily, func(to, from *audio.RipFrames) { to.Family = from.Family }},
	{HeadBeat, func(to, from *audio.RipFrames) { to.Beat = from.Beat }},
	{HeadDownbeat, func(to, from *audio.RipFrames) { to.Downbeat = from.Downbeat }},
	{HeadStruck, func(to, from *audio.RipFrames) { to.Struck, to.StruckVel = from.Struck, from.StruckVel }},
	{HeadTom, func(to, from *audio.RipFrames) { to.Pieces = from.Pieces }},
	{HeadCrash, func(to, from *audio.RipFrames) { to.Cymbals = from.Cymbals }},
	{HeadClap, func(to, from *audio.RipFrames) { to.Clap = from.Clap }},
	{HeadCents, func(to, from *audio.RipFrames) { to.Cents, to.CentsError = from.Cents, from.CentsError }},
	{HeadPitchFamily, func(to, from *audio.RipFrames) { to.VoiceAt, to.Voices = from.VoiceAt, from.Voices }},
	{HeadSure, func(to, from *audio.RipFrames) { to.Sure = from.Sure }},
}

// take sets the fields of to that the models of give are read into to from's
func (fe *FrontEnd) take(to, from *audio.RipFrames, of func(model int) bool) {
	for _, f := range fields {
		if i, ok := fe.from[f.head]; ok && of(i) {
			f.take(to, from)
		}
	}
}

// Print is what model i gives of a fixed second of sound, summed: two front ends
// that print alike hear with one model by one arithmetic, whatever file or build
// each is of
func (fe *FrontEnd) Print(i int) [sha256.Size]byte {
	x, noise := make([]float64, audio.RipRate), uint32(1)
	for t := range x { // three notes struck a third of a second apart over a hiss that dies away
		at := float64(t%(audio.RipRate/3)) / audio.RipRate
		noise = noise*1664525 + 1013904223
		x[t] = 0.3*math.Exp(-6*at)*math.Sin(2*math.Pi*110*float64(1+3*t/audio.RipRate)*at) + 0.1*math.Exp(-30*at)*(float64(noise)/(1<<31)-1)
	}
	models := make([]bool, len(fe.Models))
	models[i] = true
	var f audio.RipFrames
	fe.take(&f, fe.hear(x, nil, models), func(m int) bool { return m == i })
	return sha256.Sum256(printed(&f))
}

// printed is frames as Print sums them, %v's form of a RipFrames, each float's
// shortest, which is its bits': but for a clap's field where no head fills it, so a
// model prints as it did before frames had one
func printed(f *audio.RipFrames) []byte {
	v, b := reflect.ValueOf(f).Elem(), []byte("&{")
	for i := range v.NumField() {
		if v.Type().Field(i).Name == "Clap" && f.Clap == nil {
			continue
		}
		if i > 0 {
			b = append(b, ' ')
		}
		b = fmt.Appendf(b, "%v", v.Field(i))
	}
	return append(b, '}')
}

// side is whether a hearing's parts run side by side: where more than one
// goroutine may run at once
func side() bool { return runtime.GOMAXPROCS(0) > 1 }

// hear is x's frames by the models named, x at RipRate, each scaled by the loudest
// sample less its lift
func (fe *FrontEnd) hear(x, lift []float64, models []bool) *audio.RipFrames {
	e := fe.newEar(0, false)
	for i := range e.models {
		if !models[i] {
			e.models[i] = nil
		}
	}
	for _, v := range x {
		e.peak = max(e.peak, math.Abs(v))
	}
	if lift != nil {
		e.scales = make([]float64, len(lift))
		for t, g := range lift {
			e.scales[t] = e.peak * math.Pow(10, -g/20)
		}
	}
	f := fe.frames((len(x) + audio.RipHop - 1) / audio.RipHop)
	e.feed(x, func(outs [][][]float32) { fe.readInto(f, outs) })
	fe.readInto(f, e.end())
	return f
}

// pcen says whether the models that hear read the PCEN planes: one over the stack,
// which stacks all four, or over the band frames in four channels
func (e *ear) pcen() bool {
	for i, m := range e.fe.Models {
		if e.models[i] != nil && (e.fe.stack[i] || m.Config().Channels == 4) {
			return true
		}
	}
	return false
}

// planes is each frame of features as a model over the band frames reads it, in
// its channels
func planes(m *transformer.Model, in [][]float32) [][]float32 {
	cfg := m.Config()
	planes := make([][]float32, len(in))
	for t, f := range in {
		planes[t] = f[:cfg.Inputs*max(cfg.Channels, 1)]
	}
	return planes
}

// frames is frames with room for n in each field the models fill, and none
func (fe *FrontEnd) frames(n int) *audio.RipFrames {
	rg := audio.RipPiano
	f := &audio.RipFrames{Hop: audio.RipFrameSec, Range: rg, Flux: make([]float64, 0, n),
		Salience:   make([]float32, 0, n*rg.Len()),
		Strike:     make([]float32, 0, n*rg.Len()),
		Release:    make([]float32, 0, n*rg.Len()),
		Velocity:   make([]float32, 0, n*rg.Len()),
		Chroma:     make([][12]float64, 0, n),
		BassChroma: make([][12]float64, 0, n),
		Wave:       make([]float32, 0, n*len(audio.VoiceWaves)),
		Voice:      make([]float32, 0, n*audio.VoiceGeneCount),
		Family:     make([]float32, 0, n*len(audio.RipFamilies)),
		Beat:       make([]float64, 0, n), Downbeat: make([]float64, 0, n)}
	for d := range f.Onset {
		f.Onset[d] = make([]float64, 0, n)
	}
	if n == 0 {
		return f
	}
	if _, ok := fe.from[HeadStruck]; ok {
		f.Struck, f.StruckVel = make([]float64, 0, n), make([]float64, 0, n)
	}
	if _, ok := fe.from[HeadTom]; ok {
		for k := range f.Pieces {
			f.Pieces[k] = make([]float64, 0, n)
		}
	}
	if _, ok := fe.from[HeadCrash]; ok {
		for k := range f.Cymbals {
			f.Cymbals[k] = make([]float64, 0, n)
		}
	}
	if _, ok := fe.from[HeadClap]; ok {
		f.Clap = make([]float64, 0, n)
	}
	if _, ok := fe.from[HeadCents]; ok {
		f.Cents, f.CentsError = make([]float32, 0, n*rg.Len()), make([]float32, 0, n*rg.Len())
	}
	if _, ok := fe.from[HeadPitchFamily]; ok {
		f.VoiceAt, f.Voices = make([]uint8, 0, n*audio.RipVoiceCells), make([]uint8, 0, n*audio.RipVoiceCells*audio.RipVoiceSize)
	}
	return f
}

// readInto appends to f the frames each model's outputs say, none for one that did not
// hear, each head read from the model that gives it: the onset and drum scores as strengths, the pitch scores as
// salience and chroma, the wave scores and voice genes, and where a model gives them
// the strikes, releases, velocities, family shares, beat, downbeat, what is struck, a
// kit's pieces, which cymbal, a clap, cents and what plays each pitch
func (fe *FrontEnd) readInto(f *audio.RipFrames, outs [][][]float32) {
	given := func(name string) bool {
		i, ok := fe.from[name]
		return ok && outs[i] != nil
	}
	// head is a head's scores at frame t; nil for none
	head := func(name string, t int) []float32 {
		if !given(name) {
			return nil
		}
		i := fe.from[name]
		return fe.Models[i].Slice(outs[i][t], name)
	}
	n, rg := 0, audio.RipPiano
	for _, o := range outs {
		n = max(n, len(o))
	}
	per := []struct {
		head string
		into *[]float32
	}{{HeadStrike, &f.Strike}, {HeadRelease, &f.Release}, {HeadVelocity, &f.Velocity}}
	flux, pitch, beat, down := given(HeadOnset), given(HeadPitch), given(HeadBeat), given(HeadDownbeat)
	struck, pieces, which, cents, told := given(HeadStruck), given(HeadTom), given(HeadCrash), given(HeadCents), given(HeadPitchFamily)
	if given(HeadSure) && n > 0 {
		f.Sure = float64(head(HeadSure, 0)[0])
	}
	for t := range n {
		if flux {
			f.Flux = append(f.Flux, sigmoid(head(HeadOnset, t)[0]))
		}
		for d, v := range head(HeadDrums, t) {
			f.Onset[d] = append(f.Onset[d], sigmoid(v))
		}
		var chroma, bass [12]float64
		for i, v := range head(HeadPitch, t) {
			s := sigmoid(v)
			f.Salience = append(f.Salience, float32(s))
			midi := rg.Min + i
			chroma[midi%12] += s
			if midi < audio.RipBassTop {
				bass[midi%12] += s
			}
		}
		if pitch {
			f.Chroma, f.BassChroma = append(f.Chroma, chroma), append(f.BassChroma, bass)
		}
		for _, v := range head(HeadWave, t) {
			f.Wave = append(f.Wave, v)
		}
		for _, v := range head(HeadVoice, t) {
			f.Voice = append(f.Voice, float32(sigmoid(v)))
		}
		for _, h := range per {
			for _, v := range head(h.head, t) {
				*h.into = append(*h.into, float32(sigmoid(v)))
			}
		}
		if family := head(HeadFamily, t); family != nil {
			f.Family = appendSoftmax(f.Family, family)
		}
		if beat {
			f.Beat = append(f.Beat, sigmoid(head(HeadBeat, t)[0]))
		}
		if down {
			f.Downbeat = append(f.Downbeat, sigmoid(head(HeadDownbeat, t)[0]))
		}
		if struck {
			f.Struck, f.StruckVel = append(f.Struck, sigmoid(head(HeadStruck, t)[0])), append(f.StruckVel, sigmoid(head(HeadStruckVel, t)[0]))
		}
		if pieces {
			for k, name := range pieceHeads {
				f.Pieces[k] = append(f.Pieces[k], sigmoid(head(name, t)[0]))
			}
		}
		if which {
			for k, name := range cymbalHeads {
				f.Cymbals[k] = append(f.Cymbals[k], sigmoid(head(name, t)[0]))
			}
		}
		for _, v := range head(HeadClap, t) {
			f.Clap = append(f.Clap, sigmoid(v))
		}
		if cents {
			c := head(HeadCents, t)
			for i, v := range c[:rg.Len()] {
				f.Cents = append(f.Cents, 100*v)
				f.CentsError = append(f.CentsError, float32(100*math.Exp(float64(c[rg.Len()+i]))))
			}
		}
		if told {
			f.VoiceAt, f.Voices = appendVoices(f.VoiceAt, f.Voices, head(HeadPitch, t), head(HeadPitchFamily, t), head(HeadPitchWave, t), head(HeadPitchVoice, t))
		}
	}
}

// appendVoices appends a frame's RipVoiceCells most salient pitches, the most
// salient first, and what the heads say plays each as bytes of 255 a whole:
// the family scores' softmax, the wave scores' and each gene's sigmoid. A
// head's scores lie value by value, each value's pitches in turn.
func appendVoices(at, to []uint8, pitch, family, wave, voice []float32) ([]uint8, []uint8) {
	var top [audio.RipVoiceCells]int
	for i := range pitch { // an insertion into the cells kept, the earlier of two alike first
		k := min(i, len(top))
		for ; k > 0 && pitch[i] > pitch[top[k-1]]; k-- {
			if k < len(top) {
				top[k] = top[k-1]
			}
		}
		if k < len(top) {
			top[k] = i
		}
	}
	var shares []float32
	for _, cell := range top {
		at = append(at, uint8(cell))
		for _, h := range [][]float32{family, wave} {
			shares = shares[:0]
			for i := cell; i < len(h); i += len(pitch) {
				shares = append(shares, h[i])
			}
			n := len(shares)
			shares = appendSoftmax(shares, shares)
			for _, v := range shares[n:] {
				to = append(to, uint8(math.Round(255*float64(v))))
			}
		}
		for i := cell; i < len(voice); i += len(pitch) {
			to = append(to, uint8(math.Round(255*sigmoid(voice[i]))))
		}
	}
	return at, to
}

// earStep is the seconds of frames the ear gives at a time
const earStep = 0.5

// Ear hears a recording as it plays, each frame through each model once
// (transformer's Stream): a step of frames is given once the frames the models
// read after them are in, the frame model's reach or fe.Ahead, and each model's
// over the harmonic stack at least, each scaled by the loudest sample heard when
// it came, alike whatever the blocks; asked for the spectrum, each has its mel
// bands.
func (fe *FrontEnd) Ear(_ audio.RipParams, spectrum bool) (audio.RipEar, error) {
	return fe.newEar(fe.Ahead, spectrum), nil
}

// newEar is an ear whose frame model waits ahead seconds when under its reach,
// its reach at zero, and each model over the stack its own
func (fe *FrontEnd) newEar(ahead float64, spectrum bool) *ear {
	e := &ear{fe: fe, bands: audio.NewBandStream(), step: int(math.Round(earStep / audio.RipFrameSec)), ahead: fe.Models[0].Reach(),
		models: make([]*heard, len(fe.Models)), side: side()}
	if spectrum {
		e.mel = audio.NewMelStream()
	}
	if ahead > 0 {
		e.ahead = min(e.ahead, int(math.Round(ahead/audio.RipFrameSec)))
	}
	for i, m := range fe.Models {
		if fe.gives(i) && fe.stack[i] {
			e.ahead = max(e.ahead, m.Reach())
		}
	}
	for i, m := range fe.Models {
		switch {
		case !fe.gives(i):
		case fe.stack[i]:
			e.models[i] = &heard{s: m.Stream(m.Reach())}
		default:
			e.models[i] = &heard{s: m.Stream(e.ahead)}
		}
	}
	return e
}

// ear is a FrontEnd hearing as a recording plays
type ear struct {
	fe      *FrontEnd
	bands   *audio.BandStream
	n       int         // samples heard
	peak    float64     // the loudest of them, or the recording's where Hear sets it first
	scales  []float64   // each frame's scale where Hear lifts a passage, nil for peak's
	fresh   [][]float64 // the frames no model has taken: each band's energy, the samples as they are
	avg     []float64   // the bands' PCEN average before them, against avgPeak; nil at the start
	avgPeak float64
	// frames the models have taken, the next to give, the frames a frame waits
	// for before it is given, and the frames given at once
	taken, next, ahead, step int
	models                   []*heard // each model's that gives a head, nil for one that gives none
	side                     bool     // whether the models hear a step side by side, the next step's bands made meanwhile
	// the spectrum's stream when asked, and its frames' mel bands not yet given
	mel      *audio.MelStream
	spectrum []float32
}

// heard is a model's stream and its outputs not yet given
type heard struct {
	s   *transformer.Stream
	out [][]float32
}

// take runs frames through the stream, the last of the recording when end
func (h *heard) take(frames [][]float32, end bool) {
	if h.out = append(h.out, h.s.Write(frames)...); end {
		h.out = append(h.out, h.s.Close()...)
	}
}

// give hands over the outputs of the next n frames
func (h *heard) give(n int) [][]float32 {
	out := h.out[:n:n]
	h.out = h.out[n:]
	return out
}

// Hear takes the next samples at RipRate and returns the frames heard, each step
// as soon as the samples that finish the frames it waits for are in
func (e *ear) Hear(x []float64) (*audio.RipFrames, error) {
	outs := make([][][]float32, len(e.models))
	e.feed(x, func(step [][][]float32) {
		for i, o := range step {
			outs[i] = append(outs[i], o...)
		}
	})
	return e.give(outs), nil
}

// Close hears the frames left, the recording's end after them
func (e *ear) Close() (*audio.RipFrames, error) {
	return e.give(e.end()), nil
}

// feed takes samples at RipRate and hands each step's outputs to took once the
// samples that finish the frames it waits for are in: the band frames of a step
// are made while the models hear the step before
func (e *ear) feed(x []float64, took func([][][]float32)) {
	var heard func() [][][]float32 // the step the models are hearing
	for {
		k := min(max(e.ready()-e.n, 0), len(x))
		e.write(x[:k])
		x = x[k:]
		if heard != nil {
			took(heard())
			heard = nil
		}
		if e.n < e.ready() {
			return
		}
		heard = e.hear(e.next+e.step, false)
	}
}

// end is the outputs of the frames left, the recording's end after them
func (e *ear) end() [][][]float32 {
	e.fresh = append(e.fresh, e.bands.Close()...)
	if e.mel != nil {
		e.addSpectrum(e.mel.Close())
	}
	return e.hear(e.taken+len(e.fresh), true)()
}

// give is the frames the models' outputs say, with their spectrum when asked
func (e *ear) give(outs [][][]float32) *audio.RipFrames {
	f := e.fe.frames(len(outs[0]))
	e.fe.readInto(f, outs)
	if e.mel != nil {
		n := len(outs[0]) * audio.RipMelBands
		f.Spectrum, e.spectrum = e.spectrum[:n:n], e.spectrum[n:]
	}
	return f
}

// ready is the samples heard once the frames the next step waits for are in
func (e *ear) ready() int {
	return (e.next+e.step+e.ahead-1)*audio.RipHop + audio.RipBandsAhead
}

// write takes samples into the band frames, the spectrum's when asked, and the
// loudest sample
func (e *ear) write(x []float64) {
	for _, v := range x {
		e.peak = max(e.peak, math.Abs(v))
	}
	e.n += len(x)
	e.fresh = append(e.fresh, e.bands.Write(x)...)
	if e.mel != nil {
		e.addSpectrum(e.mel.Write(x))
	}
}

// addSpectrum queues mel frames until their frames are given; a mel frame is in
// before its band frame is
func (e *ear) addSpectrum(frames [][]float64) {
	for _, row := range frames {
		for _, v := range row {
			e.spectrum = append(e.spectrum, float32(v))
		}
	}
}

// scaled is energies as BandFrames gives them, their samples against peak
func scaled(e [][]float64, peak float64) [][]float32 {
	p2 := peak * peak
	if p2 == 0 {
		p2 = 1
	}
	out := make([][]float32, len(e))
	for t, row := range e {
		out[t] = make([]float32, len(row))
		for b, v := range row {
			out[t][b] = float32(math.Log1p(100 * v / p2))
		}
	}
	return out
}

// hear runs the fresh frames through the models, each against its scale (the
// loudest sample heard, the recording's last when end, or a passage's), side by
// side where the ear may (side) and in turn where not, and returns what waits for
// each model's outputs for frames next to upto
func (e *ear) hear(upto int, end bool) func() [][][]float32 {
	var in [][]float32
	for i := 0; i < len(e.fresh); { // a run of frames of one scale at a time
		s, j := e.scale(e.taken+i), i+1
		for j < len(e.fresh) && e.scale(e.taken+j) == s {
			j++
		}
		if c := e.avgPeak / s; e.avgPeak > 0 && c != 1 { // the average against this scale
			for b := range e.avg {
				e.avg[b] *= c * c
			}
		}
		e.avgPeak = s
		var run [][]float32
		run, e.avg = features(scaled(e.fresh[i:j], s), e.pcen(), e.avg)
		in, i = append(in, run...), j
	}
	e.taken, e.fresh = e.taken+len(e.fresh), e.fresh[:0]
	n, outs := upto-e.next, make([][][]float32, len(e.models))
	e.next = upto
	stack := sync.OnceValue(func() [][]float32 { return stacked(in) })
	var wg sync.WaitGroup
	for i, h := range e.models {
		if h == nil {
			continue
		}
		take := func() {
			if e.fe.stack[i] {
				h.take(stack(), end)
			} else {
				h.take(planes(e.fe.Models[i], in), end)
			}
			outs[i] = h.give(n)
		}
		if e.side {
			wg.Go(take)
		} else {
			take()
		}
	}
	return func() [][][]float32 {
		wg.Wait()
		return outs
	}
}

// scale is frame t's: where Hear lifts it, or the loudest sample heard
func (e *ear) scale(t int) float64 {
	if t < len(e.scales) {
		return e.scales[t]
	}
	return e.peak
}

// bandFloor is the energy 80 dB under a full-scale sine's, where the logarithm floors
const bandFloor = 1e-8

// PCEN (Wang et al. 2017) is a band's energy over its own average of the last
// moments: what a room or a microphone holds steady fades, and what is struck
// stands out at any level. These are the paper's values, as librosa keeps them.
const (
	pcenTime  = 0.4 // seconds the average's time constant spans
	pcenGain  = 0.98
	pcenBias  = 2.0
	pcenPower = 0.5
	pcenEps   = 1e-6
)

// features is the models' input from BandFrames, a plane of RipBands+1 values for
// each of the fine and the sharp bands: each band's energy in dB over bandFloor
// less its plane's mean, then the mean, over 80 dB, so the bands are level-free.
// With pcen, two planes more: each band's PCEN, then their mean, from avg, the
// average before the first frame (nil at a start), updated in place and returned.
func features(frames [][]float32, pcen bool, avg []float64) ([][]float32, []float64) {
	const n = audio.RipBands
	smooth, planes := 1-math.Exp(-audio.RipFrameSec/pcenTime), 2
	if pcen {
		planes = 4
	}
	out, e, db := make([][]float32, len(frames)), make([]float64, 2*n), make([]float64, n)
	for t, row := range frames {
		f := make([]float32, planes*(n+1))
		for b, v := range row {
			e[b] = math.Expm1(float64(v)) / 100
		}
		for p := range 2 {
			var level float64
			for b, v := range e[p*n : (p+1)*n] {
				db[b] = 10 * math.Log10(v+bandFloor)
				level += db[b]
			}
			level /= n
			plane := f[p*(n+1) : (p+1)*(n+1)]
			for b, d := range db {
				plane[b] = float32((d - level) / 80)
			}
			plane[n] = float32((level + 80) / 80)
		}
		if pcen {
			if avg == nil {
				avg = slices.Clone(e)
			}
			for p := range 2 {
				plane, sum := f[(2+p)*(n+1):(3+p)*(n+1)], 0.0
				for b := range n {
					a := &avg[p*n+b]
					*a = (1-smooth)**a + smooth*e[p*n+b]
					v := math.Pow(e[p*n+b]/math.Pow(pcenEps+*a, pcenGain)+pcenBias, pcenPower) - math.Pow(pcenBias, pcenPower)
					plane[b], sum = float32(v), sum+v
				}
				plane[n] = float32(sum / n)
			}
		}
		out[t] = f
	}
	return out, avg
}

// The harmonic stack a notes model reads: each plane of features a channel for
// each harmonic of a half and one to seven, the bands shifted so a pitch's
// harmonics lie at its own bin, and ending in the plane's scalar; bin k is band k,
// stackStride a semitone from the semitone under the piano's lowest key to the one
// over its highest, and zero where the shift runs past the bands
const (
	stackPlanes   = 4
	stackStride   = 3
	stackChannels = stackPlanes * len(stackShifts)
)

// stackBins is the stack's bins, its cells the piano's keys
var stackBins = stackStride * (audio.RipPiano.Len() + 2)

// stackShifts are the bins each harmonic lies above the fundamental, 36·log2 h
var stackShifts = [...]int{-36, 0, 36, 57, 72, 84, 93, 101}

// stacked is each frame of features, all four planes, as the harmonic stack
func stacked(in [][]float32) [][]float32 {
	const n = audio.RipBands
	per := stackChannels * (stackBins + 1)
	flat, out := make([]float32, len(in)*per), make([][]float32, len(in))
	for t, f := range in {
		row := flat[t*per : (t+1)*per]
		for p := range stackPlanes {
			plane := f[p*(n+1) : (p+1)*(n+1)]
			for c, s := range stackShifts {
				ch := row[(p*len(stackShifts)+c)*(stackBins+1):][:stackBins+1]
				lo, hi := max(-s, 0), min(n-s, stackBins)
				copy(ch[lo:hi], plane[lo+s:hi+s])
				ch[stackBins] = plane[n]
			}
		}
		out[t] = row
	}
	return out
}

func sigmoid(v float32) float64 { return 1 / (1 + math.Exp(-float64(v))) }

// appendSoftmax appends a head's scores as shares that sum to one
func appendSoftmax(to, v []float32) []float32 {
	top := slices.Max(v)
	var sum float64
	for _, x := range v {
		sum += math.Exp(float64(x - top))
	}
	for _, x := range v {
		to = append(to, float32(math.Exp(float64(x-top))/sum))
	}
	return to
}
