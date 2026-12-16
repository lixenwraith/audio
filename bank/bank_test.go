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

// TestTheCymbalsPartialsStandAFewDBOverItsWash: at every velocity the cymbal's
// partials near 2.9, 3.3, 3.7 and 4.4 kHz stand at most 8 dB over the wash
// about them, 46 ms from 30 ms after the stroke: a recorded cymbal's stand over
// it at no fixed pitch, and louder ones at the same pitches every hit whistle
func TestTheCymbalsPartialsStandAFewDBOverItsWash(t *testing.T) {
	sounds := loadSounds(t)
	i := slices.IndexFunc(sounds, func(d *audio.SoundDef) bool { return d.Name == "cymbal" })
	if i < 0 {
		t.Fatal("the bank has no cymbal")
	}
	d := sounds[i]
	const n, at, over = 2048, 0.03, 8.0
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
		for _, hz := range []float64{2871, 3341, 3693, 4427} {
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
				t.Errorf("at velocity %g the partial at %g Hz stands %.1f dB over the wash, over %g", vel, hz, stands, over)
			}
		}
	}
}
