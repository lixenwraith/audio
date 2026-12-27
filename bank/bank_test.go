package bank

import (
	"math"
	"slices"
	"testing"

	"github.com/lixenwraith/audio"
)

func loadSounds(t *testing.T) []*audio.SoundDef {
	t.Helper()
	bank, err := Sounds()
	if err != nil {
		t.Fatalf("sounds: %v", err)
	}
	if len(bank.Sound) == 0 || len(bank.Voice) == 0 {
		t.Fatal("the bank is missing its sounds or voices")
	}
	return bank.Sound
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

func TestSoundsRender(t *testing.T) {
	for _, d := range loadSounds(t) {
		buf, err := audio.RenderPreview(d, audio.SoundShape{})
		if err != nil {
			t.Fatalf("%s: %v", d.Name, err)
		}
		peak := checkBuffer(t, d.Name, buf)
		if peak < 0.01 {
			t.Errorf("%s: renders silent (peak %g)", d.Name, peak)
		}
		if peak > 1.0 {
			t.Errorf("%s: peak %g exceeds unity", d.Name, peak)
		}
	}
}

// A failure here usually means the encoder lost float precision, not that the
// spec model is wrong.
func TestSoundsRoundTrip(t *testing.T) {
	defs := loadSounds(t)
	data, err := audio.MarshalSounds(defs)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	bank, err := audio.LoadSoundsTOML(data)
	if err != nil {
		t.Fatalf("reload: %v\n%s", err, data)
	}
	back := bank.Sound
	if len(back) != len(defs) {
		t.Fatalf("round trip produced %d sounds, want %d", len(back), len(defs))
	}
	for i := range defs {
		a, err := audio.RenderPreview(defs[i], audio.SoundShape{})
		if err != nil {
			t.Fatal(err)
		}
		b, err := audio.RenderPreview(back[i], audio.SoundShape{})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(a, b) {
			t.Errorf("%s: audio differs after round trip", defs[i].Name)
		}
	}
}

// TestACymbalsPartialsStandAFewDBOverItsWash: at every velocity the crash's
// partials near 2.9, 3.3, 3.7 and 4.4 kHz and the ride's near 3.3, 4.4, 5.3 and
// 6.2 stand at most 9 dB over the wash about them, 46 ms from 30 ms after the
// stroke: a recorded cymbal's stand over it at no fixed pitch, and louder ones at
// the same pitches every hit whistle
func TestACymbalsPartialsStandAFewDBOverItsWash(t *testing.T) {
	for name, at := range map[string][]float64{"crash": {2871, 3341, 3693, 4427}, "ride": {3341, 4427, 5309, 6187}} {
		partialsOverTheWash(t, named(t, name), at)
	}
}

// named is the bank's sound of a name
func named(t *testing.T, name string) *audio.SoundDef {
	t.Helper()
	sounds := loadSounds(t)
	i := slices.IndexFunc(sounds, func(d *audio.SoundDef) bool { return d.Name == name })
	if i < 0 {
		t.Fatalf("the bank has no %s", name)
	}
	return sounds[i]
}

// TestTheCymbalsRingAsLongAsTheyAreHeard: a crash still sounds a second and a half
// after its stroke, where a ride and its bell have fallen 28 dB and more within three
// quarters of one, and none is cut off: each ends 45 dB and more under its peak
func TestTheCymbalsRingAsLongAsTheyAreHeard(t *testing.T) {
	level := func(x []float64, at float64) float64 { // over 40 ms from at, dB
		var e float64
		a := int(at * audio.AudioSampleRate)
		n := int(0.04 * audio.AudioSampleRate)
		for _, v := range x[a : a+n] {
			e += v * v / float64(n)
		}
		return 10 * math.Log10(e+1e-20)
	}
	for _, c := range []struct {
		name          string
		at, over, end float64 // a time after the stroke, the least or the most it has fallen by there, dB, and its end's
	}{{"crash", 1.5, -30, 45}, {"ride", 0.75, 28, 45}, {"ridebell", 0.6, 30, 45}} {
		d := named(t, c.name)
		for take := range d.Variants {
			x, err := audio.RenderHit(d, audio.SoundShape{}, 1, 0, take)
			if err != nil {
				t.Fatal(err)
			}
			top := level(x, 0)
			fell, end := top-level(x, c.at), top-level(x, float64(len(x))/audio.AudioSampleRate-0.04)
			if c.over < 0 && fell > -c.over || c.over > 0 && fell < c.over || end < c.end {
				t.Errorf("%s, stroke %d: %.1f dB down after %g s and %.1f at its end", c.name, take, fell, c.at, end)
			}
		}
	}
}

// TestAHeldNoteFallsAsRecordedOnesDo: a second after it is struck a held note of the
// voices that die away stands within 9 dB of where recorded notes do at the middle
// of their instruments, dB under its loudest 30 ms (doc/audio.md, §7)
func TestAHeldNoteFallsAsRecordedOnesDo(t *testing.T) {
	f, err := Sounds()
	if err != nil {
		t.Fatal(err)
	}
	const window = audio.AudioSampleRate * 3 / 100
	for _, want := range []struct {
		voice string
		key   int
		db    float64
	}{{"bass", 42, -9}, {"pluck", 42, -12}, {"pluck", 66, -20}, {"piano", 54, -12}, {"piano", 78, -24}} {
		v := f.Voice[slices.IndexFunc(f.Voice, func(v *audio.VoiceDef) bool { return v.Name == want.voice })]
		x := audio.RenderNote(v, want.key, 0.8, 1.1, 0)
		level := func(at int) float64 {
			var e float64
			for _, s := range x[at : at+window] {
				e += s * s
			}
			return 10 * math.Log10(e/window+1e-12)
		}
		top := math.Inf(-1)
		for at := 0; at < audio.AudioSampleRate/2; at += window / 3 {
			top = max(top, level(at))
		}
		if db := level(audio.AudioSampleRate-window/2) - top; math.Abs(db-want.db) > 9 {
			t.Errorf("%s at key %d: %.0f dB down after a second, recorded ones %.0f", want.voice, want.key, db, want.db)
		}
	}
}

// TestTheBankLeavesOutTheDrumsNamed: Sounds without the cymbals holds every other
// sound and voice, and a pattern's stroke on one is silent, the rest of it playing
// as with them; a name the kit has no drum of is refused
func TestTheBankLeavesOutTheDrumsNamed(t *testing.T) {
	t.Cleanup(audio.ResetRegistries)
	whole, err := Sounds()
	if err != nil {
		t.Fatal(err)
	}
	less, err := Sounds(Cymbals()...)
	if err != nil {
		t.Fatal(err)
	}
	if len(less.Sound) != len(whole.Sound)-3 || len(less.Voice) != len(whole.Voice) || slices.ContainsFunc(less.Sound, func(d *audio.SoundDef) bool { return slices.Contains(Cymbals(), d.Name) }) {
		t.Errorf("%d sounds and %d voices left of %d and %d", len(less.Sound), len(less.Voice), len(whole.Sound), len(whole.Voice))
	}
	if _, err := Sounds("cymbal"); err == nil {
		t.Error("a drum the kit has not was left out")
	}
	render := func(f *audio.SoundSpecFile, tracks ...audio.Track) []float64 {
		audio.ResetRegistries()
		cfg := audio.DefaultAudioConfig()
		cfg.Enabled, cfg.ForceBackend, cfg.BaseSounds, cfg.BaseVoices = true, audio.BackendNameNull, f.Sound, f.Voice
		cfg.BasePatterns = []*audio.Pattern{{Name: "p", Steps: 16, Tracks: tracks}}
		ae, err := audio.NewAudioEngine(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := ae.Start(); err != nil {
			t.Fatal(err)
		}
		defer ae.Stop()
		var slots [audio.MusicSlots]audio.PatternID
		slots[0] = audio.PatternIDByName("p")
		buf, err := ae.RenderMusic(slots, 120, audio.Meter{}, 1, 60, 0, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		return buf
	}
	kick := audio.Track{Instr: audio.InstrKick, Events: []audio.Step{{Pos: 0, Vel: 1}, {Pos: 8, Vel: 1}}}
	crash := audio.Track{Instr: audio.InstrCrash, Events: []audio.Step{{Pos: 0, Vel: 1}}}
	alone, silent, both := render(less, kick), render(less, kick, crash), render(whole, kick, crash)
	if !slices.Equal(alone, silent) || slices.Equal(alone, both) {
		t.Error("a crash left out is heard, or one kept is not")
	}
}

// partialsOverTheWash holds the partials freqs of d to at most 9 dB over the wash
func partialsOverTheWash(t *testing.T, d *audio.SoundDef, freqs []float64) {
	t.Helper()
	const n, at, over = 2048, 0.03, 9.0
	bin := float64(audio.AudioSampleRate) / n
	var partials []float64
	for _, l := range d.Layer {
		if l.Source.Kind == "osc" && l.Source.Wave == "sine" {
			partials = append(partials, l.Source.Freq)
		}
	}
	power := func(x []float64, k int) float64 { // x's power at bin k under a Hann window
		var re, im float64
		for j := range n {
			w := (0.5 - 0.5*math.Cos(2*math.Pi*float64(j)/n)) * x[int(at*audio.AudioSampleRate)+j]
			s, c := math.Sincos(2 * math.Pi * float64(k*j%n) / n)
			re, im = re+w*c, im-w*s
		}
		return re*re + im*im
	}
	for _, vel := range d.Velocities {
		for _, hz := range freqs {
			var stands float64
			for take := range d.Variants {
				x, err := audio.RenderHit(d, audio.SoundShape{}, vel, 0, take)
				if err != nil {
					t.Fatal(err)
				}
				var peak float64
				for k := int(math.Round(hz/bin)) - 1; k <= int(math.Round(hz/bin))+1; k++ {
					peak = max(peak, power(x, k))
				}
				var wash []float64 // the bins within 250 Hz three bins clear of every partial
				for k := int((hz - 250) / bin); k <= int((hz+250)/bin); k++ {
					if !slices.ContainsFunc(partials, func(f float64) bool { return math.Abs(float64(k)*bin-f) < 3*bin }) {
						wash = append(wash, power(x, k))
					}
				}
				slices.Sort(wash)
				stands += 10 * math.Log10(peak/wash[len(wash)/2]) / float64(d.Variants)
			}
			if stands > over {
				t.Errorf("%s: at velocity %g the partial at %g Hz stands %.1f dB over the wash, over %g", d.Name, vel, hz, stands, over)
			}
		}
	}
}
