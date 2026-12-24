package audio

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/cmplx"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// The sound and pattern registries are package globals, so these tests are
// order-dependent and must not run in parallel. Each resets what it touches.

// testBank is the package's own sound set: the shipped bank is embedder data,
// so these tests own specs exercising what they assert on — a drum name, a
// master chain, a per-layer chain, vibrato.
func testBank() []*SoundDef {
	return []*SoundDef{
		{
			Name: "kick", Duration: 0.15, Raw: true, Variants: 6,
			Layer: []Layer{{
				Source: Source{Kind: "sweep", Wave: "sine", Freq: 150, FreqEnd: 40, Curve: "exp", CurveK: 8},
				Chain:  []Proc{{Kind: "decay", Tau: 0.03}, {Kind: "shape", Drive: 2.0}},
			}},
		},
		{
			Name: "bell", Duration: 0.35, Norm: 0.9,
			Layer: []Layer{{
				Source: Source{Kind: "osc", Wave: "sine", Freq: 880},
				Chain:  []Proc{{Kind: "ar", Attack: 0.004, Release: 0.32}},
			}},
		},
		{
			Name: "coin", Duration: 0.24, Norm: 0.85,
			Chain: []Proc{{Kind: "lp", Freq: 6000, Q: 0.707}},
			Layer: []Layer{{
				Length: 0.08,
				Source: Source{Kind: "osc", Wave: "square", Freq: 987.77},
				Chain:  []Proc{{Kind: "ar", Attack: 0.005, Release: 0.04}},
			}},
		},
		{
			Name: "ring", Duration: 0.7, Norm: 0.85,
			Chain: []Proc{{Kind: "bp", Freq: 1600, Q: 0.8, TrackPitch: true}},
			Layer: []Layer{{
				Source: Source{Kind: "osc", Wave: "sine", Freq: 660,
					Vibrato: &LFO{Rate: 2.5, Depth: 0.06, Phase: 0.25}},
				Chain: []Proc{{Kind: "am", Rate: 2.5, Depth: 0.55, Phase: 0.5}},
			}},
		},
	}
}

// testPatterns is the package's own pattern set, for the same reason: a beat, a
// chord-following melody and a fill, each owning every field a round trip carries.
func testPatterns() []*Pattern {
	return []*Pattern{
		{Name: "beat", Desc: "four on the floor", Steps: 16, Role: RoleRhythm, Groups: []string{"g"}, Tiers: 0b11, Tracks: []Track{
			{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}, {Pos: 4, Vel: 1}, {Pos: 8, Vel: 1}, {Pos: 12, Vel: 1}}},
			{Instr: InstrHihat, Humanize: 0.5, Events: []Step{{Pos: 2, Vel: 0.4, Prob: 0.8}}},
		}},
		{Name: "tune", Steps: 32, Role: RoleMelody, Groups: []string{"g", "h"}, Tiers: 0b1, Motif: "tune", Tracks: []Track{
			{Instr: InstrBass, FollowChord: true, Events: []Step{{Pos: 1, Vel: 0.8, Dur: 1}}},
			{Instr: InstrPiano, FollowChord: true, Events: []Step{{Pos: 16, Vel: 0.5, Deg: 4, Oct: 2, Dur: 2, Bend: -2, BendAt: 0.5}}},
		}},
		{Name: "roll", Steps: 16, Role: RoleFill, Tiers: 0b10000, Tracks: []Track{
			{Instr: InstrSnare, Events: []Step{{Pos: 15, Vel: 0.9}}},
		}},
	}
}

func checkBuffer(t *testing.T, name string, buf []float64) float64 {
	t.Helper()
	var peak float64
	for _, v := range buf {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("%s: non-finite sample", name)
		}
		if a := math.Abs(v); a > peak {
			peak = a
		}
	}
	return peak
}

// underRace is whether the test binary was built with -race, as its build
// settings say
var underRace = func() bool {
	bi, ok := debug.ReadBuildInfo()
	return ok && slices.Contains(bi.Settings, debug.BuildSetting{Key: "-race", Value: "true"})
}()

// plainOnly ends a test under -race where what follows shares nothing with
// another goroutine, the rip of what a started engine rendered: the detector
// finds no race there at many times the time, and the plain run reads it
func plainOnly(t testing.TB) {
	t.Helper()
	if underRace {
		t.Skip("what follows shares nothing with another goroutine: the plain run reads it")
	}
}

func TestStrictKeysRejectsTypo(t *testing.T) {
	_, err := LoadSoundsTOML([]byte(`
[[sound]]
name = "typo"
duration = 0.1
[[sound.layer]]
source = { kind = "osc", freq_start = 440 }
`))
	if err == nil {
		t.Fatal("unknown key accepted")
	}
	if !strings.Contains(err.Error(), "freq_start") {
		t.Errorf("error should name the offending key: %v", err)
	}
}

// A SoundShape arrives from the embedder after ValidateSound has run, so the
// composed scale is what has to be clamped.
func TestShapingClamp(t *testing.T) {
	maxSamples := int(MaxSoundDuration*maxLengthScale*AudioSampleRate) + 1
	for _, d := range testBank() {
		for _, b := range RenderVariants(d, SoundShape{Pitch: 64, Length: 1e6}) {
			if len(b) > maxSamples {
				t.Fatalf("%s: %d samples exceeds the length clamp", d.Name, len(b))
			}
			checkBuffer(t, d.Name, b)
		}
	}
}

// TestACarriedSineKeepsToMathSin: a sine carried in lanes lies within 1e-8 of
// math.Sin over two seconds, from the lowest pitch to the highest, whole blocks and
// a short one, and one shorter than its first lanes
func TestACarriedSineKeepsToMathSin(t *testing.T) {
	for _, n := range []int{3, turnReset + 40, 2 * AudioSampleRate} {
		buf := make(floatBuffer, n)
		for hz := 5.0; hz < nyquist; hz *= 1.09 {
			inc := hz / float64(AudioSampleRate)
			turn(buf, inc)
			for i, v := range buf {
				_, f := math.Modf(float64(i) * inc)
				if want := math.Sin(2 * math.Pi * f); math.Abs(v-want) > 1e-8 {
					t.Fatalf("%.1f Hz, sample %d of %d: %v, want %v", hz, i, n, v, want)
				}
			}
		}
	}
}

// TestACarriedDecayKeepsToMathExp: a decay carried as a product, and worked out
// afresh every fallReset samples, keeps within 1e-12 of math.Exp at every sample
// of the longest render a sound may make, ten seconds at four times its length.
func TestACarriedDecayKeepsToMathExp(t *testing.T) {
	buf := make([]float64, int(MaxSoundDuration*maxLengthScale*AudioSampleRate))
	for _, tau := range []float64{1, 44.1, 4410, 441000, float64(len(buf))} {
		for i := range buf {
			buf[i] = 1
		}
		applyDecayEnvelope(buf, 0, tau)
		for i, e := range buf {
			want := math.Exp(-float64(i) / tau)
			if d := math.Abs(e - want); d > 1e-12*want && d > 1e-300 {
				t.Fatalf("tau %v: sample %d is %v where math.Exp is %v", tau, i, e, want)
			}
		}
	}
}

// TestARenderIsTheSameTwice: a sound whose sines read the table, rendered twice
// with its takes over every processor, is the same samples both times, and a
// voice's note played twice on one voice is too, with a note between of a voice
// whose drive and index keep math.Sin: which sine a render reads is its own,
// never left from the one before.
func TestARenderIsTheSameTwice(t *testing.T) {
	d := &SoundDef{Name: "twice", Duration: 0.3, Chain: []Proc{{Kind: "shape", Drive: 1.5}}, Layer: []Layer{
		{Source: Source{Kind: "osc", Wave: "sine", Freq: 220, Vibrato: &LFO{Rate: 5, Depth: 0.01}},
			Chain: []Proc{{Kind: "am", Rate: 7, Depth: 0.5}, {Kind: "decay", Attack: 0.002, Tau: 0.1}}},
		{Source: Source{Kind: "sweep", Wave: "sine", Freq: 400, FreqEnd: 90, Curve: "exp"},
			Chain: []Proc{{Kind: "ringmod", Rate: 31}}},
		{Source: Source{Kind: "fm", Freq: 300, Ratio: 1.4, Index: 0.5, IndexEnd: 0.1, IndexCurve: "quad"}},
	}}
	if err := ValidateSound(d); err != nil {
		t.Fatal(err)
	}
	a, b := RenderVariants(d, SoundShape{}), RenderVariants(d, SoundShape{})
	for i := range a {
		if len(a[i]) == 0 || !slices.Equal(a[i], b[i]) {
			t.Errorf("take %d: rendered twice, %d samples and %d, not the same", i, len(a[i]), len(b[i]))
		}
	}

	k := &kit{voices: make([]*VoiceDef, InstrLead+1), tuning: 1}
	tv := NewTonalVoice(k)
	play := func(v *VoiceDef) (out []float64) {
		k.voices[InstrLead] = v
		tv.serial = 1
		tv.Trigger(VoiceParams{Note: 57, Velocity: 0.8, Duration: AudioSampleRate / 4, Instrument: InstrLead})
		for tv.Active() {
			out = append(out, tv.Sample())
		}
		return out
	}
	fm := &VoiceDef{Name: "v", FMRatio: 2, FMIndex: 2, Sub: 0.3, Attack: 0.01, Sustain: 0.8, Release: 0.05}
	hot := *fm
	hot.Drive, hot.FMIndex = 8, 6
	first := play(fm)
	if !tv.lerp || !tv.lerpMod {
		t.Fatal("the voice's sines do not read the table")
	}
	play(&hot)
	if tv.lerp || tv.lerpMod {
		t.Fatal("a drive of 8 and an index of 6 left the voice's sines on the table")
	}
	if again := play(fm); len(first) == 0 || !slices.Equal(first, again) {
		t.Errorf("a note played twice, %d samples and %d, is not the same", len(first), len(again))
	}
}

func TestRegistryFreezeAndReset(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()

	late := func() *SoundDef {
		return &SoundDef{Name: "late", Duration: 0.05, Layer: []Layer{{Source: Source{Kind: "noise"}}}}
	}
	for _, d := range testBank() {
		if _, err := RegisterSound(d); err != nil {
			t.Fatal(err)
		}
	}
	if SoundIDByName("kick") == SoundNone {
		t.Fatal("kick unresolved after builtin registration")
	}
	freezeSounds()
	if _, err := RegisterSound(late()); err == nil {
		t.Error("frozen registry accepted a late insert")
	}
	ResetRegistries()
	if SoundIDByName("kick") != SoundNone {
		t.Error("reset did not clear the name table")
	}
	if _, err := RegisterSound(late()); err != nil {
		t.Errorf("reset did not unfreeze: %v", err)
	}
}

func TestPatternRoundTrip(t *testing.T) {
	pats := testPatterns()
	data, err := MarshalPatterns(pats)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	back, err := LoadPatternsTOML(data)
	if err != nil {
		t.Fatalf("reload: %v\n%s", err, data)
	}
	byName := make(map[string]*Pattern, len(back))
	for _, p := range back {
		byName[p.Name] = p
	}
	for _, p := range pats {
		if p.Name == "" {
			continue
		}
		q, ok := byName[p.Name]
		if !ok {
			t.Errorf("%s: missing after round trip", p.Name)
			continue
		}
		if q.Steps != p.Steps || q.Desc != p.Desc || len(q.Tracks) != len(p.Tracks) ||
			q.Role != p.Role || q.Tiers != p.Tiers || !slices.Equal(q.Groups, p.Groups) {
			t.Errorf("%s: shape differs", p.Name)
			continue
		}
		for i := range p.Tracks {
			a, b := &p.Tracks[i], &q.Tracks[i]
			if a.Instr != b.Instr || a.FollowChord != b.FollowChord ||
				a.Humanize != b.Humanize || !slices.Equal(a.Events, b.Events) {
				t.Errorf("%s: track %d differs", p.Name, i)
			}
		}
	}
}

func TestPatternValidationRejects(t *testing.T) {
	base := func() *Pattern {
		return &Pattern{Name: "t", Steps: 16, Tracks: []Track{
			{Instr: InstrKick, Events: []Step{{Pos: 0, Vel: 1}}},
		}}
	}
	if err := ValidatePattern(base()); err != nil {
		t.Fatalf("baseline rejected: %v", err)
	}
	cases := []struct {
		name string
		mut  func(*Pattern)
	}{
		// This one panics rng.IntN on the mixer goroutine if it gets through.
		{"negative humanize", func(p *Pattern) { p.Tracks[0].Humanize = -1 }},
		{"humanize above one", func(p *Pattern) { p.Tracks[0].Humanize = 2 }},
		{"pos past step count", func(p *Pattern) { p.Tracks[0].Events[0].Pos = 16 }},
		{"pos negative", func(p *Pattern) { p.Tracks[0].Events[0].Pos = -1 }},
		{"velocity unbounded", func(p *Pattern) { p.Tracks[0].Events[0].Vel = 1e9 }},
		{"velocity NaN", func(p *Pattern) { p.Tracks[0].Events[0].Vel = math.NaN() }},
		{"prob above one", func(p *Pattern) { p.Tracks[0].Events[0].Prob = 2 }},
		{"steps above max", func(p *Pattern) { p.Steps = MaxPatternLen + 1 }},
		{"steps zero", func(p *Pattern) { p.Steps = 0 }},
		{"instrument out of range", func(p *Pattern) { p.Tracks[0].Instr = InstrumentCount }},
		{"octave out of range", func(p *Pattern) { p.Tracks[0].Events[0].Oct = 99 }},
		{"accidental out of range", func(p *Pattern) { p.Tracks[0].Events[0].Acc = 3 }},
		{"bend past two octaves", func(p *Pattern) { p.Tracks[0].Events[0].Bend = -MaxStepBend - 0.5 }},
		{"bend NaN", func(p *Pattern) { p.Tracks[0].Events[0].Bend = math.NaN() }},
		{"bend_at at the step's end", func(p *Pattern) { p.Tracks[0].Events[0].BendAt = 1 }},
		{"bend_at negative", func(p *Pattern) { p.Tracks[0].Events[0].BendAt = -0.25 }},
		{"late by a whole step", func(p *Pattern) { p.Tracks[0].Events[0].Late = 1 }},
		{"late negative", func(p *Pattern) { p.Tracks[0].Events[0].Late = -0.1 }},
		{"more late onsets at a step than a player's ring holds", func(p *Pattern) {
			for range MaxPendingTrigs + 1 {
				p.Tracks = append(p.Tracks, Track{Instr: InstrHihat, Events: []Step{{Pos: 3, Vel: 1, Late: 0.5}}})
			}
		}},
	}
	for _, c := range cases {
		p := base()
		c.mut(p)
		if err := ValidatePattern(p); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
		if id := RegisterPattern(p); id != PatternSilence {
			t.Errorf("%s: registered as %d, want PatternSilence", c.name, id)
		}
	}
}

func TestPatternUnknownInstrument(t *testing.T) {
	_, err := LoadPatternsTOML([]byte(`
[[pattern]]
name = "p"
steps = 16
[[pattern.track]]
instr = "cowbell"
`))
	if err == nil || !strings.Contains(err.Error(), "cowbell") {
		t.Errorf("want an error naming the instrument, got %v", err)
	}
}

// TestEngineResolvesSoundIncludes: the sounds document an embedder names loads
// with its includes, as the editor that wrote it read them.
func TestEngineResolvesSoundIncludes(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()

	cfg := DefaultAudioConfig()
	cfg.Enabled = true
	cfg.BaseSounds = testBank()
	cfg.BasePatterns = testPatterns()
	cfg.ForceBackend = BackendNameNull
	cfg.SoundFS = fstest.MapFS{
		"sounds.toml":    {Data: []byte("include = [\"extra/inc.toml\"]\n")},
		"extra/inc.toml": {Data: []byte("[[sound]]\nname = \"included\"\nduration = 0.05\n[[sound.layer]]\nsource = { kind = \"osc\", wave = \"sine\", freq = 440 }\n")},
	}
	cfg.SoundFile = "sounds.toml"
	ae, err := NewAudioEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer ae.Stop()
	if err := ae.SpecError(); err != nil {
		t.Fatalf("spec error: %v", err)
	}
	if ae.SoundID("included") == SoundNone {
		t.Fatal("the included sound did not register")
	}
}

