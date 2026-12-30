package audio

import (
	"io"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"
)

// tones is n frames of sines a channel, each a frequency and a level
func tones(n int, of ...[2]float64) []float32 {
	x := make([]float32, n)
	for i := range x {
		for _, t := range of {
			x[i] += float32(t[1] * math.Sin(2*math.Pi*t[0]*float64(i)/AudioSampleRate))
		}
	}
	return x
}

func deckOf(length int, sounds ...DeckSound) *Deck {
	d := newDeck()
	d.Load(length, sounds...)
	return d
}

func oneClip(level float64, left, right []float32) DeckSound {
	return DeckSound{Level: level, Tracks: []DeckTrack{{Level: 1, Clips: []Clip{{Left: left, Right: right, Gain: 1}}}}}
}

// heardOf is the deck's next n frames, rendered in periods of 1,000
func heardOf(d *Deck, n int) (left, right []float64) {
	left, right = make([]float64, n), make([]float64, n)
	for i := 0; i < n; i += 1000 {
		j := min(i+1000, n)
		d.render(left[i:j], right[i:j], 1)
	}
	return left, right
}

func TestADeckPlaysItsTracksWhereTheyAreLaid(t *testing.T) {
	const n = AudioSampleRate
	a, b := tones(n, [2]float64{330, 0.3}), tones(n, [2]float64{500, 0.2})
	c := tones(3000, [2]float64{800, 0.4})
	d := deckOf(n, oneClip(1, a, b), DeckSound{Level: 0.5, Tracks: []DeckTrack{
		{Level: 1, Clips: []Clip{{At: 10000, Left: c, Gain: 0.5}, {At: 11000, Left: c, Gain: 1}}}, {Level: 0, Clips: []Clip{{Left: a, Gain: 1}}}}})
	d.Seek(9000)
	d.Play()
	left, right := heardOf(d, 8000)
	for i := range left[deckFade:] {
		k := 9000 + i // the start's fade comes before the frame asked for
		mono := 0.0
		if j := k - 10000; j >= 0 && j < len(c) {
			mono += 0.25 * float64(c[j])
		}
		if j := k - 11000; j >= 0 && j < len(c) {
			mono += 0.5 * float64(c[j])
		}
		l, r := left[deckFade+i]-mono-float64(a[k]), right[deckFade+i]-mono-float64(b[k])
		if math.Abs(l) > 1e-9 || math.Abs(r) > 1e-9 {
			t.Fatalf("frame %d is off by %g and %g", k, l, r)
		}
	}
}

func TestADecksClockHoldsThroughAPauseASwitchAndASeek(t *testing.T) {
	const n = 2 * AudioSampleRate
	at := time.Unix(0, 0)
	ramp := make([]float32, n) // a sample says its frame
	for i := range ramp {
		ramp[i] = float32(i) / n
	}
	d := deckOf(n, oneClip(1, ramp, nil), oneClip(0, ramp, nil))
	d.now = func() time.Time { return at }
	period := make([]float64, 2205)
	step := func() []float64 {
		out := make([]float64, len(period))
		d.render(out, make([]float64, len(period)), 1)
		return out
	}
	frameOf := func(v float64) int { return int(math.Round(v * n)) }
	d.Seek(20000)
	if s := d.State(); s.Playing || s.Frame != 20000 {
		t.Fatalf("a stopped deck stands at %+v", s)
	}
	d.Play()
	step()
	at = at.Add(20 * time.Millisecond)
	if got := d.State().Frame; got != 20000+882-deckFade {
		t.Errorf("20 ms into the first period it says frame %d", got)
	}
	d.SetLevel(0, 0)
	d.SetLevel(1, 1)
	out := step()
	if got, want := frameOf(out[2000]), 20000-deckFade+2205+2000; got != want {
		t.Errorf("after the switch frame %d sounds, not %d", got, want)
	}
	at = at.Add(10 * time.Millisecond)
	d.Pause()
	held := d.State()
	if held.Playing || held.Frame != 20000-deckFade+2205+441 {
		t.Fatalf("paused, it stands at %+v", held)
	}
	step()
	if out = step(); out[0] != 0 || d.State() != held {
		t.Errorf("a paused deck plays %g and stands at %+v", out[0], d.State())
	}
	d.Play()
	if out = step(); frameOf(out[deckFade]) != held.Frame {
		t.Errorf("it goes on from frame %d, not %d", frameOf(out[deckFade]), held.Frame)
	}
	d.Load(n, oneClip(1, ramp, nil)) // other sounds under the same clock
	if got := d.State().Frame; got != held.Frame {
		t.Errorf("a load moved the clock to %d from %d", got, held.Frame)
	}
	d.Seek(n - 1000)
	step()
	if s := d.State(); s.Playing || s.Frame != n {
		t.Errorf("past its end it stands at %+v", s)
	}
	if d.Play(); d.State().Frame != 0 {
		t.Errorf("played again, it begins at %d", d.State().Frame)
	}
}

