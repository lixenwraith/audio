package audio

import (
	"cmp"
	"math"
	"slices"
)

// kit binds the instruments to what they play: each drum to its rendered takes,
// the full-velocity layer aliasing the cache, and each tonal instrument to its
// voice. Voices read through it at trigger time, which is what lets a hot-reload
// reach every voice in every PatternPlayer.
type kit struct {
	ids    [InstrumentCount]SoundID
	takes  [InstrumentCount]drumTakes
	voices []*VoiceDef // by InstrumentType; a drum's and an unset voice's nil
	tuning float64     // the ratio every tonal note's frequency is scaled by; zero reads as one, A440
	only   []bool      // by InstrumentType, the instruments that sound; nil for all
}

// drumTakes is a drum's rendered set: its variants once a velocity layer, the
// layers ascending as their velocities
type drumTakes struct {
	vel    []float64
	layers [][]floatBuffer
}

// take is variant n of the drum's layer nearest vel, nil when it has none: a
// harder hit plays a brighter take as well as a louder one
func (k *kit) take(i InstrumentType, vel float64, n uint32) floatBuffer {
	t := &k.takes[i]
	l := nearestLayer(t.vel, vel)
	if l >= len(t.layers) || len(t.layers[l]) == 0 {
		return nil
	}
	return t.layers[l][n%uint32(len(t.layers[l]))]
}

// nearestLayer is the layer of the ascending velocities vels nearest vel
func nearestLayer(vels []float64, vel float64) int {
	l := 0
	for l+1 < len(vels) && vel > (vels[l]+vels[l+1])/2 {
		l++
	}
	return l
}

// sounds says whether an instrument plays on this kit: every one unless only
// names some, as a render of one line of a song does
func (k *kit) sounds(i InstrumentType) bool {
	return k == nil || k.only == nil || (i >= 0 && int(i) < len(k.only) && k.only[i])
}

// ratio is the tuning's frequency ratio, one when unset and for the nil kit
// tests play on
func (k *kit) ratio() float64 {
	if k == nil || k.tuning <= 0 {
		return 1
	}
	return k.tuning
}

var drumSoundNames = [InstrumentCount]string{
	InstrKick:     "kick",
	InstrSnare:    "snare",
	InstrHihat:    "hihat",
	InstrClap:     "clap",
	InstrTom:      "tom",
	InstrCrash:    "crash",
	InstrRide:     "ride",
	InstrRideBell: "ridebell",
}

// buildKit renders the frozen registry into c and the drums' velocity layers into
// the kit, each drum the sound names gives it, all as one batch of takes
func buildKit(c *soundCache, shapes map[string]SoundShape, names [DrumCount]string, keep *Renders) *kit {
	p := planStart(shapes, names)
	p.r.run(keep)
	k := p.empty(c)
	p.into(c, k)
	return k
}

// startSounds is what a start renders: every sound's set at full velocity, the
// cache's, and each drum's velocity layers, its full one that set
type startSounds struct {
	store [][]floatBuffer
	ids   [DrumCount]SoundID
	takes [DrumCount]drumTakes
	r     renders
	in    func() // called once a mixer has taken them in
}

// planStart plans the frozen registry's sounds and the drums names binds
func planStart(shapes map[string]SoundShape, names [DrumCount]string) *startSounds {
	return planSounds(registeredSounds(), SoundIDByName, shapes, names)
}

// planSounds plans defs, by SoundID, and the drums names binds, found by byName
func planSounds(defs []*SoundDef, byName func(string) SoundID, shapes map[string]SoundShape, names [DrumCount]string) *startSounds {
	p := &startSounds{store: make([][]floatBuffer, len(defs))}
	for id := 1; id < len(defs); id++ {
		p.store[id] = p.r.set(defs[id], shapes[defs[id].Name], 1)
	}
	for i, name := range names {
		if id := byName(name); id != SoundNone && int(id) < len(defs) {
			p.ids[i] = id
			p.takes[i] = p.r.takes(defs[id], shapes[name], p.store[id])
		}
	}
	return p
}

// empty sizes c to the start's sounds and returns the kit its drums bind, neither
// holding a take yet
func (p *startSounds) empty(c *soundCache) *kit {
	c.store = make([][]floatBuffer, len(p.store))
	k := &kit{voices: voiceTable()}
	copy(k.ids[:], p.ids[:])
	return k
}

