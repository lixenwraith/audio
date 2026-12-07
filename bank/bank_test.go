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