func TestADecksLoopTurnsOnItsFrameWithNoClick(t *testing.T) {
	const n, a, b = AudioSampleRate, 10000, 21234
	x := tones(n, [2]float64{110, 0.5}, [2]float64{187, 0.3})
	for _, speed := range []float64{1, 0.5} {
		d := deckOf(n, oneClip(1, x, nil))
		d.SetLoop(a, b)
		d.SetSpeed(speed)
		d.Seek(a)
		d.Play()
		period := int((b - a) / speed)
		left, _ := heardOf(d, 4*period)
		left = left[deckFade:]
		if speed == 1 {
			for i := range period - deckFade {
				if v := math.Abs(left[period+i] - float64(x[a+i])); v > 1e-6 {
					t.Fatalf("%d frames into the second turn it is off by %g", i, v)
				}
			}
		}
		most := 0.0 // the steps a tone of these takes
		for i := 1; i < n; i++ {
			most = max(most, math.Abs(float64(x[i]-x[i-1])))
		}
		for i := 1; i < len(left); i++ {
			if v := math.Abs(left[i] - left[i-1]); v > 1.6*most {
				t.Fatalf("at speed %g frame %d steps by %g, over the tone's %g", speed, i, v, most)
			}
		}
	}
}

// aKit is a kit of the test's own over n frames, a low drum, a snare and hats every
// eighth of a second, with a held chord under it, and the frames it is struck at
func aKit(n int) (x []float32, struck []int) {
	x = tones(n, [2]float64{220, 0.05}, [2]float64{277, 0.05}, [2]float64{330, 0.05})
	rng := rand.New(rand.NewSource(3))
	for i := 0; ; i++ {
		at := 6000 + i*AudioSampleRate/8
		if at+6000 > n {
			return x, struck
		}
		struck = append(struck, at)
		low, noise, fall := 0.0, 0.2, 900.0
		if i%4 == 0 {
			low = 0.5
		} else if i%4 == 2 {
			noise, fall = 0.4, 3000
		}
		for k := 0; k < 12000 && at+k < n; k++ {
			s := float64(k)
			x[at+k] += float32(low*math.Sin(2*math.Pi*(60*s/AudioSampleRate+0.7*(1-math.Exp(-s/500))))*math.Exp(-s/5000) +
				noise*rng.NormFloat64()*math.Exp(-s/fall)*0.5)
		}
	}
}

func TestASlowedStrikeSoundsOnceAndWhole(t *testing.T) {
	const n = 3 * AudioSampleRate
	x, struck := aKit(n)
	power := func(x []float64) (sum float64) {
		for _, v := range x {
			sum += v * v
		}
		return sum / float64(len(x))
	}
	src := make([]float64, n)
	for i, v := range x {
		src[i] = float64(v)
	}
	for _, speed := range []float64{0.8, 0.5, 0.25, 0.125} {
		d := deckOf(n, oneClip(1, x, nil))
		d.SetSpeed(speed)
		d.Play()
		out, _ := heardOf(d, int(n/speed)-deckFade)
		out = out[deckFade:]
		found := strikes{read: func(at int, l, r []float64) {
			clear(l)
			for i := range l {
				if k := at + i; k >= 0 && k < len(out) {
					l[i] = out[k]
				}
			}
			copy(r, l)
		}}
		var at []int
		for b := 0; b*strikeBlock < len(out)-strikeRound; b++ {
			at = append(at, found.block(b)...)
		}
		at = slices.DeleteFunc(at, func(t int) bool { return t < 3000 }) // the chord's own start
		i := 0
		for _, s := range struck {
			want := int(math.Round(float64(s) / speed))
			if want > len(out)-strikeRound-strikeBlock {
				break
			}
			if i >= len(at) || at[i] < want-300 || at[i] > want+300 {
				t.Fatalf("at speed %g strike %d is heard at %v, not at %d alone", speed, i, at[max(i-1, 0):min(i+2, len(at))], want)
			}
			// the strike as it was recorded, within a few ms of its place, and nothing
			// of it before
			best, off := math.Inf(1), make([]float64, 600)
			for lag := -300; lag <= 300; lag++ {
				for k := range off {
					off[k] = out[want+lag+k] - src[s+k]
				}
				best = min(best, power(off)/power(src[s:s+600]))
			}
			if best > 0.01 {
				t.Errorf("at speed %g strike %d is off its recording by %.3f of its power", speed, i, best)
			}
			if before, was := power(out[want-1500:want-60]), power(src[s-1500:s-60]); before > 2.5*was {
				t.Errorf("at speed %g strike %d is heard before it falls: %.2g where %.2g was", speed, i, before, was)
			}
			i++
		}
		if i < 8 {
			t.Fatalf("at speed %g only %d strikes were read", speed, i)
		}
	}
}