// into puts the rendered sounds where nothing newer stands: a set no reload
// replaced, a drum still bound to its sound with no takes. It runs on the
// goroutine that owns c and k.
func (p *startSounds) into(c *soundCache, k *kit) {
	for id, set := range p.store {
		if id < len(c.store) && c.store[id] == nil {
			c.store[id] = set
		}
	}
	for i, id := range p.ids {
		if k.ids[i] == id && len(k.takes[i].layers) == 0 {
			k.takes[i] = p.takes[i]
		}
	}
}

// offlineDrum is a drum's takes kept from one offline render for the next, good
// while the registry holds the same definition under the same shape
type offlineDrum struct {
	d     *SoundDef
	shape SoundShape
	takes drumTakes
}

// offlineTakes is a drum's takes for an offline render, rendered again only when
// neither of the last two definitions and shapes it played is asked: a corpus
// renders thousands of loops on one kit, and a song's render on its matched kit
// swaps with the transport's
func (ae *AudioEngine) offlineTakes(i InstrumentType, d *SoundDef, shape SoundShape) drumTakes {
	ae.kitMu.Lock()
	defer ae.kitMu.Unlock()
	o := &ae.offline[i]
	switch {
	case o[0].d == d && o[0].shape == shape:
	case o[1].d == d && o[1].shape == shape:
		o[0], o[1] = o[1], o[0]
	default:
		o[0], o[1] = offlineDrum{d: d, shape: shape, takes: renderTakes(d, shape, nil)}, o[0]
	}
	return o[0].takes
}

// rebind points the kit at a re-rendered set. Mix-goroutine confined. Voices
// already ringing hold their own buffer alias and complete on the old take;
// the next trigger picks up the new one.
func (k *kit) rebind(id SoundID, t drumTakes) {
	if id == SoundNone {
		return
	}
	for i := range k.ids {
		if k.ids[i] == id {
			k.takes[i] = t
		}
	}
}

// voice is the instrument's voice, the default sine for one no voice defines; a
// nil kit, which tests play on, has none.
func (k *kit) voice(i InstrumentType) *VoiceDef {
	if k != nil && i >= 0 && int(i) < len(k.voices) && k.voices[i] != nil {
		return k.voices[i]
	}
	return &defaultVoice
}

// setVoice installs a voice, growing the table for an instrument a document
// added. Mix-goroutine confined; a note already sounding keeps the spec it began on.
func (k *kit) setVoice(i InstrumentType, d *VoiceDef) {
	if i < 0 {
		return
	}
	for int(i) >= len(k.voices) {
		k.voices = append(k.voices, nil)
	}
	k.voices[i] = d
}

// kitDrums is the sound each drum plays and its takes, what SetKit hands the mixer
type kitDrums struct {
	ids   [DrumCount]SoundID
	takes [DrumCount]drumTakes
}

func (k *kit) bind(d *kitDrums) {
	for i := range d.ids {
		k.ids[i], k.takes[i] = d.ids[i], d.takes[i]
	}
}

// ToneBands is how many bands a rip reads a drum's tone in, toneEdges' bands
const ToneBands = 12

// The tone's bands, a hit's frames (toneN samples at RipRate every RipHop) and
// the window its level is read over
var toneEdges = [ToneBands + 1]float64{30, 60, 100, 160, 250, 400, 630, 1000, 1600, 2500, 4000, 6300, 11000}

const (
	toneN      = 1024
	toneReach  = 8    // frames from a hit's own its added power is read over
	toneLevel  = 0.06 // seconds a hit's level is read over, and a lone hihat's distance from any other drum
	toneFewest = 4    // hits a drum is read over at the fewest
)

// RipTone is how a drum sounds in a recording, read over the quarter of its hits
// with the least sounding before them: the median power a hit adds in each tone
// band in dB, and the median A-weighted level over 60 ms from a hit, a hihat's
// from the hits no other drum lands within 60 ms of. Hits and Levels count the
// hits read, none where fewer than four were.
type RipTone struct {
	Bands        [ToneBands]float64
	Level        float64
	Hits, Levels int
}

// kitMatch is how each drum's measured difference becomes its eq, the rules the
// ear test left: a band under hold takes the first band's value at or over it, a
// band under from stays flat, one over top gains limit dB at most, and the whole
// scales by scale; lo and hi bound the drum's level against the kick's, in dB.
var kitMatch = [InstrClap]struct{ from, hold, top, limit, scale, lo, hi float64 }{
	InstrKick:  {top: 630, limit: 8, scale: 1},
	InstrSnare: {hold: 100, scale: 0.875, lo: -2, hi: 5},
	InstrHihat: {from: 1000, scale: 1, lo: -20, hi: -8},
}