func TestNullBackendLifecycle(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()

	cfg := DefaultAudioConfig()
	cfg.Enabled = true
	cfg.BaseSounds = testBank()
	cfg.BasePatterns = testPatterns()
	cfg.ForceBackend = BackendNameNull
	ae, err := NewAudioEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer ae.Stop()

	if ae.IsSilent() {
		t.Fatal("null backend latched silent mode")
	}
	if got := ae.BackendName(); got != BackendNameNull {
		t.Errorf("backend %q, want %q", got, BackendNameNull)
	}
	id := ae.SoundID("bell")
	if id == SoundNone {
		t.Fatal("bell unresolved")
	}
	ae.StartMusic()
	if !ae.Play(id) {
		t.Error("Play rejected on a running engine")
	}
	time.Sleep(3 * AudioBufferDuration)
	if played, _ := ae.Stats(); played == 0 {
		t.Error("mixer reported no sounds played")
	}
}

// TestAFailoverAfterStopAttachesNothing: a backend's death seen as the engine
// stops finds it stopped and attaches no other, which nothing would end and
// Stop would wait on.
func TestAFailoverAfterStopAttachesNothing(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()

	cfg := DefaultAudioConfig()
	cfg.BaseSounds = testBank()
	cfg.ForceBackend = BackendNameNull
	ae, err := NewAudioEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	ae.Stop()
	next := filepath.Join(t.TempDir(), "next.wav")
	ae.candidates = []*BackendConfig{{Type: BackendWAV, Name: "wav", Path: next}}
	running := ae.failover()
	if _, err := os.Stat(next); running || err == nil {
		t.Fatalf("a failover after Stop reports the engine running %t, its next backend opened %t; want neither", running, err == nil)
	}
}

func TestWAVBackendCapture(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()

	path := filepath.Join(t.TempDir(), "capture.wav")
	cfg := DefaultAudioConfig()
	cfg.Enabled = true
	cfg.BaseSounds = testBank()
	cfg.ForceBackend = "wav:" + path
	ae, err := NewAudioEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	ae.Play(ae.SoundID("coin"))
	time.Sleep(3 * AudioBufferDuration)
	ae.Stop()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) <= wavHeaderSize {
		t.Fatalf("no PCM captured (%d bytes)", len(data))
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		t.Fatal("not a RIFF/WAVE file")
	}
	// Stop waits for the mix goroutine, so the patched size must be exact.
	if n := binary.LittleEndian.Uint32(data[40:44]); int(n) != len(data)-wavHeaderSize {
		t.Errorf("data chunk claims %d bytes, file has %d", n, len(data)-wavHeaderSize)
	}
}

// TestMusicRecordingIsTheMusicAlone: sfx never reach the recording, and it
// grows only while the sequencer plays.
func TestMusicRecordingIsTheMusicAlone(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()

	cfg := DefaultAudioConfig()
	cfg.Enabled = true
	cfg.BaseSounds = testBank()
	cfg.BasePatterns = testPatterns()
	cfg.ForceBackend = BackendNameNull
	ae, err := NewAudioEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	dir := t.TempDir()
	silent, played := filepath.Join(dir, "silent.wav"), filepath.Join(dir, "played.wav")
	pcm := func(path string) int {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return len(data) - wavHeaderSize
	}

	if err := ae.RecordMusic(silent); err != nil {
		t.Fatal(err)
	}
	ae.Play(ae.SoundID("coin"))
	time.Sleep(3 * AudioBufferDuration)
	if err := ae.RecordMusic(played); err != nil { // closes silent.wav
		t.Fatal(err)
	}
	if n := pcm(silent); n != 0 {
		t.Fatalf("an sfx with no music playing recorded %d bytes", n)
	}
	ae.StartMusic()
	time.Sleep(3 * AudioBufferDuration)
	ae.Stop()
	if pcm(played) == 0 {
		t.Fatal("playing music recorded nothing")
	}
}

func TestWriteWAVFraming(t *testing.T) {
	buf, err := RenderPreview(&SoundDef{
		Name:     "test_tone",
		Duration: 0.1,
		Layer:    []Layer{{Source: Source{Kind: "osc", Wave: "sine", Freq: 440}}},
	}, SoundShape{})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteWAV(&b, buf); err != nil {
		t.Fatal(err)
	}
	if want := wavHeaderSize + len(buf)*AudioBytesPerFrame; b.Len() != want {
		t.Errorf("wrote %d bytes, want %d", b.Len(), want)
	}
}

// TestAChunkPastTheStreamIsReadToItsEnd: a WAV or MIDI file whose last chunk
// names more bytes than follow, as one written before its stream ended does, reads
// what follows; a size past 2^31 too, which a 32-bit int holds as negative.
func TestAChunkPastTheStreamIsReadToItsEnd(t *testing.T) {
	var wav bytes.Buffer
	if err := WriteWAV(&wav, []float64{0.5, -0.5, 0.25, -0.25}); err != nil {
		t.Fatal(err)
	}
	mid := append(smf(1), track(0x00, 0x90, 60, 100, 0x60, 0x80, 60, 0, 0x00, 0xFF, 0x2F, 0)...)
	wantWAV, _, errWAV := ReadWAV(bytes.NewReader(wav.Bytes()))
	wantMIDI, errMIDI := ReadMIDI(bytes.NewReader(mid))
	if errWAV != nil || errMIDI != nil {
		t.Fatal(errWAV, errMIDI)
	}
	for _, size := range []uint32{1 << 20, 1 << 31, math.MaxUint32 - 7} {
		w, m := bytes.Clone(wav.Bytes()), bytes.Clone(mid)
		binary.LittleEndian.PutUint32(w[wavHeaderSize-4:], size)
		binary.BigEndian.PutUint32(m[len(smf(1))+4:], size)
		if got, _, err := ReadWAV(bytes.NewReader(w)); err != nil || !slices.Equal(got, wantWAV) {
			t.Errorf("a data chunk of %d bytes read %v, %v; want %v", size, got, err, wantWAV)
		}
		if got, err := ReadMIDI(bytes.NewReader(m)); err != nil || !reflect.DeepEqual(got, wantMIDI) {
			t.Errorf("a track of %d bytes read %+v, %v; want %+v", size, got, err, wantMIDI)
		}
	}
}

func FuzzLoadSoundsTOML(f *testing.F) {
	if data, err := MarshalSounds(testBank()); err == nil {
		f.Add(data)
	}
	f.Add([]byte("[[sound]]\nname=\"a\"\nduration=0.1\n[[sound.layer]]\nsource={kind=\"noise\"}\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		got, _ := LoadSoundsTOML(data)
		if got == nil {
			return
		}
		for _, d := range got.Sound {
			buf, err := RenderPreview(d, SoundShape{})
			if err != nil {
				t.Fatalf("%s: validated at load but failed to render: %v", d.Name, err)
			}
			for _, v := range buf {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatalf("%s: non-finite sample survived validation", d.Name)
				}
			}
		}
	})
}

func FuzzLoadPatternsTOML(f *testing.F) {
	f.Add([]byte("[[pattern]]\nname=\"p\"\nsteps=16\n[[pattern.track]]\ninstr=\"kick\"\n[[pattern.track.event]]\npos=0\nvel=1.0\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		got, _ := LoadPatternsTOML(data)
		for _, p := range got {
			if err := ValidatePattern(p); err != nil {
				t.Fatalf("%s: loaded but invalid: %v", p.Name, err)
			}
		}
	})
}

// testStopWait outlasts a loaded tick, which Stop's own bound may not
const testStopWait = 10 * time.Second

// startNullEngine brings up an engine on the discard backend with testBank
// registered, its config as set sets it
func startNullEngine(t *testing.T, set ...func(*AudioConfig)) *AudioEngine {
	t.Helper()
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	ae, err := NewAudioEngine(nullConfig(set...))
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(ae.Stop)
	return ae
}

func nullConfig(set ...func(*AudioConfig)) *AudioConfig {
	cfg := DefaultAudioConfig()
	cfg.Enabled = true
	cfg.BaseSounds = testBank()
	cfg.BasePatterns = testPatterns()
	cfg.ForceBackend = BackendNameNull
	for _, f := range set {
		f(cfg)
	}
	return cfg
}

// The sounds rendered behind Start are, sample for sample, those Start renders
// itself, in the cache and in the kit
func TestSoundsRenderedBehindStartAreThoseStartRenders(t *testing.T) {
	played := func(behind bool) ([][]floatBuffer, [InstrumentCount]drumTakes) {
		ae := startNullEngine(t, func(c *AudioConfig) { c.RenderBehind = behind })
		<-ae.Ready()
		ae.Stop()
		if !ae.mixer.Wait(testStopWait) {
			t.Fatal("mix goroutine still running; cache inspection would race")
		}
		return ae.mixer.cache.store, ae.mixer.kit.takes
	}
	store, takes := played(false)
	behindStore, behindTakes := played(true)
	if len(store) < 2 || !reflect.DeepEqual(store, behindStore) {
		t.Error("the sets rendered behind Start differ from those Start renders")
	}
	if len(takes[InstrKick].layers) == 0 || !reflect.DeepEqual(takes, behindTakes) {
		t.Error("the drums' takes rendered behind Start differ from those Start renders")
	}
}

// A take renders once a keep: Prepare renders a config's sounds, an engine on
// the keep renders only the one registered by other means, and the next none
func TestAKeptTakeRendersOnce(t *testing.T) {
	var keep Renders
	kept := func() int {
		keep.mu.Lock()
		defer keep.mu.Unlock()
		return len(keep.takes)
	}
	onKeep := func(c *AudioConfig) {
		c.Renders, c.RenderBehind = &keep, true
		c.BaseSounds[0].Velocities = []float64{0.5, 1} // the kick's layers are Prepare's too
	}
	<-keep.Prepare(nullConfig(onKeep)).Done()
	prepared := kept()
	start := func() [][]floatBuffer {
		t.Cleanup(ResetRegistries)
		ResetRegistries()
		if _, err := RegisterSound(&SoundDef{Name: "own", Duration: 0.05,
			Layer: []Layer{{Source: Source{Kind: "osc", Wave: "sine", Freq: 330}}}}); err != nil {
			t.Fatal(err)
		}
		ae, err := NewAudioEngine(nullConfig(onKeep))
		if err != nil {
			t.Fatal(err)
		}
		if err := ae.Start(); err != nil {
			t.Fatalf("start: %v", err)
		}
		<-ae.Ready()
		ae.Stop()
		if !ae.mixer.Wait(testStopWait) {
			t.Fatal("mix goroutine still running; cache inspection would race")
		}
		return ae.mixer.cache.store
	}
	first := start()
	if n := kept(); n != prepared+SoundVariants {
		t.Errorf("the first engine kept %d takes beside Prepare's %d, want its own sound's %d",
			n-prepared, prepared, SoundVariants)
	}
	next := start()
	for id, set := range first {
		for v := range set {
			if &set[v][0] != &next[id][v][0] {
				t.Fatalf("the next engine rendered %s's take %d again", SoundName(SoundID(id)), v)
			}
		}
	}
}

// Music asked for before the start's sounds are in starts with them, so it
// fades in on its drums rather than without them
func TestMusicAskedForBeforeTheSoundsStartsWithThem(t *testing.T) {
	m := NewMixer(io.Discard, newSoundCache(), &kit{}, AudioBufferDuration)
	m.awaiting = true
	m.apply(audioCmd{op: cmdMusicStart})
	if m.sequencer.IsRunning() {
		t.Fatal("music started before the sounds were in")
	}
	m.install(&startSounds{})
	if !m.sequencer.IsRunning() {
		t.Error("music asked for did not start with the sounds")
	}
}

// A sound reloaded while the start's render runs keeps its reload, in the
// cache and in the kit, when the render is taken in
func TestASoundReloadedDuringTheRenderKeepsItsReload(t *testing.T) {
	c := &soundCache{store: make([][]floatBuffer, 2)}
	k := &kit{}
	k.ids[InstrKick] = 1
	m := NewMixer(io.Discard, c, k, AudioBufferDuration)
	m.awaiting = true
	reload := []floatBuffer{{1}}
	m.apply(audioCmd{op: cmdReloadSound, sound: 1, bufs: reload,
		takes: drumTakes{vel: []float64{1}, layers: [][]floatBuffer{reload}}})
	rendered := []floatBuffer{{2}}
	start := &startSounds{store: [][]floatBuffer{nil, rendered}}
	start.ids[InstrKick] = 1
	start.takes[InstrKick] = drumTakes{vel: []float64{1}, layers: [][]floatBuffer{rendered}}
	m.install(start)
	if c.store[1][0][0] != 1 {
		t.Error("the render took the reloaded set's place")
	}
	if k.takes[InstrKick].layers[0][0][0] != 1 {
		t.Error("the render took the reloaded drum's place")
	}
}

func TestDefineSoundReplacesInPlace(t *testing.T) {
	ae := startNullEngine(t)
	id := ae.SoundID("bell")
	if id == SoundNone {
		t.Fatal("bell unresolved")
	}
	d := SoundDefByName("bell").Clone()
	d.Layer[0].Source.Freq = 220
	got, err := ae.DefineSound(d)
	if err != nil {
		t.Fatalf("define: %v", err)
	}
	if got != id {
		t.Errorf("id changed on replace: %d -> %d", id, got)
	}
	if SoundDefByName("bell").Layer[0].Source.Freq != 220 {
		t.Error("registry did not take the replacement")
	}
}

func TestDefineSoundAppendsAfterFreeze(t *testing.T) {
	ae := startNullEngine(t)
	d := &SoundDef{
		Name: "editor_scratch", Duration: 0.05,
		Layer: []Layer{{Source: Source{Kind: "osc", Wave: "sine", Freq: 440}}},
	}
	// RegisterSound must still refuse a new name after Start; DefineSound is
	// the door that also propagates the ID.
	if _, err := RegisterSound(d); err == nil {
		t.Error("frozen registry accepted a new name via RegisterSound")
	}
	id, err := ae.DefineSound(d)
	if err != nil {
		t.Fatalf("define: %v", err)
	}
	time.Sleep(3 * AudioBufferDuration)
	if !ae.Play(id) {
		t.Error("Play rejected a sound defined after Start")
	}
	time.Sleep(3 * AudioBufferDuration)
	if played, _ := ae.Stats(); played == 0 {
		t.Error("mixer never admitted the new sound")
	}
}

// Drum reload must reach every DrumVoice in every PatternPlayer, which is why
// the voice reads through the kit instead of caching the slice.
func TestDefineSoundRebindsDrumKit(t *testing.T) {
	ae := startNullEngine(t)
	d := SoundDefByName("kick").Clone()
	d.Duration = 0.25
	if _, err := ae.DefineSound(d); err != nil {
		t.Fatalf("define: %v", err)
	}
	time.Sleep(3 * AudioBufferDuration)

	// Stop before inspecting: Wait establishes happens-before against the mix
	// goroutine, the only writer of kit and cache.
	ae.Stop()
	if !ae.mixer.Wait(testStopWait) {
		t.Fatal("mix goroutine still running; kit inspection would race")
	}

	vars := ae.mixer.kit.takes[InstrKick].layers[0]
	if len(vars) == 0 {
		t.Fatal("kit lost its kick variants")
	}
	// Every variant of the new 0.25s take is longer than any variant of the
	// old 0.15s one, whatever the length walk does.
	if len(vars[0]) <= samplesOf(0.15) {
		t.Errorf("kit still holds the old take: %d samples", len(vars[0]))
	}
}