func TestASlowedToneKeepsItsPitchLevelAndPlace(t *testing.T) {
	const n = 2 * AudioSampleRate
	of := [][2]float64{{82.4, 0.2}, {440, 0.2}, {554.4, 0.1}, {3000, 0.05}}
	left := tones(n, of...)
	right := make([]float32, n)
	for i, v := range left {
		right[i] = v / 2
	}
	for _, speed := range []float64{0.5, 0.125} {
		d := deckOf(n, oneClip(1, left, right))
		d.SetSpeed(speed)
		d.Play()
		l, r := heardOf(d, 5*AudioSampleRate/2)
		l, r = l[AudioSampleRate:], r[AudioSampleRate:]
		for i := range l {
			if math.Abs(r[i]-l[i]/2) > 1e-6 {
				t.Fatalf("at speed %g the ears part at frame %d", speed, i)
			}
		}
		for _, f := range of {
			// the level at the pitch and how fast its phase runs off it
			var turn [2]float64
			var level float64
			for half := range turn {
				var re, im float64
				w := l[half*AudioSampleRate/2:][:AudioSampleRate]
				for i, v := range w {
					h := (1 - math.Cos(2*math.Pi*float64(i)/float64(len(w)))) / float64(len(w))
					s, c := math.Sincos(2 * math.Pi * f[0] * float64(i+half*AudioSampleRate/2) / AudioSampleRate)
					re, im = re+2*v*h*c, im-2*v*h*s
				}
				turn[half], level = math.Atan2(im, re), math.Hypot(re, im)
			}
			cents := 1200 * math.Log2(1+math.Remainder(turn[1]-turn[0], 2*math.Pi)/math.Pi/f[0])
			if math.Abs(cents) > 2 || math.Abs(20*math.Log10(level/f[1])) > 0.7 {
				t.Errorf("at speed %g the tone at %g Hz is %.2f cents off at %.3f, not %.3f", speed, f[0], cents, level, f[1])
			}
		}
	}
}

func TestADeckTakesASlowedTakeMadeAhead(t *testing.T) {
	const n = 20000
	x, half := tones(n, [2]float64{300, 0.3}), tones(2*n, [2]float64{700, 0.3})
	s := oneClip(1, x, nil)
	s.Slowed = []SlowedTake{{Speed: 0.5, Clip: Clip{Left: half, Gain: 1}}}
	d := deckOf(n, s)
	d.SetSpeed(0.5)
	d.Seek(4000)
	d.Play()
	left, _ := heardOf(d, 3000)
	for i, v := range left[deckFade:] {
		if math.Abs(v-float64(half[8000+i])) > 1e-6 {
			t.Fatalf("%d frames on it does not play the take made ahead", i)
		}
	}
}

func TestADecksBandPassesWhatLiesInItAlone(t *testing.T) {
	const n = AudioSampleRate
	of := [][2]float64{{100, 0.2}, {1000, 0.2}, {8000, 0.2}}
	level := func(low, high float64) (out [3]float64) {
		d := deckOf(n, oneClip(1, tones(n, of...), nil))
		d.SetBand(low, high)
		d.Play()
		left, _ := heardOf(d, 40000)
		bins := Spectrum(left[len(left)-1<<14:])
		for i, f := range of {
			k := int(f[0] * (1 << 14) / AudioSampleRate)
			out[i] = max(bins[k], bins[k+1]) / f[1]
		}
		return out
	}
	for _, c := range []struct{ low, high, a, b, c float64 }{{0, 0, 1, 1, 1}, {400, 2500, 0, 1, 0}, {0, 400, 1, 0, 0}, {2500, 0, 0, 0, 1}} {
		got := level(c.low, c.high)
		for i, want := range [3]float64{c.a, c.b, c.c} {
			if want == 1 && got[i] < 0.8 || want == 0 && got[i] > 0.03 {
				t.Errorf("from %g to %g Hz the tone at %g Hz stands at %.3f of itself", c.low, c.high, of[i][0], got[i])
			}
		}
	}
}

func TestADeckIsUnderTheSfxVolumeAndDucksNothing(t *testing.T) {
	const periods = 4
	run := func(play bool, mute bool, level float32) (last []float64) {
		var out writes
		m, _ := handMixer(t, &out)
		m.SetSfxVolume(0.5)
		m.SetSfxMuted(mute)
		if play {
			flat := make([]float32, AudioSampleRate)
			for i := range flat {
				flat[i] = level
			}
			m.deck.Load(len(flat), oneClip(1, flat, nil))
			m.deck.Play()
		}
		for range periods {
			m.renderTick()
		}
		left, _ := ears(out.last)
		return left
	}
	alone, with, muted := run(false, false, 0), run(true, false, 0.1), run(true, true, 0.1)
	for i := range alone {
		if v := with[i] - alone[i]; math.Abs(v-0.05) > 2e-4 {
			t.Fatalf("frame %d holds %g of the deck, not half of it over music as loud as without", i, v)
		}
		if muted[i] != alone[i] {
			t.Fatalf("a muted deck is heard at frame %d", i)
		}
	}
}

// writes keeps the last period written to it
type writes struct{ last []byte }

func (w *writes) Write(p []byte) (int, error) { w.last = append(w.last[:0], p...); return len(p), nil }

var _ io.Writer = &writes{}