// kitFloor and kitCeiling bound every band of a matched drum's eq, in dB
const kitFloor, kitCeiling = -24, 30

// toneCenter is band b's center in Hz, the geometric mean of its edges
func toneCenter(b int) float64 { return math.Sqrt(toneEdges[b] * toneEdges[b+1]) }

// drumTones reads each drum's tone in x at RipRate and its level in y at rate,
// the same sound, its hits starting at their seconds
func drumTones(x, y []float64, rate int, at [InstrClap][]float64) [InstrClap]RipTone {
	var out [InstrClap]RipTone
	tr, last := newToneReader(), toneLast(len(x))
	for d, times := range at {
		var reads []toneRead
		for _, t := range times {
			if f := int(math.Round(t / RipFrameSec)); toneFits(f, last) {
				reads = append(reads, tr.read(x, 0, f))
			}
		}
		out[d].Bands, out[d].Hits = toneOf(reads)
	}
	drumLevels(aWeight(y, rate), rate, at, &out)
	return out
}

// hitStarts moves each hit, in seconds, to where it starts in x at RipRate
func hitStarts(x []float64, at [InstrClap][]float64) (out [InstrClap][]float64) {
	for d, times := range at {
		for _, t := range times {
			out[d] = append(out[d], hitStart(x, 0, t))
		}
	}
	return out
}

// hitStart moves a hit at t seconds to the start of the frame within four of it
// whose RipHop samples hold the most more energy than the frame's before: where
// the hit starts, which a front end places a frame or two early. x is the
// recording at RipRate from sample x0, as far as it was heard.
func hitStart(x []float64, x0 int, t float64) float64 {
	energy := func(u int) (e float64) {
		a, b := min(max(u*RipHop-x0, 0), len(x)), min(max((u+1)*RipHop-x0, 0), len(x))
		for _, v := range x[a:b] {
			e += v * v
		}
		return e
	}
	f := int(math.Round(t / RipFrameSec))
	best, rise := f, math.Inf(-1)
	for u := max(f-4, 1); u <= f+4; u++ {
		if r := energy(u) - energy(u-1); r > rise {
			best, rise = u, r
		}
	}
	return float64(best) * RipFrameSec
}

// toneRead is a hit's read of its drum's tone: the mean power in each band over
// the five frames ending four before it, their sum, and over the toneReach
// frames from it
type toneRead struct {
	before, after [ToneBands]float64
	sum           float64
}

// toneReader reads hits' tones, its transform and each bin's band kept from
// hit to hit
type toneReader struct {
	s   *stft
	bin []int
}

func newToneReader() *toneReader {
	r := &toneReader{s: newSTFT(toneN), bin: make([]int, toneN/2+1)}
	for k := range r.bin {
		f := float64(k) * RipRate / toneN
		r.bin[k] = -1
		for b := range ToneBands {
			if toneEdges[b] <= f && f < toneEdges[b+1] {
				r.bin[k] = b
			}
		}
	}
	return r
}

// read is the tone of a hit on frame t of x at RipRate, x the recording from
// sample x0 holding the samples the read's frames span
func (r *toneReader) read(x []float64, x0, t int) toneRead {
	mean := func(from, to int) (p [ToneBands]float64) {
		for u := from; u < to; u++ {
			for k, m := range r.s.at(x, u*RipHop+toneN/2-x0) {
				if r.bin[k] >= 0 {
					p[r.bin[k]] += m * m / float64(to-from)
				}
			}
		}
		return p
	}
	tr := toneRead{before: mean(t-9, t-4), after: mean(t, t+toneReach)}
	for _, p := range tr.before {
		tr.sum += p
	}
	return tr
}

// toneLast is the first frame whose tone frames run past a recording of n
// samples at RipRate
func toneLast(n int) int { return (n - toneN + RipHop - 1) / RipHop }

// toneFits reports whether a hit on frame t has a tone read before and after it
// within a recording whose tone frames end at last
func toneFits(t, last int) bool { return t >= 10 && t+toneReach < last }