// TestSetKitBindsADrumToASound: a drum plays the sound a kit names, offline and
// in the mixer, until a nil kit gives it its own back, the kit bound before
// rendered no more; a kit naming no drum or no sound is refused.
func TestSetKitBindsADrumToASound(t *testing.T) {
	ae := startNullEngine(t)
	thud := &SoundDef{Name: "thud", Duration: 0.3, Layer: []Layer{{Source: Source{Kind: "noise"},
		Chain: []Proc{{Kind: "lp", Freq: 400}, {Kind: "eq", Bands: []Band{{100, 6}, {1000, -12}}}}}}}
	if _, err := ae.DefineSound(thud); err != nil {
		t.Fatal(err)
	}
	render := func() []float64 {
		buf, err := ae.RenderLines([][MusicSlots]PatternID{{PatternIDByName("beat")}}, 120, Meter{}, DefaultRootNote, ScalePhrygian, nil, 1, []InstrumentType{InstrKick})
		if err != nil {
			t.Fatal(err)
		}
		return buf
	}
	own := render()
	bind := func(kit map[string]string) {
		if err := ae.SetKit(kit); err != nil {
			t.Fatal(err)
		}
	}
	bind(map[string]string{"kick": "thud"})
	if slices.Equal(render(), own) {
		t.Error("the render kept the kick's own sound")
	}
	thudTake := &ae.drumSet(ae.config.SoundShapes).takes[InstrKick].layers[0][0][0]
	if ae.SetKit(map[string]string{"bass": "thud"}) == nil || ae.SetKit(map[string]string{"kick": "none"}) == nil {
		t.Error("a kit naming no drum or no sound was taken")
	}
	bind(nil)
	if !slices.Equal(render(), own) {
		t.Error("a nil kit did not give the kick its own sound back")
	}
	bind(map[string]string{"kick": "thud"})
	if &ae.drumSet(ae.config.SoundShapes).takes[InstrKick].layers[0][0][0] != thudTake {
		t.Error("the kit bound again rendered its takes again")
	}
	time.Sleep(3 * AudioBufferDuration)
	ae.Stop()
	if !ae.mixer.Wait(testStopWait) {
		t.Fatal("mix goroutine still running; kit inspection would race")
	}
	if ae.mixer.kit.ids[InstrKick] != ae.SoundID("thud") || len(ae.mixer.kit.takes[InstrKick].layers[0][0]) <= samplesOf(0.15) {
		t.Error("the mixer's kick is not the thud")
	}
}

// A harder hit plays a brighter take: the kit picks the velocity layer nearest
// the hit, whose low-pass opens with the velocity.
func TestDrumHitPlaysTheLayerNearestItsVelocity(t *testing.T) {
	d := &SoundDef{Name: "kick", Duration: 0.05, Variants: 2, Velocities: []float64{0.3, 1},
		Layer: []Layer{{Source: Source{Kind: "noise"}, Chain: []Proc{{Kind: "lp", Freq: 8000, VelTrack: 1}}}}}
	if err := ValidateSound(d); err != nil {
		t.Fatal(err)
	}
	k := &kit{}
	k.takes[InstrKick] = renderTakes(d, SoundShape{}, nil)
	layers := k.takes[InstrKick].layers
	soft, hard := k.take(InstrKick, 0.6, 1), k.take(InstrKick, 0.7, 1)
	if &soft[0] != &layers[0][1][0] || &hard[0] != &layers[1][1][0] {
		t.Fatal("a hit did not play the layer nearest its velocity")
	}
	// the mean step between samples against the mean level: a darker take moves less
	bright := func(x floatBuffer) float64 {
		var dx, ax float64
		for i := 1; i < len(x); i++ {
			dx += math.Abs(x[i] - x[i-1])
			ax += math.Abs(x[i])
		}
		return dx / ax
	}
	if bright(soft) >= bright(hard) {
		t.Errorf("soft take %.3f as bright as the hard one %.3f", bright(soft), bright(hard))
	}
}

func TestDefinePatternSwapsUnderPlayback(t *testing.T) {
	ae := startNullEngine(t)
	ae.StartMusic()
	beat := PatternIDByName("beat")
	ae.SetPattern(0, beat, MinCrossfadeSamples, false)
	time.Sleep(3 * AudioBufferDuration)

	p := GetPattern(beat).Clone()
	p.Tracks[0].Events = []Step{{Pos: 0, Vel: 0.5}, {Pos: 8, Vel: 0.5}}
	id, err := ae.DefinePattern(p)
	if err != nil {
		t.Fatalf("define: %v", err)
	}
	if id != beat {
		t.Errorf("name override changed id: %d", id)
	}
	time.Sleep(3 * AudioBufferDuration)
	ae.Stop()
	if !ae.mixer.Wait(testStopWait) {
		t.Fatal("mix goroutine still running; slot inspection would race")
	}

	if got := len(ae.mixer.sequencer.slots[0].player().patternData.Tracks[0].Events); got != 2 {
		t.Errorf("slot still on the old pattern: %d kick events", got)
	}
}

func TestPatternCloneIsDeep(t *testing.T) {
	src := testPatterns()[0]
	c := src.Clone()
	c.Tracks[0].Events[0].Vel = 0.01
	c.Tracks[0].Humanize = 0.99
	if src.Tracks[0].Events[0].Vel == 0.01 || src.Tracks[0].Humanize == 0.99 {
		t.Error("Clone aliases the original")
	}
}

func TestSoundDefCloneIsDeep(t *testing.T) {
	ring := testBank()[3]
	ring.Chain = append(ring.Chain, Proc{Kind: "eq", Bands: []Band{{Freq: 100, DB: 3}}})
	c := ring.Clone()
	c.Layer[0].Chain[0].Depth = 0.01
	c.Layer[0].Source.Vibrato.Rate = 99
	c.Chain[1].Bands[0].DB = -3
	if ring.Layer[0].Chain[0].Depth == 0.01 || ring.Layer[0].Source.Vibrato.Rate == 99 || ring.Chain[1].Bands[0].DB != 3 {
		t.Error("Clone aliases the original")
	}
}

func TestPlayBufferAuditions(t *testing.T) {
	ae := startNullEngine(t)
	buf, err := RenderPreview(&SoundDef{
		Name: "unsaved", Duration: 0.1,
		Layer: []Layer{{Source: Source{Kind: "osc", Wave: "sine", Freq: 440}}},
	}, SoundShape{})
	if err != nil {
		t.Fatal(err)
	}
	if SoundIDByName("unsaved") != SoundNone {
		t.Fatal("preview leaked into the registry")
	}
	if !ae.PlayBuffer(buf, 1.0) {
		t.Fatal("PlayBuffer rejected")
	}
	time.Sleep(3 * AudioBufferDuration)
	if played, _ := ae.Stats(); played == 0 {
		t.Error("mixer never admitted the preview")
	}
}

// TestAStopFadesOutTheBuffersAlone: a stop ends what PlayBuffer started over the
// declick floor, never at a step, and a sound played by name plays on.
func TestAStopFadesOutTheBuffersAlone(t *testing.T) {
	var out bytes.Buffer
	m := NewMixer(&out, newSoundCache(), nil, AudioBufferDuration)
	m.admit(activeSound{st: 1, buffer: make(floatBuffer, AudioSampleRate), volume: 1, placing: Placement{}.placing()})
	level := make(floatBuffer, AudioSampleRate)
	for i := range level {
		level[i] = 0.3
	}
	m.apply(audioCmd{op: cmdPlayBuffer, buf: level, f1: 1})
	m.renderTick()
	m.apply(audioCmd{op: cmdStopBuffers})
	m.renderTick()
	var playing []SoundID
	for _, s := range m.active {
		playing = append(playing, s.st)
	}
	moved := slices.IndexFunc(level, func(v float64) bool { return v != 0.3 })
	if len(playing) != 1 || playing[0] != 1 || moved >= 0 {
		t.Fatalf("after the stop the sounds playing are %v, and the buffer's sample %d moved; want sound 1 alone, the buffer as handed", playing, moved)
	}
	left, _ := ears(out.Bytes())
	worst := 0.0
	for i := LimiterLookahead + 1; i < len(left); i++ {
		worst = max(worst, math.Abs(left[i]-left[i-1]))
	}
	if last := left[len(left)-1]; worst > 0.01 || last != 0 {
		t.Errorf("the stop steps the stream by %.4f and leaves it at %.4f, want a fade under 0.01 to silence", worst, last)
	}
}

// TestHeldTierVariesDrawnSlots is the rule that a tier held for a phrase moves on to
// another member of a pool, while a slot placed explicitly stays where it was put.
func TestHeldTierVariesDrawnSlots(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	var ids [4]PatternID
	for i := range ids {
		ids[i] = registerDrawn(string(rune('a'+i)), Role(i/2+1), "g")
	}
	s := NewSequencer(MaxBPM, nil)
	s.arr = buildArrangement()
	s.SetIntensity(IntensityCalm, 0, false, false)
	s.SetPattern(1, ids[2], 0, false)
	rhythm := s.slots[0].activeID()
	s.Start()

	// Phrase downbeats take melody (bar 8), rhythm (bar 16) and bass (bar 24) in turn
	s.Generate(make([]float64, 3*PhraseBars*SamplesPerBar(MaxBPM, Meter{})+1))
	if got := s.slots[0].activeID(); got == rhythm {
		t.Errorf("drawn rhythm still on %d after three phrases", got)
	}
	if got := s.slots[1].activeID(); got != ids[2] {
		t.Errorf("explicit melody moved to %d", got)
	}
}

// registerDrawn registers a one-note calm pattern in one group for a role
func registerDrawn(name string, r Role, group string) PatternID {
	return RegisterPattern(&Pattern{Name: name, Steps: 16, Role: r, Groups: []string{group}, Tiers: 1 << IntensityCalm,
		Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.5, Dur: 1}}}}})
}

// TestDrawsHoldOneGroup is the cohesion rule: both drawn slots always come from one
// group, the melody resting only through the bar before a move, and after
// GroupPhrases they move to another group together.
func TestDrawsHoldOneGroup(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	groupOf := map[PatternID]string{}
	for _, g := range []string{"x", "y"} {
		for i, r := range []Role{RoleRhythm, RoleRhythm, RoleMelody, RoleMelody} {
			groupOf[registerDrawn(fmt.Sprint(g, i), r, g)] = g
		}
	}
	s := NewSequencer(MaxBPM, nil)
	s.arr = buildArrangement()
	s.SetIntensity(IntensityCalm, 0, false, false)
	first := groupOf[s.slots[0].activeID()]
	s.Start()

	bar := make([]float64, SamplesPerBar(MaxBPM, Meter{}))
	for b := range GroupPhrases * PhraseBars {
		s.Generate(bar)
		if r, m := groupOf[s.slots[0].activeID()], groupOf[s.slots[1].activeID()]; r != m && s.slots[1].activeID() != PatternSilence {
			t.Fatalf("bar %d plays rhythm from %q under melody from %q", b, r, m)
		}
	}
	s.Generate(bar[:1]) // the last downbeat falls on the next sample
	if got := groupOf[s.slots[0].activeID()]; got == first || got != groupOf[s.slots[1].activeID()] {
		t.Errorf("still in group %q after %d phrases", got, GroupPhrases)
	}
}

// TestMutedSlotPlaysOnInTime is the rule of a slot's mute: the slot sounds nothing
// while its pattern plays on, so once the mute has faded back out it sounds as if
// it had never been muted.
func TestMutedSlotPlaysOnInTime(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	var evs []Step
	for pos := 0; pos < 16; pos += 4 {
		evs = append(evs, Step{Pos: pos, Vel: 0.8, Dur: 2})
	}
	id := RegisterPattern(&Pattern{Name: "pulse", Steps: 16, Tracks: []Track{{Instr: InstrBass, Events: evs}}})
	// run plays four bars, the second and third muted when mute is set, and
	// returns the third and fourth
	run := func(mute bool) (muted, back []float64) {
		s := NewSequencer(MaxBPM, nil)
		s.SetPattern(3, id, 0, false)
		s.Start()
		bar := SamplesPerBar(MaxBPM, Meter{})
		s.Generate(make([]float64, bar))
		s.SetSlotMuted(3, mute)
		s.Generate(make([]float64, bar))
		muted, back = make([]float64, bar), make([]float64, bar)
		s.Generate(muted)
		s.SetSlotMuted(3, false)
		s.Generate(back)
		return muted, back
	}
	muted, back := run(true)
	sounding, ref := run(false)
	var loud, silent float64
	for i := range muted {
		silent, loud = max(silent, math.Abs(muted[i])), max(loud, math.Abs(sounding[i]))
	}
	if silent != 0 || loud == 0 {
		t.Fatalf("a muted bar peaked at %g, the same bar unmuted at %g", silent, loud)
	}
	for i := 2 * MinCrossfadeSamples; i < len(back); i++ {
		if back[i] != ref[i] {
			t.Fatalf("sample %d after the unmute is %g, %g never muted", i, back[i], ref[i])
		}
	}
}

// TestTrackMaskHoldsForItsPattern is the rule of a slot's track mask: it masks the
// pattern it names whenever that begins in the slot, on the bar line after it was
// set too, and never the pattern playing until then or another after.
func TestTrackMaskHoldsForItsPattern(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	two := []Track{{Instr: InstrBass}, {Instr: InstrBass}}
	a := RegisterPattern(&Pattern{Name: "a", Steps: 16, Tracks: two})
	b := RegisterPattern(&Pattern{Name: "b", Steps: 16, Tracks: two})
	s := NewSequencer(MaxBPM, nil)
	mask := func() uint32 { return s.slots[3].player().mask }
	s.SetPattern(3, a, 0, false)
	s.Start()
	s.SetPattern(3, b, 0, true)
	s.SetMask(3, b, 1<<1)
	if mask() != ^uint32(0) {
		t.Fatalf("a, playing to the bar line, took b's mask: %b", mask())
	}
	s.Generate(make([]float64, SamplesPerBar(MaxBPM, Meter{})+1))
	if s.slots[3].activeID() != b || mask() != 1<<1 {
		t.Fatalf("b began on the bar line under mask %b", mask())
	}
	s.SetPattern(3, a, 0, false)
	if mask() != ^uint32(0) {
		t.Fatalf("a began under b's mask: %b", mask())
	}
	s.SetPattern(3, b, 0, false)
	if mask() != 1<<1 {
		t.Fatalf("b began again under mask %b", mask())
	}
}

// TestTransitionKeepsIncomingWhole is the rule a tier change broke: the incoming
// pattern's downbeat sounds at full level whatever the fade, and a build-up starts
// from as many tracks as the outgoing pattern sounded.
func TestTransitionKeepsIncomingWhole(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	note := []Step{{Pos: 0, Vel: 0.8, Dur: 4}}
	quiet := RegisterPattern(&Pattern{Name: "quiet", Steps: 16, Tracks: []Track{
		{Instr: InstrBass}, {Instr: InstrBass},
	}})
	full := RegisterPattern(&Pattern{Name: "full", Steps: 16, Tracks: []Track{
		{Instr: InstrBass, Events: note}, {Instr: InstrPad}, {Instr: InstrPad},
	}})
	peak := func(fade int) (float64, *Sequencer) {
		s := NewSequencer(MaxBPM, nil)
		s.SetPattern(1, quiet, 0, false)
		s.Start()
		s.setPattern(1, full, fade, true, true) // lands on the next downbeat, as a tier does
		s.Generate(make([]float64, SamplesPerBar(MaxBPM, Meter{})))
		buf := make([]float64, SamplesPerStep(MaxBPM))
		s.Generate(buf)
		var p float64
		for _, v := range buf {
			p = max(p, math.Abs(v))
		}
		return p, s
	}
	snap, _ := peak(0)
	faded, s := peak(AudioSampleRate)
	if faded < 0.99*snap {
		t.Errorf("a one-second fade plays the incoming downbeat at %.3f, a snap at %.3f", faded, snap)
	}
	if got := s.slots[1].revealN; got != 2 {
		t.Errorf("build-up starts from %d tracks, want the 2 the outgoing pattern sounded", got)
	}
}

// closeBuffer is a host's speakers in a test: it keeps what the mixer wrote and
// whether the engine closed it.
type closeBuffer struct {
	mu     sync.Mutex
	n      int
	closed bool
}

func (b *closeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n += len(p)
	return len(p), nil
}

func (b *closeBuffer) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return nil
}

// TestAHostSinkReplacesBackendDetection: a host that supplies its speakers gets
// the stream whatever backend name is set, and keeps them when the engine stops:
// the next run, after a scenario change, streams to the same speakers.
func TestAHostSinkReplacesBackendDetection(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()

	sink := &closeBuffer{}
	cfg := DefaultAudioConfig()
	cfg.Enabled = true
	cfg.BaseSounds = testBank()
	cfg.ForceBackend = BackendNameNull
	cfg.Sink = sink
	ae, err := NewAudioEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ae.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := ae.BackendName(); got != BackendNameHost {
		t.Fatalf("backend %q, want %q", got, BackendNameHost)
	}
	ae.Play(ae.SoundID("coin"))
	time.Sleep(3 * AudioBufferDuration)
	ae.Stop()

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.n == 0 || sink.closed {
		t.Fatalf("sink took %d bytes, closed %v; want written and left open", sink.n, sink.closed)
	}
}

// TestAFadeOutWaitsOnlyForAFadeSomeoneHears: a fade out waits its fade out where
// the stream reaches someone and a channel may still sound, and returns at once
// on the null backend, or with both channels muted once a pass wrote silence; a
// sound still playing as both are muted is faded
func TestAFadeOutWaitsOnlyForAFadeSomeoneHears(t *testing.T) {
	t.Cleanup(ResetRegistries)
	for _, c := range []struct {
		name               string
		null, muted, sound bool
		waits              bool
	}{
		{name: "heard", waits: true},
		{name: "on the null backend", null: true},
		{name: "muted, silence written", muted: true},
		{name: "muted as a sound plays", muted: true, sound: true, waits: true},
	} {
		ResetRegistries()
		cfg := DefaultAudioConfig()
		cfg.Enabled = true
		cfg.BaseSounds = testBank()
		cfg.ForceBackend = BackendNameNull
		if !c.null {
			cfg.Sink = &closeBuffer{}
		}
		ae, err := NewAudioEngine(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := ae.Start(); err != nil {
			t.Fatalf("%s: start: %v", c.name, err)
		}
		if c.sound && !ae.Play(ae.SoundID("ring")) {
			t.Fatalf("%s: the ring was refused", c.name)
		}
		for deadline := time.Now().Add(5 * time.Second); ae.mixer.silent.Load() == c.sound; {
			if time.Now().After(deadline) {
				t.Fatalf("%s: no pass wrote what it plays", c.name)
			}
			time.Sleep(time.Millisecond)
		}
		ae.SetSfxMuted(c.muted)
		ae.SetMusicMuted(c.muted)
		begun := time.Now()
		ae.FadeOut()
		took := time.Since(begun)
		ae.Stop()
		if waited := took >= AudioPauseFade; waited != c.waits {
			t.Errorf("%s: the fade out took %v, want it waited out %t", c.name, took, c.waits)
		}
	}
}

// handMixer is a mixer no goroutine runs, which a test steps a period at a time:
// its music a bass note a beat on the default voice, begun at full level, its
// stream written to out and its music recording kept
func handMixer(t *testing.T, out io.Writer) (m *Mixer, tap *bytes.Buffer) {
	t.Helper()
	t.Cleanup(ResetRegistries)
	var evs []Step
	for pos := 0; pos < 16; pos += 4 {
		evs = append(evs, Step{Pos: pos, Vel: 0.9, Dur: 3})
	}
	id := RegisterPattern(&Pattern{Name: "pulse", Steps: 16, Tracks: []Track{{Instr: InstrBass, Events: evs}}})
	m, tap = NewMixer(out, newSoundCache(), nil, AudioBufferDuration), &bytes.Buffer{}
	m.sequencer.SetPattern(slotBass, id, 0, false)
	m.apply(audioCmd{op: cmdMusicTap, w: tap})
	m.apply(audioCmd{op: cmdMusicStart})
	m.sequencer.startGain = 1
	return m, tap
}

// ears reads a stream's two channels back as samples
func ears(pcm []byte) (left, right []float64) {
	for i := 0; i+AudioBytesPerFrame <= len(pcm); i += AudioBytesPerFrame {
		left = append(left, float64(int16(binary.LittleEndian.Uint16(pcm[i:])))/32767)
		right = append(right, float64(int16(binary.LittleEndian.Uint16(pcm[i+2:])))/32767)
	}
	return left, right
}

// The score the tests of a stream with no bed play: a sound effect loud enough to
// duck the music and reach the limiter, then a pause held past its fade
const (
	scoreTicks              = 40
	scoreShot               = 4
	scorePause, scoreResume = 18, 26
)

// scoreShotBuffer is the score's sound effect, 0.4 s of a tone over full scale
func scoreShotBuffer() floatBuffer {
	shot := make(floatBuffer, 2*AudioSampleRate/5)
	for i := range shot {
		shot[i] = 1.5 * math.Sin(2*math.Pi*300*float64(i)/AudioSampleRate)
	}
	return shot
}

// playScore steps a mixer with no bed through the score and returns its music
// recording
func playScore(t *testing.T, out io.Writer) []byte {
	m, tap := handMixer(t, out)
	for tick := range scoreTicks {
		switch tick {
		case scoreShot:
			m.apply(audioCmd{op: cmdPlayBuffer, buf: scoreShotBuffer(), f1: 1})
		case scorePause, scoreResume:
			m.SetPaused(tick == scorePause)
		}
		m.renderTick()
	}
	return tap.Bytes()
}

// monoScore is the score as the mix of one channel makes it, each sample then
// written to both ears: the music under the duck, the sound effect, the pause's
// ramp and the limiter, and beside it the music alone. A stream with no bed is
// these bytes.
func monoScore(t *testing.T) (stream, tap []byte) {
	t.Helper()
	m, _ := handMixer(t, io.Discard)
	seq, shot, at := m.sequencer, scoreShotBuffer(), -1
	music := make([]float64, bufferFrames(AudioBufferDuration))
	delay := make([]float64, LimiterLookahead)
	duck, pause, env, gain, pos, lowest := 1.0, 1.0, 0.0, 1.0, 0, 1.0
	both := func(to []byte, v float64) []byte {
		pcm := uint16(int16(min(max(v, -1), 1) * 32767))
		return binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(to, pcm), pcm)
	}
	for tick := range scoreTicks {
		if tick == scoreShot {
			at = 0
		}
		paused := tick >= scorePause && tick < scoreResume
		clear(music)
		if !paused || pause > 0 {
			seq.Generate(music)
			for _, v := range music {
				tap = both(tap, v)
			}
		}
		target := 1.0
		if at >= 0 && at < len(shot) {
			target = MusicDuckAmount
		}
		for _, mus := range music {
			sfx := 0.0
			if at >= 0 && at < len(shot) {
				sfx, at = shot[at], at+1
			}
			coef := duckRel
			if target < duck {
				coef = duckAtk
			}
			duck += (target - duck) * coef
			if paused {
				pause = max(pause-pauseStep, 0)
			} else {
				pause = min(pause+pauseStep, 1)
			}
			v := (mus*duck + sfx) * pause
			if a := math.Abs(v); a > env {
				env = a
			} else {
				env *= limRel
			}
			want := 1.0
			if env > LimiterCeiling {
				want = LimiterCeiling / env
			}
			if want < gain {
				gain = max(want, gain-1.0/LimiterLookahead)
			} else {
				gain = min(want, gain+1.0/LimiterLookahead)
			}
			lowest = min(lowest, gain)
			stream = both(stream, delay[pos]*gain)
			delay[pos], pos = v, (pos+1)%LimiterLookahead
		}
	}
	if lowest == 1 || pause != 1 {
		t.Fatalf("the score took the limiter to %.2f and left the pause at %.2f: want it limited and resumed", lowest, pause)
	}
	return stream, tap
}

// TestWithNoBedBothEarsAreTheMonoMix: until a bed is set, the stream, the file a
// WAV sink keeps of it and the music recording are the one channel's mix in both
// ears, byte for byte, through a sound effect, the limiter and a pause.
func TestWithNoBedBothEarsAreTheMonoMix(t *testing.T) {
	want, wantTap := monoScore(t)
	t.Run("stream", func(t *testing.T) {
		var stream bytes.Buffer
		playScore(t, &stream)
		if !bytes.Equal(stream.Bytes(), want) {
			t.Errorf("the stream of %d bytes is not the mono mix's %d in both ears", stream.Len(), len(want))
		}
	})
	t.Run("WAV sink", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "stream.wav")
		sink, err := newWAVSink(path)
		if err != nil {
			t.Fatal(err)
		}
		playScore(t, sink)
		if err := sink.Close(); err != nil {
			t.Fatal(err)
		}
		var file bytes.Buffer
		writeWAVHeader(&file, uint32(len(want)))
		file.Write(want)
		if got, _ := os.ReadFile(path); !bytes.Equal(got, file.Bytes()) {
			t.Errorf("the file of %d bytes is not its header and the mono mix in both ears, %d", len(got), file.Len())
		}
	})
	t.Run("music recording", func(t *testing.T) {
		if tap := playScore(t, io.Discard); !bytes.Equal(tap, wantTap) {
			t.Errorf("the recording of %d bytes is not the music's %d in both ears", len(tap), len(wantTap))
		}
	})
}

// TestAnOfflineRenderHoldsNoBed: a render made offline is the same samples
// whatever bed the engine plays, since a corpus is rendered through it.
func TestAnOfflineRenderHoldsNoBed(t *testing.T) {
	ae := startNullEngine(t)
	slots := [MusicSlots]PatternID{PatternIDByName("beat"), PatternIDByName("tune")}
	renders := []struct {
		name   string
		render func() ([]float64, error)
	}{
		{"RenderMusic", func() ([]float64, error) {
			return ae.RenderMusic(slots, 140, Meter{}, 2, DefaultRootNote, ScalePhrygian, nil, 1)
		}},
		{"RenderTimeline", func() ([]float64, error) {
			return ae.RenderTimeline([][MusicSlots]PatternID{slots, {slots[0]}}, 140, Meter{}, DefaultRootNote, ScalePhrygian, nil, 1)
		}},
	}
	for _, r := range renders {
		t.Run(r.name, func(t *testing.T) {
			ae.SetBinaural(Binaural{})
			bare, err := r.render()
			if err != nil {
				t.Fatal(err)
			}
			ae.SetBinaural(Binaural{Carrier: 220, Beat: 10, Level: 0.5})
			ae.StartMusic()
			under, err := r.render()
			if err != nil || checkBuffer(t, r.name, bare) == 0 || !slices.Equal(bare, under) {
				t.Errorf("the render under a bed differs from the %d samples with none, err %v", len(bare), err)
			}
		})
	}
}

// bedStream steps a mixer with no music under a bed until it has risen to its
// level, then for hold periods more, after then when there is one, and returns
// the two ears of it all with the frame the hold begins on
func bedStream(t *testing.T, bed Binaural, hold int, then func(*Mixer)) (left, right []float64, at int) {
	t.Helper()
	var stream bytes.Buffer
	m, _ := handMixer(t, &stream)
	m.sequencer.SetPattern(slotBass, PatternSilence, 0, false)
	m.apply(audioCmd{op: cmdBinaural, bed: bed})
	for range int(MusicStartFadeIn/AudioBufferDuration) + 1 {
		m.renderTick()
	}
	at = stream.Len() / AudioBytesPerFrame
	if then != nil {
		then(m)
	}
	for range hold {
		m.renderTick()
	}
	left, right = ears(stream.Bytes())
	return left, right, at
}

// toneAt reads x's component at hz under a Hann window: its amplitude, and how
// far its frequency lies from hz by the phase it turns from the first half of x
// to the second
func toneAt(x []float64, hz float64) (amp, off float64) {
	half := len(x) / 2
	frame := func(at int) complex128 {
		var s complex128
		for i := range half {
			w := 1 - math.Cos(2*math.Pi*float64(i)/float64(half))
			s += complex(x[at+i]*w, 0) * cmplx.Rect(1, -2*math.Pi*hz*float64(at+i)/AudioSampleRate)
		}
		return s * complex(2/float64(half), 0)
	}
	a, b := frame(0), frame(half)
	turn := math.Remainder(cmplx.Phase(b)-cmplx.Phase(a), 2*math.Pi)
	return cmplx.Abs(a), turn * AudioSampleRate / (2 * math.Pi * float64(half))
}

// TestEachEarPlaysTheCarrierLessAndPlusHalfTheBeat: under a bed the left ear is
// one tone at the carrier less half the beat and the right one at it plus half,
// each at the bed's level and neither in the other's ear.
func TestEachEarPlaysTheCarrierLessAndPlusHalfTheBeat(t *testing.T) {
	const carrier, level = 220.0, 0.25
	for _, beat := range []float64{10, 25} {
		left, right, at := bedStream(t, Binaural{Carrier: carrier, Beat: beat, Level: level}, 20, nil)
		left, right = left[at:], right[at:]
		low, high := carrier-beat/2, carrier+beat/2
		lAmp, lOff := toneAt(left, low)
		rAmp, rOff := toneAt(right, high)
		lOther, _ := toneAt(left, high)
		rOther, _ := toneAt(right, low)
		t.Logf("beat %g Hz on %g: left %.4f Hz at %.4f, right %.4f Hz at %.4f; the other ear's tone at %.5f and %.5f",
			beat, carrier, low+lOff, lAmp, high+rOff, rAmp, lOther, rOther)
		if math.Abs(lOff) > 0.01 || math.Abs(rOff) > 0.01 || math.Abs(lAmp-level) > 0.01*level || math.Abs(rAmp-level) > 0.01*level {
			t.Errorf("beat %g: left %.4f Hz at %.4f and right %.4f Hz at %.4f, want %g and %g Hz at %g", beat, low+lOff, lAmp, high+rOff, rAmp, low, high, level)
		}
		if lOther > 0.01*level || rOther > 0.01*level {
			t.Errorf("beat %g: an ear holds the other's tone, at %.5f left and %.5f right", beat, lOther, rOther)
		}
	}
}

// TestAChangedBedKeepsEachEarsPhase: a new beat, carrier or level is moved to
// with each ear's tone carried on, so no sample steps further than a tone of
// the bed's level does, where a phase begun again or a level set at once would
// jump; it settles on the tone asked, and a bed set off fades on its own tone.
func TestAChangedBedKeepsEachEarsPhase(t *testing.T) {
	const level = 0.25
	from := Binaural{Carrier: 220, Beat: 10, Level: level}
	for _, to := range []Binaural{{Carrier: 220, Beat: 25, Level: level}, {Carrier: 330, Beat: 10, Level: level}, {}} {
		left, right, at := bedStream(t, from, 80, func(m *Mixer) { m.apply(audioCmd{op: cmdBinaural, bed: to}) })
		steep := level*2*math.Pi*(max(from.Carrier, to.Carrier)+max(from.Beat, to.Beat)/2)/AudioSampleRate + 2.0/32767
		for ear, x := range [][]float64{left[at-1:], right[at-1:]} {
			for i := 1; i < len(x); i++ {
				if d := math.Abs(x[i] - x[i-1]); d > steep {
					t.Fatalf("to %+v: ear %d steps %.4f at sample %d of the change, a tone's steepest being %.4f", to, ear, d, i, steep)
				}
			}
		}
		// the last second is twelve time constants into the glide; an ear at rest writes zeros
		last := right[len(right)-AudioSampleRate:]
		if amp, off := toneAt(last, to.Carrier+to.Beat/2); to.Level == 0 && checkBuffer(t, "off", last) != 0 ||
			to.Level > 0 && (math.Abs(amp-level) > 0.01*level || math.Abs(off) > 0.01) {
			t.Errorf("to %+v: the right ear settled at %.4f, %.3f Hz from %g", to, amp, off, to.Carrier+to.Beat/2)
		}
		if _, off := toneAt(right[at:at+AudioSampleRate], from.Carrier+from.Beat/2); to.Level == 0 && math.Abs(off) > 0.01 {
			t.Errorf("set off, the right ear fades %.3f Hz from the %g it played", off, from.Carrier+from.Beat/2)
		}
	}
}