// toneOf is the median over the quietest quarter of the reads, in order of the
// hits, of the band power each adds, its frames from its own less the five
// ending four before it, in dB, and how many were read; none under toneFewest
func toneOf(reads []toneRead) (bands [ToneBands]float64, n int) {
	if len(reads) < toneFewest {
		return bands, 0
	}
	reads = slices.Clone(reads)
	slices.SortStableFunc(reads, func(a, b toneRead) int { return cmp.Compare(a.sum, b.sum) })
	reads = reads[:max(len(reads)/4, toneFewest)]
	v := make([]float64, len(reads))
	for b := range bands {
		for i, r := range reads {
			v[i] = max(r.after[b]-r.before[b], 1e-9)
		}
		bands[b] = 10 * math.Log10(median(v))
	}
	return bands, len(reads)
}

// drumLevels sets each drum's level in y at rate, A-weighted, its hits at their
// seconds, ascending: the median power over 60 ms from each of the quarter of its
// hits quietest over the 70 ms ending 10 ms before them, a hihat's alone
func drumLevels(y []float64, rate int, at [InstrClap][]float64, out *[InstrClap]RipTone) {
	dur := float64(len(y)) / float64(rate)
	for d, times := range at {
		var reads []levelRead
		for _, t := range times {
			if levelFits(InstrumentType(d), t, dur, at) {
				reads = append(reads, readLevel(y, 0, rate, t))
			}
		}
		out[d].Level, out[d].Levels = levelOf(reads)
	}
}

// levelRead is a hit's read of its drum's level, in dB: the power over the 70 ms
// ending 10 ms before it and over toneLevel from it
type levelRead struct{ before, level float64 }

// readLevel is the level of a hit at t seconds in y at rate, A-weighted, y the
// recording from sample y0 as far as it was heard
func readLevel(y []float64, y0, rate int, t float64) levelRead {
	power := func(from, to float64) float64 {
		a, b := max(int(from*float64(rate)), 0), min(max(int(to*float64(rate)), 1), y0+len(y))
		var e float64
		for _, v := range y[max(min(a, b)-y0, 0):max(b-y0, 0)] {
			e += v * v
		}
		return 10 * math.Log10(e/float64(max(b-a, 1))+1e-12)
	}
	return levelRead{power(t-0.08, t-0.01), power(t, t+toneLevel)}
}

// levelFits reports whether a hit of drum d at t seconds, in a recording dur
// seconds long whose hits are at, has its level read: one at least 0.1 s from
// either end, a hihat only where no kick or snare lands within toneLevel
func levelFits(d InstrumentType, t, dur float64, at [InstrClap][]float64) bool {
	near := func(others []float64) bool {
		i, _ := slices.BinarySearch(others, t)
		return i < len(others) && others[i]-t <= toneLevel || i > 0 && t-others[i-1] <= toneLevel
	}
	return t > 0.1 && t < dur-0.1 && (d != InstrHihat || !near(at[InstrKick]) && !near(at[InstrSnare]))
}

// levelOf is the median level of the quarter of the reads, in order of the
// hits, quietest before them, and how many were read; none under toneFewest
func levelOf(reads []levelRead) (float64, int) {
	if len(reads) < toneFewest {
		return 0, 0
	}
	reads = slices.Clone(reads)
	slices.SortStableFunc(reads, func(a, b levelRead) int { return cmp.Compare(a.before, b.before) })
	reads = reads[:max(len(reads)/4, toneFewest)]
	lv := make([]float64, len(reads))
	for i, r := range reads {
		lv[i] = r.level
	}
	return median(lv), len(reads)
}

// median is the middle of v, the mean of the two middles of an even count,
// sorting v in place
func median(v []float64) float64 {
	slices.Sort(v)
	n := len(v)
	return (v[(n-1)/2] + v[n/2]) / 2
}

// matched reports a drum whose tone the rip read and the registry holds a sound for
func (r *Rip) matched(d InstrumentType) bool {
	return r.Tone[d].Hits > 0 && SoundDefByName(drumSoundNames[d]) != nil
}