// TestASoundEffectDoesNotDuckTheBed: the bed holds its level while a sounding
// effect ducks the music under it.
func TestASoundEffectDoesNotDuckTheBed(t *testing.T) {
	const level = 0.25
	var mix *Mixer
	left, _, at := bedStream(t, Binaural{Carrier: 220, Beat: 10, Level: level}, 10, func(m *Mixer) {
		mix = m
		m.apply(audioCmd{op: cmdPlayBuffer, buf: make(floatBuffer, AudioSampleRate), f1: 1}) // a second of silence ducks as any sound
	})
	if amp, _ := toneAt(left[at+len(left[at:])/2:], 215); mix.duckGain > MusicDuckAmount+0.01 || math.Abs(amp-level) > 0.01*level {
		t.Errorf("under a duck of %.2f the left ear plays at %.4f, want the bed's %g", mix.duckGain, amp, level)
	}
}

// TestTheBedComesInWithTheMusic: when the music starts the bed rises from
// silence over the music's own fade-in, never at the level it was left at.
func TestTheBedComesInWithTheMusic(t *testing.T) {
	const level = 0.25
	fade := int(MusicStartFadeIn.Seconds() * AudioSampleRate)
	left, _, at := bedStream(t, Binaural{Carrier: 220, Beat: 10, Level: level}, fade/bufferFrames(AudioBufferDuration)+2, func(m *Mixer) {
		m.apply(audioCmd{op: cmdMusicStop})
		m.apply(audioCmd{op: cmdMusicStart})
	})
	// the fade lags the stream by the limiter's look-ahead
	in := left[at+LimiterLookahead:]
	first, half, whole := checkBuffer(t, "first", in[:fade/100]), checkBuffer(t, "half", in[:fade/2]), checkBuffer(t, "whole", in[fade:])
	if first > 0.02*level || half > 0.51*level || whole < 0.99*level {
		t.Errorf("the bed peaks at %.4f in the fade's first hundredth, %.4f by its half and %.4f after it, of %g", first, half, whole, level)
	}
}

// TestTheLimiterHoldsBothEarsUnderItsCeiling: a bed and music that pass full
// scale together sound in each ear under the ceiling, by what the release gives
// back over the look-ahead, as one channel's mix does.
func TestTheLimiterHoldsBothEarsUnderItsCeiling(t *testing.T) {
	var stream bytes.Buffer
	m, _ := handMixer(t, &stream)
	m.apply(audioCmd{op: cmdBinaural, bed: Binaural{Carrier: 220, Beat: 10, Level: 1}})
	for range 60 {
		m.renderTick()
	}
	held := LimiterCeiling * math.Pow(limRel, -(LimiterLookahead+1))
	left, right := ears(stream.Bytes())
	l, r := checkBuffer(t, "left", left), checkBuffer(t, "right", right)
	t.Logf("a bed at full scale over the music peaks at %.4f left and %.4f right, the ceiling %.2f held to %.4f", l, r, LimiterCeiling, held)
	if l > held || r > held || l < LimiterCeiling/2 || r < LimiterCeiling/2 {
		t.Errorf("the ears peak at %.4f and %.4f, want each within the %.4f the limiter holds", l, r, held)
	}
}

// TestTheMusicRecordingIsWhatPlaysInBothEars: under a bed the music recording
// holds each ear's own tone, the frames the stream plays a look-ahead later.
func TestTheMusicRecordingIsWhatPlaysInBothEars(t *testing.T) {
	var stream bytes.Buffer
	m, tap := handMixer(t, &stream)
	m.apply(audioCmd{op: cmdBinaural, bed: Binaural{Carrier: 220, Beat: 10, Level: 0.2}})
	for range 30 {
		m.renderTick()
	}
	ahead := LimiterLookahead * AudioBytesPerFrame
	if !bytes.Equal(stream.Bytes()[ahead:], tap.Bytes()[:tap.Len()-ahead]) {
		t.Fatal("the recording is not the stream a look-ahead before it plays")
	}
	if left, right := ears(tap.Bytes()); slices.Equal(left, right) {
		t.Error("the recording's two ears are one channel: the bed is not in it")
	}
}

// placedTone is a sine at hz, half scale, for a tenth of a second
func placedTone(hz float64) floatBuffer {
	tone := make(floatBuffer, AudioSampleRate/10)
	for i := range tone {
		tone[i] = 0.5 * math.Sin(2*math.Pi*hz*float64(i)/AudioSampleRate)
	}
	return tone
}

// playPlaced is what a mixer with nothing else sounding plays of a tone placed at
// at, in each ear, read until the tone has passed through the limiter
func playPlaced(tone floatBuffer, at Placement) (left, right []float64) {
	var out bytes.Buffer
	m := NewMixer(&out, newSoundCache(), nil, AudioBufferDuration)
	m.admit(activeSound{st: SoundNone, buffer: tone, volume: 1, placing: at.placing()})
	for range 6 {
		m.renderTick()
	}
	return ears(out.Bytes())
}

// placedReads is every sample an active sound placed at at reads of tone
func placedReads(tone floatBuffer, at Placement) []float64 {
	s := activeSound{buffer: tone, volume: 1, placing: at.placing()}
	var got []float64
	for s.pos < len(s.buffer) {
		got = append(got, s.read())
	}
	return got
}

func rms(x []float64) float64 {
	sum := 0.0
	for _, v := range x {
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(x)))
}

// TestAPlacementPansAtEqualPower: a sound panned hard left is silent in the right
// ear, and wherever it is panned its two ears hold the power the middle's hold.
func TestAPlacementPansAtEqualPower(t *testing.T) {
	cl, cr := playPlaced(placedTone(440), Placement{})
	if !slices.Equal(cl, cr) {
		t.Fatal("a sound in the middle differs between the ears")
	}
	middle := 2 * rms(cl) * rms(cl)
	for _, pan := range []float64{-1, -0.4, 0.7} {
		l, r := playPlaced(placedTone(440), Placement{Pan: pan})
		if power := rms(l)*rms(l) + rms(r)*rms(r); math.Abs(power/middle-1) > 0.01 {
			t.Errorf("pan %.1f holds %.4f of the middle's power, want 1", pan, power/middle)
		}
		if pan == -1 && rms(r) != 0 {
			t.Errorf("a sound panned hard left sounds in the right ear at %.4f", rms(r))
		}
	}
}

// TestAPlacementsPitchStepsThroughItsSound: twelve semitones up a sound plays in
// half its time at twice its frequency, twelve down in twice its time at half.
func TestAPlacementsPitchStepsThroughItsSound(t *testing.T) {
	crossings := func(x []float64) int {
		n := 0
		for i := 1; i < len(x); i++ {
			if (x[i-1] < 0) != (x[i] < 0) {
				n++
			}
		}
		return n
	}
	tone := placedTone(440)
	base := crossings(placedReads(tone, Placement{}))
	for _, c := range []struct {
		pitch, ratio float64
	}{{12, 0.5}, {-12, 2}} {
		got := placedReads(tone, Placement{Pitch: c.pitch})
		if want := float64(len(tone)) * c.ratio; math.Abs(float64(len(got))-want) > 1 {
			t.Errorf("at %+.0f semitones the sound reads %d samples, want %.0f", c.pitch, len(got), want)
		}
		if n := crossings(got); math.Abs(float64(n)-float64(base)) > 2 {
			t.Errorf("at %+.0f semitones the sound crosses zero %d times, want the %d of its own cycles", c.pitch, n, base)
		}
	}
}

// TestAPlacementsCutoffTakesOffTheHighs: a low-pass at 500 Hz keeps a 100 Hz tone
// and takes a 6 kHz one down past a tenth of its level.
func TestAPlacementsCutoffTakesOffTheHighs(t *testing.T) {
	at := Placement{Cutoff: 500}
	if low, tone := placedReads(placedTone(100), at), placedTone(100); rms(low[len(low)/2:]) < 0.9*rms(tone) {
		t.Errorf("the cutoff keeps %.2f of a 100 Hz tone, want over 0.9", rms(low[len(low)/2:])/rms(tone))
	}
	if high, tone := placedReads(placedTone(6000), at), placedTone(6000); rms(high[len(high)/2:]) > 0.1*rms(tone) {
		t.Errorf("the cutoff keeps %.2f of a 6 kHz tone, want under 0.1", rms(high[len(high)/2:])/rms(tone))
	}
}

// TestALoopedSoundRepeatsWithoutASeam: a sound that sets loop renders one take at
// its own pitch and length whose first sample follows its last as any sample
// follows the one before, where the same sound without loop steps at its end.
func TestALoopedSoundRepeatsWithoutASeam(t *testing.T) {
	const hz, seconds = 100.3, 0.5
	def := &SoundDef{Name: "hum", Duration: seconds, Raw: true, Loop: true,
		Layer: []Layer{{Source: Source{Kind: "osc", Wave: "sine", Freq: hz}}}}
	if err := ValidateSound(def); err != nil {
		t.Fatal(err)
	}
	takes := RenderVariants(def, SoundShape{Pitch: 1, Length: 2})
	if len(takes) != 1 || len(takes[0]) != samplesOf(seconds) {
		t.Fatalf("a loop of %g s rendered %d takes, the first of %d samples: want one of %d", seconds, len(takes), len(takes[0]), samplesOf(seconds))
	}
	x, steepest := takes[0], 2*math.Pi*hz/AudioSampleRate
	if seam := math.Abs(x[0] - x[len(x)-1]); seam > 1.01*steepest {
		t.Errorf("the loop steps %.4f from its last sample to its first, a %g Hz tone's steepest being %.4f", seam, hz, steepest)
	}
	if _, off := toneAt(x[len(x)/2:], hz); math.Abs(off) > 0.05 {
		t.Errorf("the loop plays %.3f Hz off the %g it was written at", off, hz)
	}
	plain := *def
	plain.Loop, plain.Variants = false, 1
	if y := RenderVariants(&plain, SoundShape{})[0]; math.Abs(y[0]-y[len(y)-1]) < 10*steepest {
		t.Errorf("the same sound without loop steps only %.4f at its end: the test's tone proves no seam", math.Abs(y[0]-y[len(y)-1]))
	}
	def.Velocities = []float64{0.5, 1}
	if ValidateSound(def) == nil {
		t.Error("a loop with velocity layers validates")
	}
}

// droneTone is a take a drone repeats whole: a quarter second of a sine at half
// scale, which a multiple of 4 Hz fills with whole cycles
func droneTone(hz float64) floatBuffer {
	tone := make(floatBuffer, AudioSampleRate/4)
	for i := range tone {
		tone[i] = 0.5 * math.Sin(2*math.Pi*hz*float64(i)/AudioSampleRate)
	}
	return tone
}

// droneMixer is a mixer no goroutine runs, its music silent, holding each take
// as a sound of its own from SoundID 1
func droneMixer(t *testing.T, out io.Writer, takes ...floatBuffer) *Mixer {
	t.Helper()
	m, _ := handMixer(t, out)
	m.sequencer.SetPattern(slotBass, PatternSilence, 0, false)
	for i, take := range takes {
		m.cache.replace(SoundID(i+1), []floatBuffer{take})
	}
	return m
}

func setDrone(m *Mixer, slot int, st SoundID, vol float64, at Placement) {
	m.apply(audioCmd{op: cmdDrone, slot: int8(slot), sound: st, f1: vol, place: at.placing()})
}

// TestADroneRepeatsItsSoundAtTheLevelAsked: a drone plays its take over and over
// as one tone at its level under the sfx volume, silent under the sfx mute and
// back as it lifts, and ducks no music while it sounds.
func TestADroneRepeatsItsSoundAtTheLevelAsked(t *testing.T) {
	const hz, vol, sfx = 220.0, 0.8, 0.5
	var stream bytes.Buffer
	m := droneMixer(t, &stream, droneTone(hz))
	m.SetSfxVolume(sfx)
	setDrone(m, 0, 1, vol, Placement{})
	second := int(time.Second / AudioBufferDuration)
	sounding := func(what string, want float64) {
		t.Helper()
		stream.Reset()
		for range 2 * second {
			m.renderTick()
		}
		left, right := ears(stream.Bytes())
		amp, off := toneAt(left[len(left)/2:], hz)
		if !slices.Equal(left, right) || math.Abs(amp-want) > 0.01*vol || want > 0 && math.Abs(off) > 0.01 {
			t.Errorf("%s: the drone plays %.4f, %.3f Hz off %g, want %.4f in both ears alike", what, amp, off, hz, want)
		}
	}
	sounding("held", 0.5*vol*sfx)
	if m.duckGain != 1 {
		t.Errorf("a sounding drone ducks the music to %.2f", m.duckGain)
	}
	m.SetSfxMuted(true)
	sounding("muted", 0)
	m.SetSfxMuted(false)
	sounding("unmuted", 0.5*vol*sfx)
}

// TestADroneMovesToWhatIsAskedWithoutAStep: a new level, pan, pitch or cutoff is
// glided to and another sound waits for the one sounding to fade, so no sample
// steps further than the tone does; let go, the slot falls silent.
func TestADroneMovesToWhatIsAskedWithoutAStep(t *testing.T) {
	const low, high, vol = 220.0, 440.0, 0.8
	var stream bytes.Buffer
	m := droneMixer(t, &stream, droneTone(low), droneTone(high))
	moves := []func(){
		func() { setDrone(m, 3, 1, vol, Placement{}) },
		func() { setDrone(m, 3, 1, vol/4, Placement{Pan: -1}) },
		func() { setDrone(m, 3, 1, vol, Placement{Pan: 0.5, Pitch: 12, Cutoff: 900}) },
		func() { setDrone(m, 3, 2, vol, Placement{}) },
		func() { setDrone(m, 3, SoundNone, 0, Placement{}) },
	}
	for _, move := range moves {
		move()
		for range int(time.Second / AudioBufferDuration) {
			m.renderTick()
		}
	}
	left, right := ears(stream.Bytes())
	// an ear's gain is at most the square root of two, the pitch an octave up
	steepest := 0.5*vol*math.Sqrt2*2*math.Pi*2*high/AudioSampleRate + 2.0/32767
	for ear, x := range [][]float64{left, right} {
		for i := 1; i < len(x); i++ {
			if d := math.Abs(x[i] - x[i-1]); d > steepest {
				t.Fatalf("ear %d steps %.4f at %.2f s, a tone's steepest being %.4f", ear, d, float64(i)/AudioSampleRate, steepest)
			}
		}
	}
	at := func(move int) []float64 { return left[(4*move+3)*AudioSampleRate/4 : (move+1)*AudioSampleRate] }
	if amp, _ := toneAt(at(1), low); math.Abs(amp-0.5*vol/4*math.Sqrt2) > 0.01*vol {
		t.Errorf("panned hard left at a quarter the level, the left ear plays %.4f, want %.4f", amp, 0.5*vol/4*math.Sqrt2)
	}
	if amp, off := toneAt(at(3), high); math.Abs(amp-0.5*vol) > 0.01*vol || math.Abs(off) > 0.01 {
		t.Errorf("given another sound, the slot plays %.4f, %.3f Hz off %g, want %.4f", amp, off, high, 0.5*vol)
	}
	if peak := checkBuffer(t, "let go", at(4)); peak != 0 || m.drones[3].buf != nil {
		t.Errorf("let go, the slot still sounds at %.5f", peak)
	}
}

// TestSetDroneHoldsASoundAtItsSfxLevel: the engine sends a drone at its level of
// the sound's own sfx level, and refuses a slot it has none of.
func TestSetDroneHoldsASoundAtItsSfxLevel(t *testing.T) {
	ae := startNullEngine(t, func(c *AudioConfig) { c.SfxLevels = map[string]float64{"bell": 0.6} })
	if ae.SetDrone(DroneSlots, Drone{Sound: ae.SoundID("bell"), Level: 1}) {
		t.Error("a slot past the last was taken")
	}
	if !ae.SetDrone(1, Drone{Sound: ae.SoundID("bell"), Level: 0.5, At: Placement{Gain: -20}}) || !ae.SetDrone(2, Drone{Sound: ae.SoundID("bell")}) {
		t.Fatal("a drone was refused")
	}
	time.Sleep(3 * AudioBufferDuration)
	ae.Stop()
	if !ae.mixer.Wait(testStopWait) {
		t.Fatal("mix goroutine still running; reading its drones would race")
	}
	if d := ae.mixer.drones[1]; d.want != ae.SoundID("bell") || math.Abs(d.vol-0.5*0.6*0.1) > 1e-9 {
		t.Errorf("the drone is sound %d at %.4f, want %d at %.4f", d.want, d.vol, ae.SoundID("bell"), 0.5*0.6*0.1)
	}
	if d := ae.mixer.drones[2]; d.want != SoundNone || d.vol != 0 {
		t.Errorf("a drone of no level holds sound %d at %.4f", d.want, d.vol)
	}
}

// oneNote registers a one-note pattern for a role at the given tiers
func oneNote(name string, r Role, tiers uint8) PatternID {
	return RegisterPattern(&Pattern{Name: name, Steps: 16, Role: r, Groups: []string{"g"}, Tiers: tiers,
		Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.6, Dur: 8}}}}})
}

// TestTransitionMidFadeKeepsTails is the rule a quick second transition broke: a
// slot replaced again while its last pattern still fades keeps both tails ringing.
func TestTransitionMidFadeKeepsTails(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	a, b, c := oneNote("a", RoleNone, 0), oneNote("b", RoleNone, 0), oneNote("c", RoleNone, 0)
	s := NewSequencer(MaxBPM, nil)
	s.SetPattern(1, a, 0, false)
	s.Start()
	step := make([]float64, SamplesPerStep(MaxBPM))
	s.Generate(step)
	s.SetPattern(1, b, AudioSampleRate, false)
	s.Generate(step)
	s.SetPattern(1, c, AudioSampleRate, false)
	ss := &s.slots[1]
	ringing := 0
	for i := range ss.players {
		if i != ss.live && ss.gain[i] > 0 {
			ringing++
		}
	}
	if ss.activeID() != c || ringing != 2 {
		t.Errorf("live %d with %d tails ringing, want %d with 2", ss.activeID(), ringing, c)
	}
}

// TestBassHoldsThroughTiers is the anchor rule: a tier change keeps the bass whose
// pattern still covers the tier while the other drawn slots redraw.
func TestBassHoldsThroughTiers(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	calm, normal := uint8(1<<IntensityCalm), uint8(1<<IntensityNormal)
	oneNote("r1", RoleRhythm, calm)
	r2 := oneNote("r2", RoleRhythm, normal)
	oneNote("m", RoleMelody, calm|normal)
	b1 := oneNote("b1", RoleBass, calm|normal)
	oneNote("b2", RoleBass, normal)
	s := NewSequencer(MaxBPM, nil)
	s.arr = buildArrangement()
	s.SetIntensity(IntensityCalm, 0, false, false)
	s.Start()
	s.Generate(make([]float64, SamplesPerBar(MaxBPM, Meter{})))
	s.SetIntensity(IntensityNormal, 0, false, false)
	if got := s.slots[slotBass].activeID(); got != b1 {
		t.Errorf("bass moved to %d, want %d held", got, b1)
	}
	if got := s.slots[0].activeID(); got != r2 {
		t.Errorf("rhythm on %d, want the tier's %d", got, r2)
	}
}

// TestDrawsWorkThroughThePool is the rule that a pool's members are each drawn once
// before any repeats, so a held tier does not replay one pattern.
func TestDrawsWorkThroughThePool(t *testing.T) {
	s := NewSequencer(MaxBPM, nil)
	pool := []PatternID{101, 102, 103}
	seen := map[PatternID]bool{}
	for range pool {
		seen[s.draw(pool, PatternSilence, true)] = true
	}
	if len(seen) != len(pool) {
		t.Errorf("three draws from three members hit %d of them", len(seen))
	}
}

// TestDrawsFollowTheMotif is the continuity rule: a tier change draws the playing
// motif's member of the new pool, and a phrase variation draws another motif's.
func TestDrawsFollowTheMotif(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	motif := func(name, m string) PatternID {
		return RegisterPattern(&Pattern{Name: name, Steps: 16, Motif: m,
			Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.5}}}}})
	}
	a1, a2, b1, b2 := motif("a1", "a"), motif("a2", "a"), motif("b1", "b"), motif("b2", "b")
	s := NewSequencer(MaxBPM, nil)
	pool := []PatternID{a2, b1, b2}
	for range 3 {
		if got := s.draw(pool, a1, true); got != a2 {
			t.Fatalf("a tier change on motif a drew %d, want %d", got, a2)
		}
		if got := s.draw(pool, a1, false); got == a2 {
			t.Fatal("a phrase variation on motif a drew motif a again")
		}
	}
}

// TestThemesDrawEvenly is the rule that a pool's themes take turns whatever their
// number of patterns: a motif of three members is drawn as often as a pattern alone.
func TestThemesDrawEvenly(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	var pool []PatternID
	for _, m := range []string{"a", "a", "a", "b", ""} {
		pool = append(pool, RegisterPattern(&Pattern{Name: fmt.Sprint("p", len(pool)), Steps: 16, Motif: m,
			Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.5}}}}}))
	}
	s := NewSequencer(MaxBPM, nil)
	drawn := map[PatternID]int{}
	for range 30 {
		drawn[s.draw(pool, PatternSilence, true)]++
	}
	if a := drawn[pool[0]] + drawn[pool[1]] + drawn[pool[2]]; a != 10 || drawn[pool[3]] != 10 || drawn[pool[4]] != 10 {
		t.Errorf("30 draws took motif a %d times, b %d and the pattern alone %d, want 10 each", a, drawn[pool[3]], drawn[pool[4]])
	}
	if lo, hi := min(drawn[pool[0]], drawn[pool[1]], drawn[pool[2]]), max(drawn[pool[0]], drawn[pool[1]], drawn[pool[2]]); hi-lo > 1 {
		t.Errorf("motif a's members were drawn %d to %d times, want them level", lo, hi)
	}
}

// TestGroupsTakeTurns is the rule of a move's draw: every group plays before one
// returns, and the music never goes straight back to the group it just left.
func TestGroupsTakeTurns(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	const groups = 5
	for g := range groups {
		registerDrawn(fmt.Sprint("r", g), RoleRhythm, fmt.Sprint(g))
		registerDrawn(fmt.Sprint("m", g), RoleMelody, fmt.Sprint(g))
	}
	s := NewSequencer(MaxBPM, nil)
	s.arr = buildArrangement()
	s.SetIntensity(IntensityCalm, 0, false, false)
	visits := []int{s.group}
	for range 4*groups - 1 {
		s.setGroup(s.otherGroup(IntensityCalm))
		visits = append(visits, s.group)
	}
	for i, g := range visits {
		if i >= 2 && g == visits[i-2] {
			t.Fatalf("move %d went straight back to group %d: %v", i, g, visits)
		}
		if round := visits[i-i%groups : i]; slices.Contains(round, g) {
			t.Fatalf("group %d returned before every group had played: %v", g, visits)
		}
	}
}

// TestHeldMoveKeepsTheMelody is the rule of the rest before a move: the melody
// rests only into a downbeat that will move it, so a tier change inside the
// variation gap, which holds the move a phrase, leaves the melody sounding.
func TestHeldMoveKeepsTheMelody(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	calm, normal := uint8(1<<IntensityCalm), uint8(1<<IntensityNormal)
	for _, g := range []string{"x", "y"} {
		for name, tiers := range map[string]uint8{"r": calm | normal, "mc": calm, "mn": normal} {
			role := RoleMelody
			if name == "r" {
				role = RoleRhythm
			}
			RegisterPattern(&Pattern{Name: g + name, Steps: 16, Role: role, Groups: []string{g}, Tiers: tiers,
				Tracks: []Track{{Instr: InstrBass, Events: []Step{{Pos: 0, Vel: 0.5, Dur: 1}}}}})
		}
	}
	s := NewSequencer(MaxBPM, nil)
	s.arr = buildArrangement()
	s.SetIntensity(IntensityCalm, 0, false, false)
	first := s.group
	s.Start()
	bar := make([]float64, SamplesPerBar(MaxBPM, Meter{}))
	move := GroupPhrases * PhraseBars
	for b := 0; b < move+PhraseBars+1; b++ {
		if b == move-2 {
			s.SetIntensity(IntensityNormal, 0, true, false) // lands two bars before the move
		}
		s.Generate(bar)
		if b >= move-2 && b <= move+1 && s.slots[1].activeID() == PatternSilence {
			t.Fatalf("bar %d has no melody: the held move rested it", b)
		}
	}
	if s.group == first {
		t.Errorf("still in the first group a phrase after the held move")
	}
}

// TestKeySetAgainKeepsTheChord is the rule that only another progression starts
// from its first chord: the key or the same progression set again mid-run leaves
// the bar on the chord it had, in step with a phrase written across the chords.
func TestKeySetAgainKeepsTheChord(t *testing.T) {
	s := NewSequencer(MaxBPM, nil)
	s.SetHarmonyCfg(DefaultRootNote, ScalePhrygian, []int{0, 3, 5, 6})
	s.Start()
	s.Generate(make([]float64, 2*SamplesPerBar(MaxBPM, Meter{})+1))
	s.SetHarmonyCfg(DefaultRootNote+2, ScaleMinor, nil)
	s.SetHarmonyCfg(0, -1, []int{0, 3, 5, 6})
	if got := s.harmony.chordRoot(); got != 5 {
		t.Errorf("the third bar's chord is %d after the key was set again, want 5", got)
	}
	s.SetHarmonyCfg(0, -1, []int{2, 4})
	if got := s.harmony.chordRoot(); got != 2 {
		t.Errorf("another progression starts on %d, want its first chord 2", got)
	}
}

// TestPatternMacrosExpand is the rule that a music document's macros expand before
// its keys are checked: a note line written once arrives as its notes.
func TestPatternMacrosExpand(t *testing.T) {
	doc := `
[macros.Note]
params = { pos = "int", deg = "int" }
body = { pos = "${pos}", deg = "${deg}", vel = 0.5 }
[[pattern]]
name = "m"
steps = 16
[[pattern.track]]
instr = "lead"
event = [{ macro = "Note", each = { pos = [0, 4, 8], deg = [0, 2, 4] } }]
`
	pats, err := LoadPatternsTOML([]byte(doc))
	if err != nil || len(pats) != 1 {
		t.Fatalf("load: %v, %d patterns", err, len(pats))
	}
	ev := pats[0].Tracks[0].Events
	if len(ev) != 3 || ev[2].Pos != 8 || ev[2].Deg != 4 {
		t.Errorf("events %v, want three notes ending on pos 8 deg 4", ev)
	}
}

// authoredMusic and authoredSounds stand in for documents a person wrote: a
// comment of the file's, macros under one of their own, an entry a macro writes
// and one no macro fits, each under a comment, a banner or one touching its
// header, and a comment inside an entry.
const authoredMusic = `# A tune as its author wrote it.

[macros.Hit]
params = { pos = "int", vel = "float" }
defaults = { vel = 1.0 }
body = { pos = "${pos}", vel = "${vel}" }

# a lane is one drum at every pos
[macros.Lane]
params = { instr = "string", pos = "array" }
body = { instr = "${instr}", event = [{ macro = "Hit", each = { pos = "${pos}" } }] }

# ---------------
# the rhythm

[[pattern]]
name = "beat"
steps = 16
[[pattern.track]]
macro = "Lane"
instr = "kick"
pos = [0, 4, 8, 12]

# the line bends
[[pattern]]
name = "line"
steps = 16
[[pattern.track]]
instr = "lead"
# no macro writes a bend
event = [{ pos = 0, vel = 0.5, deg = 2, bend = 1.0 }]

[[song]]
name = "tune"
bpm = 120
root = 40
scale = "minor"
bars = [["beat", "line"]]
`

const authoredSounds = `# Sounds as their author wrote them.

include = [ "more.toml" ] # beside this file

# a blip is one sine
[macros.Blip]
params = { name = "string", freq = "float" }
body = { name = "${name}", duration = 0.1, layer = [{ source = { kind = "osc", wave = "sine", freq = "${freq}" } }] }

# the low one
[[sound]]
macro = "Blip"
name = "low"
freq = 220

[[sound]]
name = "hiss"
duration = 0.05
[[sound.layer]]
# no macro writes noise
source = { kind = "noise" }

[[voice]]
name = "lead"
wave = "square"
`

// asAuthored fails unless out, a save over src, holds src up to its first entry
// byte for byte and each of wants among the entries after it
func asAuthored(t *testing.T, src, out []byte, first string, wants ...string) {
	t.Helper()
	own := src[:bytes.Index(src, []byte(first))]
	if !bytes.HasPrefix(out, own) {
		t.Fatalf("the source's own text moved:\n%s", out)
	}
	for _, want := range wants {
		if !bytes.Contains(out[len(own):], []byte(want)) {
			t.Errorf("the entries lack %q:\n%s", want, out[len(own):])
		}
	}
}

// TestSavedMusicIsStillItsAuthors is the rule that a save keeps what a music
// document's author wrote: its macros and its own comments byte for byte, the
// comment above each entry, an edited entry as the invocation that still writes
// it, one no macro fits written out beside it, and what the session holds.
func TestSavedMusicIsStillItsAuthors(t *testing.T) {
	src := []byte(authoredMusic)
	f, err := LoadPatternFile(src)
	if err != nil {
		t.Fatal(err)
	}
	f.Pattern[0].Track[0].Event = f.Pattern[0].Track[0].Event[:2]
	out, err := SavePatternFile(src, f)
	if err != nil {
		t.Fatal(err)
	}
	asAuthored(t, src, out, "# -----",
		"# ---------------\n# the rhythm\n\n[[pattern]]\nname = \"beat\"\n",
		"macro = \"Lane\"\ninstr = \"kick\"\npos = [0, 4]\n",
		"# the line bends\n[[pattern]]\nname = \"line\"\n",
		"[[pattern.track.event]]\nbend = 1.0\ndeg = 2\npos = 0\nvel = 0.5\n")
	want, _ := MarshalPatternFile(f)
	if got, err := reloaded(loadPatternSpecFile, out); err != nil || !bytes.Equal(got, want) {
		t.Errorf("the saved document loads to other definitions (%v):\n%s", err, out)
	}
}

// TestSavedSoundsAreStillTheirAuthors is the same rule for a sound document,
// whose include stays as written where the session holds the same.
func TestSavedSoundsAreStillTheirAuthors(t *testing.T) {
	src := []byte(authoredSounds)
	f, err := decodeSpecFile(src)
	if err != nil {
		t.Fatal(err)
	}
	f.Sound[0].Layer[0].Source.Freq = 330
	out, err := SaveSoundsFile(src, f)
	if err != nil {
		t.Fatal(err)
	}
	asAuthored(t, src, out, "# the low one",
		"# the low one\n[[sound]]\nmacro = \"Blip\"\nfreq = 330.0\nname = \"low\"\n",
		"[sound.layer.source]\nkind = \"noise\"\n")
	want, _ := MarshalSoundsFile(f)
	if got, err := reloaded(decodeSpecFile, out); err != nil || !bytes.Equal(got, want) {
		t.Errorf("the saved document loads to other definitions (%v):\n%s", err, out)
	}
}