// Kit is the registered drums matched to the recording's (Rip.Tone), a sound for
// each drum Song names one for, <name>_<drum>: the drum with an eq of its tone in
// the recording less its tone in a render of the rip's hits, under kitMatch's
// rules, and its level moved to stand against the kick as in the recording,
// within kitMatch's bounds, the loudest at a norm of one at most
func (r *Rip) Kit(name string) []*SoundDef {
	var plain, kit [InstrClap]*SoundDef
	for d := range plain {
		plain[d] = SoundDefByName(drumSoundNames[d])
	}
	hits := slices.DeleteFunc(r.Hits(), func(h RipHit) bool { return h.Drum >= InstrClap }) // the three lines' alone are matched
	var at [InstrClap][]float64
	for _, h := range hits {
		at[h.Drum] = append(at[h.Drum], h.Start)
	}
	y := beat(hits, plain)
	x := resample(y, AudioSampleRate, RipRate)
	own := drumTones(x, y, AudioSampleRate, hitStarts(x, at))
	var out []*SoundDef
	for d, p := range plain {
		kit[d] = p
		if !r.matched(InstrumentType(d)) {
			continue
		}
		m := p.Clone()
		m.Name = name + "_" + drumSoundNames[d]
		if own[d].Hits > 0 {
			rule := kitMatch[d]
			eq := Proc{Kind: "eq", Bands: make([]Band, ToneBands)}
			held := 0
			for toneCenter(held) < rule.hold {
				held++
			}
			for b := range eq.Bands {
				c := toneCenter(b)
				v := r.Tone[d].Bands[b] - own[d].Bands[b]
				if c < rule.hold {
					v = r.Tone[d].Bands[held] - own[d].Bands[held]
				}
				if c < rule.from {
					v = 0
				}
				if rule.top > 0 && c > rule.top {
					v = min(v, rule.limit)
				}
				eq.Bands[b] = Band{Freq: c, DB: min(max(v*rule.scale, kitFloor), kitCeiling)}
			}
			m.Chain = append(m.Chain, eq)
		}
		kit[d] = m
		out = append(out, m)
	}
	if len(out) == 0 || r.Tone[InstrKick].Levels == 0 {
		return out
	}
	// each drum's track rendered once and mixed at the gain its level moved by,
	// read twice: a drum's level holds the tails of the others under it; each read
	// finds the hits' starts again, as an eq moves where a hit's energy rises
	var tracks [InstrClap][]float64
	gain := [InstrClap]float64{}
	for d := range kit {
		var one [InstrClap]*SoundDef
		one[d], gain[d] = kit[d], 1
		tracks[d] = beat(hits, one)
	}
	for range 2 {
		clear(y)
		for d, track := range tracks {
			for i, v := range track {
				y[i] += gain[d] * v
			}
		}
		var lv [InstrClap]RipTone
		drumLevels(aWeight(y, AudioSampleRate), AudioSampleRate, hitStarts(resample(y, AudioSampleRate, RipRate), at), &lv)
		for d, m := range kit {
			rule := kitMatch[d]
			if d == int(InstrKick) || m == plain[d] || r.Tone[d].Levels == 0 || lv[d].Levels == 0 || lv[InstrKick].Levels == 0 {
				continue
			}
			db := min(max(r.Tone[d].Level-r.Tone[InstrKick].Level, rule.lo), rule.hi) - (lv[d].Level - lv[InstrKick].Level)
			louder(m, db)
			gain[d] *= math.Pow(10, db/20)
		}
	}
	var loud float64 // the loudest norm, divided by: its level in dB does not round back to one
	for _, m := range out {
		if !m.Raw {
			loud = max(loud, m.Norm)
		}
	}
	for _, m := range out {
		switch {
		case loud <= 1:
		case m.Raw:
			m.Chain = append(m.Chain, Proc{Kind: "gain", Amount: 1 / loud})
		default:
			m.Norm = normOf(m.Norm) / loud
		}
	}
	return out
}

// louder raises a sound by db: its norm, or a gain after its chain when it is raw
func louder(d *SoundDef, db float64) {
	g := math.Pow(10, db/20)
	if d.Raw {
		d.Chain = append(d.Chain, Proc{Kind: "gain", Amount: g})
		return
	}
	d.Norm = normOf(d.Norm) * g
}

// beat renders hits at AudioSampleRate from the recording's start on drums, a
// drum's take as a drum voice plays it at the hit's velocity
func beat(hits []RipHit, drums [InstrClap]*SoundDef) []float64 {
	var k kit
	for d, s := range drums {
		if s != nil {
			k.takes[d] = renderTakes(s, SoundShape{}, nil)
		}
	}
	var end float64
	for _, h := range hits {
		end = max(end, h.Start)
	}
	out := make([]float64, int((end+1)*AudioSampleRate))
	var n [InstrClap]uint32
	for _, h := range hits {
		if take := k.take(h.Drum, h.Vel, n[h.Drum]); take != nil && h.Start >= 0 {
			mixAt(out, take, int(h.Start*AudioSampleRate), h.Vel)
			n[h.Drum]++
		}
	}
	return out
}