// TestACommentFollowsItsEntryByName is the rule that the comment above an
// entry is that entry's: it moves with it and goes when the session renames or
// removes it, and a table that expands to several entries loses its own, no
// one entry being what it stood above, while the tables beside it keep theirs.
func TestACommentFollowsItsEntryByName(t *testing.T) {
	src := []byte(authoredMusic)
	f, err := LoadPatternFile(src)
	if err != nil {
		t.Fatal(err)
	}
	save := func(src []byte, f *PatternSpecFile) string {
		out, err := SavePatternFile(src, f)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	beat, line := f.Pattern[0], f.Pattern[1]
	banner := "# ---------------\n# the rhythm\n\n[[pattern]]\nname = \"beat\"\n"
	note := "# the line bends\n[[pattern]]\nname = \"line\"\n"
	moved := save(src, &PatternSpecFile{Pattern: []*PatternDef{line, beat}})
	if at := strings.Index(moved, banner); at < 0 || !strings.Contains(moved[:at], note) {
		t.Errorf("a comment did not move with its entry:\n%s", moved)
	}
	solo := *line
	solo.Name = "solo"
	gone := save(src, &PatternSpecFile{Pattern: []*PatternDef{&solo}})
	asAuthored(t, src, []byte(gone), "# -----")
	if strings.Contains(gone, "# the rhythm") || strings.Contains(gone, "# the line bends") {
		t.Errorf("a removed or a renamed entry kept its comment:\n%s", gone)
	}
	pair := []byte("[macros.Pair]\nparams = { name = \"string\" }\n" +
		"body = [{ name = \"${name}_a\", steps = 16, track = [] }, { name = \"${name}_b\", steps = 16, track = [] }]\n\n" +
		"# both halves\n[[pattern]]\nmacro = \"Pair\"\nname = \"half\"\n\n# alone\n[[pattern]]\nname = \"one\"\nsteps = 16\ntrack = []\n")
	g, err := LoadPatternFile(pair)
	if err != nil {
		t.Fatal(err)
	}
	halves := save(pair, g)
	asAuthored(t, pair, []byte(halves), "# both halves", "# alone\n[[pattern]]\nname = \"one\"\n")
	if strings.Contains(halves, "# both halves") {
		t.Errorf("a table that expands to two entries kept its comment:\n%s", halves)
	}
}

// TestSavingASavedDocumentChangesNoByte is the rule that a save is a fixed
// point: what it wrote, loaded and saved over itself, is the same bytes.
func TestSavingASavedDocumentChangesNoByte(t *testing.T) {
	music := func(src []byte) ([]byte, error) {
		f, err := LoadPatternFile(src)
		if err != nil {
			return nil, err
		}
		return SavePatternFile(src, f)
	}
	sounds := func(src []byte) ([]byte, error) {
		f, err := decodeSpecFile(src)
		if err != nil {
			return nil, err
		}
		return SaveSoundsFile(src, f)
	}
	for src, save := range map[string]func([]byte) ([]byte, error){authoredMusic: music, authoredSounds: sounds} {
		once, err := save([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		twice, err := save(once)
		if err != nil || !bytes.Equal(once, twice) {
			t.Errorf("a second save moved the document (%v):\n%s\n%s", err, once, twice)
		}
	}
}

// TestACommentThatEndsWhatStaysSettlesInOneSave is the rule that a comment
// closing the source's own text under a blank line is kept and the save a
// fixed point at once, whatever blank lines stood around it: the file's last
// stays below the entries, one above them is the first entry's, and a source
// of comments alone has no last.
func TestACommentThatEndsWhatStaysSettlesInOneSave(t *testing.T) {
	macros := authoredMusic[:strings.Index(authoredMusic, "# -----")]
	entry := "[[pattern]]\nname = \"a\"\nsteps = 16\ntrack = []\n"
	f := &PatternSpecFile{Pattern: []*PatternDef{{Name: "a", Steps: 16}}}
	for name, c := range map[string]struct{ src, ends string }{
		"the file's last":   {macros + "\n" + entry + "\n\n# kept for later\n\n\n# the end\n", entry + "\n# kept for later\n\n# the end\n"},
		"nearer the macros": {macros + "\n# so much for the macros\n\n\n\n" + entry, "\n# so much for the macros\n\n" + entry},
		"of comments alone": {"# a tune\n\n\n# and what it is for\n", "# a tune\n\n# and what it is for\n\n" + entry},
	} {
		once, err := SavePatternFile([]byte(c.src), f)
		if err != nil {
			t.Fatal(err)
		}
		twice, err := SavePatternFile(once, f)
		if err != nil || !bytes.Equal(once, twice) || !strings.HasSuffix(string(once), c.ends) {
			t.Errorf("%s: want one save to end in %q and a second to change no byte (%v):\n%s\n%s", name, c.ends, err, once, twice)
		}
	}
}

// TestASourceWithNothingOfItsOwnSavesAsMarshaled is the rule that a source
// holding only what Marshal wrote, or no source, gives Marshal's bytes: a
// document no person wrote stays as it was made, whatever the session changed.
func TestASourceWithNothingOfItsOwnSavesAsMarshaled(t *testing.T) {
	music, err := LoadPatternFile([]byte(authoredMusic))
	if err != nil {
		t.Fatal(err)
	}
	songs := &PatternSpecFile{Song: music.Song}
	for _, f := range []*PatternSpecFile{music, songs} {
		want, _ := MarshalPatternFile(f)
		for _, made := range []*PatternSpecFile{nil, music, songs} {
			var src []byte
			if made != nil {
				src, _ = MarshalPatternFile(made)
			}
			if got, err := SavePatternFile(src, f); err != nil || !bytes.Equal(got, want) {
				t.Errorf("music over %q (%v):\n%s\nwant\n%s", src, err, got, want)
			}
		}
	}
	sounds, err := decodeSpecFile([]byte(authoredSounds))
	if err != nil {
		t.Fatal(err)
	}
	voices := &SoundSpecFile{Voice: sounds.Voice}
	for _, f := range []*SoundSpecFile{sounds, voices} {
		want, _ := MarshalSoundsFile(f)
		for _, made := range []*SoundSpecFile{nil, sounds, voices} {
			var src []byte
			if made != nil {
				src, _ = MarshalSoundsFile(made)
			}
			if got, err := SaveSoundsFile(src, f); err != nil || !bytes.Equal(got, want) {
				t.Errorf("sounds over %q (%v):\n%s\nwant\n%s", src, err, got, want)
			}
		}
	}
}

// TestSaveWritesTheSessionsInclude is the rule that include is the session's:
// as its author wrote it where the session holds the same, set in place where
// it differs, deleted where the session has none, and added above the first
// table where the source had none, the rest of the source as written.
func TestSaveWritesTheSessionsInclude(t *testing.T) {
	const line = "include = [ \"more.toml\" ] # beside this file\n"
	bare := strings.Replace(authoredSounds, line+"\n", "", 1)
	macros := bare[strings.Index(bare, "# a blip"):strings.Index(bare, "# the low one")]
	for name, c := range map[string]struct {
		src     string
		include []string
		want    string
	}{
		"kept":    {authoredSounds, []string{"more.toml"}, line},
		"changed": {authoredSounds, []string{"a.toml", "b.toml"}, "include = [ \"a.toml\", \"b.toml\" ] # beside this file\n"},
		"removed": {authoredSounds, nil, ""},
		"added":   {bare, []string{"new.toml"}, "include = [\"new.toml\"]\n"},
	} {
		f, err := decodeSpecFile([]byte(c.src))
		if err != nil {
			t.Fatal(err)
		}
		f.Include = c.include
		out, err := SaveSoundsFile([]byte(c.src), f)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for l := range strings.Lines(string(out)) {
			if strings.HasPrefix(l, "include") {
				got += l
			}
		}
		back, err := decodeSpecFile(out)
		if err != nil || got != c.want || !slices.Equal(back.Include, c.include) || !strings.Contains(string(out), macros) {
			t.Errorf("%s: include reads %q, want %q under the macros as written (%v):\n%s", name, got, c.want, err, out)
		}
	}
}

// TestAnEntryThatLoadsBackDifferentIsNamed is the rule the save's check stands
// on: of two documents under the same macros that differ in what one entry
// means, that entry is named, however the others are spelled.
func TestAnEntryThatLoadsBackDifferentIsNamed(t *testing.T) {
	frame := []byte(authoredMusic[:strings.Index(authoredMusic, "# -----")])
	lane := func(name, pos string) []byte {
		return []byte("[[pattern]]\nname = \"" + name + "\"\nsteps = 16\n[[pattern.track]]\nmacro = \"Lane\"\ninstr = \"kick\"\npos = " + pos + "\n")
	}
	a := [][]byte{lane("a", "[0, 8]"), lane("b", "[4, 12]"), lane("c", "[2]")}
	b := [][]byte{
		[]byte("[[pattern]]\nname = \"a\"\nsteps = 16\n[[pattern.track]]\ninstr = \"kick\"\nevent = [{ pos = 0, vel = 1.0 }, { pos = 8, vel = 1.0 }]\n"),
		lane("b", "[4, 13]"),
		lane("c", "[2]"),
	}
	if got := strays(frame, a, b, loadPatternSpecFile); !slices.Equal(got, []int{1}) {
		t.Errorf("entries %v differ, want the second alone", got)
	}
}

// TestVoiceDocumentAddsAnInstrument is the rule that a [[voice]] in the sound
// document is an instrument patterns name: a model name retunes that instrument in
// place, a new name adds one, and a pattern's def carries the name both ways.
func TestVoiceDocumentAddsAnInstrument(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	f, err := LoadSoundsTOML([]byte(`
[[voice]]
name = "lead"
wave = "square"
attack = 0.01
sustain = 0.5
[[voice]]
name = "rhodes"
wave = "modal"
partials = 20
decay_time = 1.2
level = 0.9
`))
	if err != nil || len(f.Voice) != 2 {
		t.Fatalf("load: %v, %d voices", err, len(f.Voice))
	}
	for _, v := range f.Voice {
		if _, err := RegisterVoice(v); err != nil {
			t.Fatal(err)
		}
	}
	if id, _ := InstrumentByName("lead"); id != InstrLead {
		t.Errorf("lead resolved to %d, want its model number %d", id, InstrLead)
	}
	id, ok := InstrumentByName("rhodes")
	if !ok || id < InstrumentCount || InstrumentName(id) != "rhodes" {
		t.Fatalf("rhodes resolved to %d (%v), named %q", id, ok, InstrumentName(id))
	}
	def := &PatternDef{Name: "p", Steps: 16, Track: []TrackDef{{Instr: "rhodes", Event: []StepDef{{Pos: 0, Vel: 0.5}}}}}
	p, err := def.Pattern()
	if err != nil {
		t.Fatalf("a pattern naming an added voice: %v", err)
	}
	if got := p.Def().Track[0].Instr; got != "rhodes" {
		t.Errorf("def names the track %q, want rhodes", got)
	}
	out, err := MarshalSoundsFile(f)
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadSoundsTOML(out)
	if err != nil {
		t.Fatal(err)
	}
	if back, _ := MarshalSoundsFile(again); !bytes.Equal(out, back) {
		t.Errorf("voices do not round-trip:\n%s\n%s", out, back)
	}
}

// TestDefineVoiceReachesTheNextNote is the hot swap: a voice defined after Start
// is what the next trigger of its instrument plays, a redefined one and an added
// one alike, while a note already sounding keeps the voice it began on.
func TestDefineVoiceReachesTheNextNote(t *testing.T) {
	ae := startNullEngine(t)
	lead := &VoiceDef{Name: "lead", Wave: "square", Attack: 0.01, Sustain: 1}
	glass := &VoiceDef{Name: "glass", Wave: "modal", Partials: 12, DecayTime: 2}
	if _, err := ae.DefineVoice(lead); err != nil {
		t.Fatal(err)
	}
	id, err := ae.DefineVoice(glass)
	if err != nil || id < InstrumentCount {
		t.Fatalf("define glass: %v, id %d", err, id)
	}
	time.Sleep(3 * AudioBufferDuration)
	ae.Stop()
	if !ae.mixer.Wait(testStopWait) {
		t.Fatal("mix goroutine still running; kit inspection would race")
	}
	k := ae.mixer.kit
	if k.voice(InstrLead) != lead || k.voice(id) != glass {
		t.Fatal("the kit does not hold the defined voices")
	}
	v := NewTonalVoice(k)
	v.Trigger(VoiceParams{Note: 60, Velocity: 1, Instrument: id})
	k.setVoice(id, &VoiceDef{Name: "glass", Wave: "sine"})
	if v.spec != glass {
		t.Error("a sounding note lost the voice it began on")
	}
	v.Trigger(VoiceParams{Note: 60, Velocity: 1, Instrument: id})
	if v.spec == glass {
		t.Error("the next trigger kept the superseded voice")
	}
}

// TestVoiceValidationRejects holds ValidateVoice to the mixer's bounds.
func TestVoiceValidationRejects(t *testing.T) {
	for _, d := range []*VoiceDef{
		{Name: "kick"},
		{Name: "v", Wave: "triangle"},
		{Name: "v", Unison: 4},
		{Name: "v", Detune: 3},
		{Name: "v", Sustain: 1.5},
		{Name: "v", Cutoff: math.Inf(1)},
		{Name: "v", Partials: maxPartials + 1},
	} {
		if ValidateVoice(d) == nil {
			t.Errorf("%+v validated", d)
		}
	}
	if err := ValidateVoice(&VoiceDef{Name: "v", Wave: "saw", Unison: 2, Detune: 1.01, Attack: 0.01}); err != nil {
		t.Errorf("a plain voice failed: %v", err)
	}
}

// TestVoiceVibratoAndVowel: a vibrato moves the pitch of an oscillator voice,
// so its periods vary where a plain one's do not; a vowel's formant bank
// renders finite and changes the sound; a vowel the bank does not have and a
// vibrato past a semitone are refused.
func TestVoiceVibratoAndVowel(t *testing.T) {
	plain := &VoiceDef{Name: "t", Wave: "sine", Attack: 0.001, Decay: 0.01, Sustain: 1, Release: 0.01, Level: 1}
	wobble := *plain
	wobble.VibratoHz, wobble.VibratoCents = 6, 60
	periods := func(x []float64) (mean, spread float64) {
		var last int
		var ps []float64
		for i := 1; i < len(x); i++ {
			if x[i-1] < 0 && x[i] >= 0 {
				if last > 0 {
					ps = append(ps, float64(i-last))
				}
				last = i
			}
		}
		for _, p := range ps {
			mean += p
		}
		mean /= float64(max(len(ps), 1))
		for _, p := range ps {
			spread += (p - mean) * (p - mean)
		}
		return mean, math.Sqrt(spread / float64(max(len(ps), 1)))
	}
	_, flat := periods(RenderNote(plain, 60, 1, 0.5, 0))
	mean, moved := periods(RenderNote(&wobble, 60, 1, 0.5, 0))
	if flat > 0.6 || moved < 0.02*mean {
		t.Errorf("period spread %.3f plain, %.3f with vibrato over a mean of %.1f samples", flat, moved, mean)
	}
	vowel := *plain
	vowel.Wave, vowel.Vowel = "saw", "a"
	a, b := RenderNote(plain, 60, 1, 0.3, 0), RenderNote(&vowel, 60, 1, 0.3, 0)
	var diff float64
	for i := range min(len(a), len(b)) {
		if math.IsNaN(b[i]) || math.IsInf(b[i], 0) {
			t.Fatalf("the vowel rendered %v at %d", b[i], i)
		}
		diff += math.Abs(a[i] - b[i])
	}
	if diff == 0 {
		t.Error("the vowel changed nothing")
	}
	bad := *plain
	bad.Vowel = "y"
	wide := *plain
	wide.VibratoCents = 200
	if ValidateVoice(&bad) == nil || ValidateVoice(&wide) == nil || ValidateVoice(&vowel) != nil || ValidateVoice(&wobble) != nil {
		t.Errorf("validation: vowel y %v, 200 cents %v, a vowel %v, a vibrato %v", ValidateVoice(&bad), ValidateVoice(&wide), ValidateVoice(&vowel), ValidateVoice(&wobble))
	}
}

// TestAPlayerAsksOnlyWhatSounds: a player's sample is every voice of its pools
// added up, to the bit, as hits and notes start out of the pools' order, end and
// are stolen, and after a reset
func TestAPlayerAsksOnlyWhatSounds(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	k := &kit{voices: make([]*VoiceDef, InstrLead+1), tuning: 1}
	k.voices[InstrLead] = &VoiceDef{Name: "short", Wave: "saw", Attack: 0.001, Decay: 0.01, Sustain: 0.5, Release: 0.004}
	for i := range DrumCount {
		buf := make(floatBuffer, 300+200*int(i))
		for j := range buf {
			buf[j] = rng.Float64() - 0.5
		}
		k.takes[i] = drumTakes{vel: []float64{1}, layers: [][]floatBuffer{{buf}}}
	}
	asked, every := NewPatternPlayer(k), NewPatternPlayer(k)
	most := 0
	for at := range 20000 {
		if rng.IntN(60) == 0 {
			note := VoiceParams{Note: 40 + rng.IntN(40), Velocity: 0.2 + 0.8*rng.Float64(), Duration: 1 + rng.IntN(2000), Instrument: InstrLead}
			if rng.IntN(3) == 0 {
				note.Instrument = InstrumentType(rng.IntN(int(DrumCount)))
			}
			asked.fire(note)
			every.fire(note)
		}
		if at == 15000 {
			asked.Reset()
			every.Reset()
		}
		var want float64
		for i := range DrumCount {
			want += every.drums[i][0].Sample() + every.drums[i][1].Sample()
		}
		for _, v := range every.tonal {
			want += v.Sample()
		}
		if got := asked.Sample(); got != want {
			t.Fatalf("sample %d is %v, every voice's together %v", at, got, want)
		}
		most = max(most, len(asked.notes))
	}
	if most != MaxPolyphony {
		t.Errorf("%d notes sounded at once at the most, want every voice's, so that one was stolen", most)
	}
}

// TestStringKeepsTuneAndRingAcrossTheKeyboard: the string wave's fundamental
// sits within a cent of equal temperament from C2 to C7 and falls 60 dB in the
// voice's ring at middle C, at every pitch with no decay_track and shorter up
// the keyboard by it, read from its phase and magnitude in frames 64 samples
// apart, then up to 0.4 s apart.
func TestStringKeepsTuneAndRingAcrossTheKeyboard(t *testing.T) {
	const win, near = 4096, 64
	for _, track := range []float64{0, 1.1} {
		v := &VoiceDef{Name: "s", Wave: "string", Ring: 1, Bright: 0.2, DecayTrack: track, Attack: 0.001, Release: 0.1}
		for _, m := range []int{36, 50, 60, 72, 84, 91, 96} {
			f := NoteFreq(m)
			want := v.Ring * math.Pow(keyRefHz/f, track)
			// read where the note has fallen 15 dB and over a further 20 at most
			t1 := min(AudioSampleRate/5, int(want*AudioSampleRate/4))
			far := min(AudioSampleRate*2/5, int(want*AudioSampleRate/3))
			x := RenderNote(v, m, 1, 1, 0)
			if len(x) < t1+far+win {
				t.Fatalf("track %.1f, midi %d: the note ended after %d samples", track, m, len(x))
			}
			frame := func(at int) complex128 {
				var s complex128
				for i := range win {
					w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/win)
					s += complex(x[at+i]*w, 0) * cmplx.Rect(1, -2*math.Pi*f*float64(at+i)/AudioSampleRate)
				}
				return s
			}
			turn := func(a, b complex128) float64 { return math.Remainder(cmplx.Phase(b)-cmplx.Phase(a), 2*math.Pi) }
			a, b, c := frame(t1), frame(t1+near), frame(t1+far)
			guess := turn(a, b) * float64(far) / near
			hz := (guess + math.Remainder(turn(a, c)-guess, 2*math.Pi)) * AudioSampleRate / (2 * math.Pi * float64(far))
			cents := 1200 * math.Log2(1+hz/f)
			t60 := 60 * float64(far) / AudioSampleRate / (20 * math.Log10(cmplx.Abs(a)/cmplx.Abs(c)))
			if math.Abs(cents) > 1 || math.Abs(t60-want) > 0.05*want {
				t.Errorf("track %.1f, midi %d: %+.2f cents off, T60 %.3f s where %.3f is due", track, m, cents, t60, want)
			}
		}
	}
}

// TestPluckedAndStruckNotesFadeOnTheirOwn: a string's or a modal bank's note is
// never held at a sustain: an ADSR that would hold an oscillator at half level
// plays it as one with none, and a note held past its ring ends by itself.
func TestPluckedAndStruckNotesFadeOnTheirOwn(t *testing.T) {
	for _, wave := range []string{"string", "modal"} {
		free := &VoiceDef{Name: "v", Wave: wave, Ring: 0.3, DecayTime: 0.05, Attack: 0.001, Release: 0.05}
		held := *free
		held.Decay, held.Sustain = 0.01, 0.5
		a, b := RenderNote(free, 60, 1, 10, 0), RenderNote(&held, 60, 1, 10, 0)
		if !slices.Equal(a, b) {
			t.Errorf("%s: the ADSR's sustain shaped the note", wave)
		}
		if len(a) >= 10*AudioSampleRate {
			t.Errorf("%s: held 10 s, the note sounded all of it rather than ringing out", wave)
		}
	}
}

// TestOscillatorsRunFree: an oscillator voice's unison starts each note at
// phases drawn from the note and its trigger order, so a replay is the same
// note and the next trigger is not; a detuned stack wanders in pitch within
// its share of the detune, and an undetuned one holds it.
func TestOscillatorsRunFree(t *testing.T) {
	k := &kit{voices: make([]*VoiceDef, InstrLead+1), tuning: 1}
	tv := NewTonalVoice(k)
	play := func(v *VoiceDef, serial uint64) (out []float64, lo, hi float64) {
		k.voices[InstrLead] = v
		tv.serial = serial
		tv.Trigger(VoiceParams{Note: 60, Velocity: 1, Duration: 4 * AudioSampleRate, Instrument: InstrLead})
		lo, hi = math.Inf(1), math.Inf(-1)
		for range 4 * AudioSampleRate {
			out = append(out, tv.Sample())
			lo, hi = min(lo, tv.wander[0]/tv.ratio[0]), max(hi, tv.wander[0]/tv.ratio[0])
		}
		return out, lo, hi
	}
	saw := &VoiceDef{Name: "v", Wave: "saw", Unison: 3, Detune: 1.01, Attack: 0.01, Sustain: 1, Release: 0.1}
	a, lo, hi := play(saw, 1)
	b, _, _ := play(saw, 1)
	c, _, _ := play(saw, 2)
	if !slices.Equal(a, b) || slices.Equal(a, c) {
		t.Errorf("a replay differs (%v) or the next trigger repeats it (%v)", !slices.Equal(a, b), slices.Equal(a, c))
	}
	if d := driftShare * 0.01; hi-1 > d || 1-lo > d || hi-lo < d/4 {
		t.Errorf("the wander spans %.5f to %.5f of the pitch, want within ±%.4f and moving", lo, hi, d)
	}
	plain := *saw
	plain.Detune = 1
	if _, lo, hi := play(&plain, 1); lo != 1 || hi != 1 {
		t.Errorf("an undetuned stack wandered from %.5f to %.5f", lo, hi)
	}
}

// TestFilterEnvelopeFollowsVelocity: a softer note opens the filter less, so it
// is darker as well as quieter; a voice with no envelope sweep plays every
// velocity as one sound scaled.
func TestFilterEnvelopeFollowsVelocity(t *testing.T) {
	hiShare := func(x []float64) float64 {
		var all, hp, prev float64
		for _, s := range x {
			all += s * s
			hp += (s - prev) * (s - prev)
			prev = s
		}
		return hp / all
	}
	swept := &VoiceDef{Name: "v", Wave: "saw", Cutoff: 300, EnvAmount: 3000, EnvDecay: 0.2, Q: 0.7, Attack: 0.005, Sustain: 1, Release: 0.1}
	soft, loud := RenderNote(swept, 60, 0.3, 0.3, 0), RenderNote(swept, 60, 0.9, 0.3, 0)
	if hiShare(soft) > 0.7*hiShare(loud) {
		t.Errorf("the soft note's edge share %.4f is not under the loud one's %.4f", hiShare(soft), hiShare(loud))
	}
	still := *swept
	still.EnvAmount = 0
	soft, loud = RenderNote(&still, 60, 0.3, 0.3, 0), RenderNote(&still, 60, 0.9, 0.3, 0)
	for i := range soft {
		if math.Abs(soft[i]*3-loud[i]) > 1e-12 {
			t.Fatalf("with no sweep, velocity changed the sound at sample %d", i)
		}
	}
}

// TestBankBodyAndStrikeShapeItsPartials: a modal voice's body sounds the
// partials under bright·bodyHz weakly, as a piano's soundboard does its bass
// fundamentals, and a softer strike leaves the upper partials weaker.
func TestBankBodyAndStrikeShapeItsPartials(t *testing.T) {
	k := &kit{voices: make([]*VoiceDef, InstrLead+1), tuning: 1}
	tv := NewTonalVoice(k)
	partials := func(v *VoiceDef, vel float64) []float64 {
		k.voices[InstrLead] = v
		tv.Trigger(VoiceParams{Note: 36, Velocity: vel, Instrument: InstrLead})
		return slices.Clone(tv.mre)
	}
	db := func(a, b float64) float64 { return 20 * math.Log10(a/b) }
	bare := &VoiceDef{Name: "v", Wave: "modal", Partials: 24, HammerHz: 2000, DecayTime: 1, Release: 0.1}
	body := *bare
	body.Bright = 0.3
	p, q := partials(bare, 1), partials(&body, 1)
	if drop := db(p[0], p[5]) - db(q[0], q[5]); drop < 25 {
		t.Errorf("the body took %.1f dB off C2's fundamental against its sixth partial, want 25", drop)
	}
	soft, hard := partials(bare, 0.3), partials(bare, 0.9)
	if lift := db(hard[15], hard[0]) - db(soft[15], soft[0]); lift < 12 {
		t.Errorf("a hard strike lifts the sixteenth partial %.1f dB over a soft one, want 12", lift)
	}
}

// TestPairNeverCancelsAPartial: a modal bank's two strings start in phase and are
// a quarter cycle apart where the slower one overtakes the faster, across the
// keyboard, so no note loses a paired partial to the beat at the hand-over
func TestPairNeverCancelsAPartial(t *testing.T) {
	k := &kit{voices: make([]*VoiceDef, InstrLead+1), tuning: 1}
	tv := NewTonalVoice(k)
	k.voices[InstrLead] = &VoiceDef{Name: "v", Wave: "modal", Partials: 24, Bright: 0.19, HammerHz: 1670,
		DecayTime: 0.4, DecayTrack: 0.67, Pair: 3, PairLevel: 0.2, PairSlow: 0.17, Release: 0.1}
	var pairs int
	for note := 36; note <= 96; note++ {
		tv.Trigger(VoiceParams{Note: note, Velocity: 0.6, Instrument: InstrLead})
		for i := 0; i+1 < len(tv.mre); i++ {
			w1, w2 := math.Atan2(tv.mci[i], tv.mcr[i]), math.Atan2(tv.mci[i+1], tv.mcr[i+1])
			if math.Abs(w2-w1) > 0.01*w1 {
				continue
			}
			pairs++
			d1, d2 := math.Hypot(tv.mcr[i], tv.mci[i]), math.Hypot(tv.mcr[i+1], tv.mci[i+1])
			a1, a2 := tv.mre[i], tv.mre[i+1]
			if tv.mim[i] != 0 || tv.mim[i+1] != 0 || a2 >= a1 || d2 <= d1 {
				t.Fatalf("note %d: the strings start at %v and %v, decaying %v and %v", note, a1, a2, d1, d2)
			}
			n := math.Log(a1/a2) / math.Log(d2/d1) // samples to the hand-over
			x, y := a1*math.Pow(d1, n), a2*math.Pow(d2, n)
			sum := math.Hypot(x+y*math.Cos((w2-w1)*n), y*math.Sin((w2-w1)*n))
			if sum < 1.35*x {
				t.Errorf("note %d: partial at %.1f Hz falls to %.2f of one string at the hand-over, want a quarter cycle's 1.41",
					note, w1*AudioSampleRate/(2*math.Pi), sum/x)
			}
		}
	}
	if pairs < 61 {
		t.Errorf("found %d paired partials over 61 notes, want one a note at least", pairs)
	}
}

// TestNoteCentsIsThePitchAVoicePlays: an oscillator's phase steps by the pitch
// NoteCents gives through a note's bend and vibrato, to a twentieth of a cent,
// and a string, which holds its pitch against vibrato, is given its bend alone.
func TestNoteCentsIsThePitchAVoicePlays(t *testing.T) {
	const dur, bend, at = 0.5, -3.0, 0.4
	d := &VoiceDef{Name: "lead", Wave: "saw", Sustain: 1, VibratoHz: 5.5, VibratoCents: 40, VibratoDelay: 0.2}
	k := &kit{voices: make([]*VoiceDef, InstrLead+1), tuning: 1}
	k.voices[InstrLead] = d
	tv := NewTonalVoice(k)
	tv.Trigger(VoiceParams{Note: 60, Velocity: 1, Duration: dur * AudioSampleRate, Bend: bend, BendAt: at, Instrument: InstrLead})
	var worst float64
	for i := range int(dur * AudioSampleRate) {
		was := tv.phase[0]
		tv.Sample()
		step := wrap(tv.phase[0] - was + 1)
		played := 1200 * math.Log2(step*AudioSampleRate/NoteFreq(60))
		worst = max(worst, math.Abs(played-d.NoteCents(bend, at, dur, float64(i)/AudioSampleRate)))
	}
	if worst > 0.05 {
		t.Errorf("the voice plays up to %.3f cents from what NoteCents gives", worst)
	}
	pluck := VoiceDef{Wave: "string", VibratoHz: 5.5, VibratoCents: 40}
	if got := pluck.NoteCents(bend, at, dur, 0.35); math.Abs(got-(-300*0.15/0.3)) > 1e-9 {
		t.Errorf("a string's note sits %.2f cents off halfway through its bend, want -150", got)
	}
}

// TestABentStepGlides: a step's bend takes every voice kind's pitch from the
// step's own, resolved through the harmony, to it plus the bend, linear in
// semitones from bend_at: the spectral peak of the note's first tenth sits at
// its start pitch and its last tenth's where the glide has taken it by then.
func TestABentStepGlides(t *testing.T) {
	t.Cleanup(ResetRegistries)
	ResetRegistries()
	const bpm, dur, at = 120, 16, 0.5
	cfg := DefaultAudioConfig()
	cfg.Enabled = true
	cfg.ForceBackend = BackendNameNull
	cfg.BaseVoices = []*VoiceDef{
		{Name: "lead", Wave: "sine", Attack: 0.005, Sustain: 1, Release: 0.05},
		{Name: "pluck", Wave: "string", Ring: 4, Bright: 0.5, Attack: 0.001, Release: 0.05},
		{Name: "piano", Wave: "modal", DecayTime: 2, Partials: 8, Tilt: 2, Attack: 0.001, Release: 0.05},
	}
	for _, bend := range []float64{7, -5} {
		var tracks []Track
		for _, in := range []InstrumentType{InstrLead, InstrPluck, InstrPiano} {
			tracks = append(tracks, Track{Instr: in, Events: []Step{{Pos: 0, Vel: 1, Deg: 3, Oct: 1, Dur: dur, Bend: bend, BendAt: at}}})
		}
		cfg.BasePatterns = []*Pattern{{Name: "glide", Steps: dur, Tracks: tracks}}
		ae, err := NewAudioEngine(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := ae.Start(); err != nil {
			t.Fatal(err)
		}
		start := StepPitch(DefaultRootNote, ScalePhrygian, 3, 1, 0)
		tenth := dur * SamplesPerStep(bpm) / 10
		// the peak over a window, by its offset from the start pitch in semitones
		peak := func(x []float64) float64 {
			best, at := 0.0, 0.0
			for c := min(0.0, bend) - 1; c <= max(0.0, bend)+1; c += 0.05 {
				w := 2 * math.Pi * NoteFreq(start) * math.Pow(2, c/12) / AudioSampleRate
				var s complex128
				for i, v := range x {
					s += complex(v*(0.5-0.5*math.Cos(2*math.Pi*float64(i)/float64(len(x)))), 0) * cmplx.Rect(1, -w*float64(i))
				}
				if m := cmplx.Abs(s); m > best {
					best, at = m, c
				}
			}
			return at
		}
		for _, in := range []InstrumentType{InstrLead, InstrPluck, InstrPiano} {
			x, err := ae.RenderLines([][MusicSlots]PatternID{{1: PatternIDByName("glide")}}, bpm, Meter{}, DefaultRootNote, ScalePhrygian, nil, 1, []InstrumentType{in})
			if err != nil {
				t.Fatal(err)
			}
			first, last := peak(x[:tenth]), peak(x[9*tenth:10*tenth])
			want := bend * (0.95 - at) / (1 - at)
			if math.Abs(first) > 0.25 || math.Abs(last-want) > 0.25 {
				t.Errorf("%s bent %+.0f from bend_at %.2f: first tenth %+.2f semitones, last %+.2f, want 0 and %+.2f", in, bend, at, first, last, want)
			}
		}
		ae.Stop()
		ResetRegistries()
	}
}
