package audio

import (
	"cmp"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lixenwraith/vmath"
)

// SoundShape is embedder-supplied per-sound shaping applied at render time.
// Zero fields mean "unmodified". Length is ignored by specs marked
// fixed_length.
type SoundShape struct {
	Pitch  float64 `toml:"pitch,omitempty"`
	Length float64 `toml:"length,omitempty"`
}

func norm(v float64) float64 {
	if v <= 0 {
		return 1.0
	}
	return v
}

// Deterministic per-variant deviation walk (peak-to-peak), the default of a
// spec's pitch_walk and length_walk.
const (
	SoundPitchWalk  = 0.10
	SoundLengthWalk = 0.24
)

// variance is one take's deviation: its pitch and length walk, the velocity it is
// struck at and where its stroke lands
type variance struct{ pitch, length, vel, stroke float64 }

// respond is a parameter's scale under velocity and stroke: vel to the power
// k, times 1+s·stroke; exactly one for a sound that sets neither
func (v variance) respond(k, s float64) float64 {
	r := 1.0
	if k != 0 {
		r = math.Pow(v.vel, k)
	}
	if s != 0 {
		r *= 1 + s*v.stroke
	}
	return r
}

// Shaping bounds. ValidateSound bounds the spec; it cannot see a SoundShape,
// which arrives from the embedder at render time. Clamping the composed value
// is what makes checkFreq's Nyquist guarantee actually hold, and what stops a
// stray Length from allocating a multi-minute buffer during Start.
const (
	minPitchScale  = 0.5
	minLengthScale = 0.05
	maxLengthScale = 4.0
	// maxRespondHz holds a filter that velocity or a stroke moves under Nyquist
	maxRespondHz = 0.45 * AudioSampleRate
)

func clampScale(v, lo, hi float64) float64 {
	switch {
	case !finite(v):
		return 1.0
	case v < lo:
		return lo
	case v > hi:
		return hi
	}
	return v
}

// RenderVariants renders a spec's variant set under embedder shaping, at full
// velocity. Each render draws from an rng seeded by (name, variant index), so
// noise realizations are stable regardless of registration order: overriding or
// inserting a sound cannot perturb any other sound's timbre.
func RenderVariants(d *SoundDef, p SoundShape) []floatBuffer {
	var r renders
	out := r.set(d, p, 1)
	r.run(nil)
	return out
}

// renderTakes renders a drum's velocity layers; full, the set at full velocity
// when the caller holds it already, is the top layer it shares
func renderTakes(d *SoundDef, p SoundShape, full []floatBuffer) drumTakes {
	var r renders
	t := r.takes(d, p, full)
	r.run(nil)
	return t
}

// renders is takes planned to render together, each into its set's slot, which
// holds it once they have rendered
type renders []render

// render is variant i of d struck as v, its noise drawn from a stream of its own
type render struct {
	d    *SoundDef
	v    variance
	i    int
	into *floatBuffer
}

// takes plans a drum's velocity layers, sharing full as renderTakes does
func (r *renders) takes(d *SoundDef, p SoundShape, full []floatBuffer) drumTakes {
	vels := d.Velocities
	if len(vels) == 0 {
		vels = []float64{1}
	}
	t := drumTakes{vel: vels, layers: make([][]floatBuffer, len(vels))}
	for i, v := range vels {
		if v == 1 && full != nil {
			t.layers[i] = full
		} else {
			t.layers[i] = r.set(d, p, v)
		}
	}
	return t
}

// set plans the variants at one velocity
func (r *renders) set(d *SoundDef, p SoundShape, vel float64) []floatBuffer {
	vs := takeVariances(d, p, vel)
	out := make([]floatBuffer, len(vs))
	for i, v := range vs {
		*r = append(*r, render{d: d, v: v, i: i, into: &out[i]})
	}
	return out
}

// run renders the takes on the caller, over the machine's processors
func (r renders) run(keep *Renders) {
	newRendering(r, keep).work(runtime.GOMAXPROCS(0), false)
}

// behind renders the takes behind the caller, on every processor but the one it
// is left; on js, whose one thread the host's events wait on, in slices
func (r renders) behind(keep *Renders) *Rendering {
	g := newRendering(r, keep)
	go g.work(max(runtime.GOMAXPROCS(0)-1, 1), runtime.GOOS == "js")
	return g
}

// Rendering is takes rendering behind their caller, Prepare's or a Start's: how
// far they are, and when each holds its samples
type Rendering struct {
	takes   renders
	keep    *Renders
	weights []uint64 // each take's share of the work, its cost
	total   uint64
	done    atomic.Uint64
	halts   chan struct{} // closed to leave the takes not begun
	haltOne sync.Once
	fin     chan struct{}
}

// newRendering orders the takes longest first, so no long sound's takes are left
// to one processor at the end
func newRendering(r renders, keep *Renders) *Rendering {
	slices.SortStableFunc(r, func(a, b render) int { return cmp.Compare(b.cost(), a.cost()) })
	g := &Rendering{takes: r, keep: keep, weights: make([]uint64, len(r)), halts: make(chan struct{}), fin: make(chan struct{})}
	for j, t := range r {
		g.weights[j] = uint64(t.cost()*1e6) + 1
		g.total += g.weights[j]
	}
	return g
}

// Rendered is the share of the work done, from 0 to 1, each take weighed by its
// samples times its stages
func (g *Rendering) Rendered() float64 {
	if g.total == 0 {
		return 1
	}
	return float64(g.done.Load()) / float64(g.total)
}

// Done is closed once every take holds its samples, or the render was stopped
func (g *Rendering) Done() <-chan struct{} { return g.fin }

// halt leaves the takes not begun; those begun finish
func (g *Rendering) halt() { g.haltOne.Do(func() { close(g.halts) }) }

func (g *Rendering) halted() bool {
	select {
	case <-g.halts:
		return true
	default:
		return false
	}
}

// work renders the takes over n goroutines, the caller's among them, once the
// render before it on its keep is done: one at a time, a later one takes what an
// earlier one kept rather than racing it for processors. A slice ends with a sleep,
// which leaves js's thread to the host's event loop: a fetch's reply or a key
// reaches Go only while every goroutine waits.
func (g *Rendering) work(n int, sliced bool) {
	defer close(g.fin)
	if prev := g.keep.queue(g); prev != nil {
		select {
		case <-prev.fin:
		case <-g.halts:
			return
		}
	}
	keys := g.digests()
	var next atomic.Int64
	work := func() {
		slice := time.Now()
		for j := next.Add(1) - 1; j < int64(len(g.takes)) && !g.halted(); j = next.Add(1) - 1 {
			t := g.takes[j]
			*t.into = g.take(t, keys)
			g.done.Add(g.weights[j])
			if sliced {
				runtime.Gosched()
				if time.Since(slice) >= renderSlice {
					time.Sleep(time.Millisecond)
					slice = time.Now()
				}
			}
		}
	}
	var wg sync.WaitGroup
	for range min(n, len(g.takes)) - 1 {
		wg.Go(work)
	}
	work()
	wg.Wait()
}

// digests is each definition's digest, once a definition, where a keep is used
func (g *Rendering) digests() map[*SoundDef]digest {
	if g.keep == nil {
		return nil
	}
	keys := make(map[*SoundDef]digest)
	for _, t := range g.takes {
		if _, ok := keys[t.d]; !ok {
			if k, ok := defDigest(t.d); ok {
				keys[t.d] = k
			}
		}
	}
	return keys
}

// take renders t, or takes it from the keep: kept, or waited for where another
// render has begun it
func (g *Rendering) take(t render, keys map[*SoundDef]digest) floatBuffer {
	key, ok := keys[t.d]
	if !ok {
		return t.render()
	}
	e, mine := g.keep.claim(takeKey{def: key, v: t.v, i: t.i})
	if mine {
		e.buf = t.render()
		close(e.done)
	} else {
		<-e.done
	}
	return e.buf
}

func (t render) render() floatBuffer {
	return renderSound(t.d, t.v, rand.New(rand.NewPCG(fnv64a(t.d.Name), uint64(t.i)+1)))
}

// cost is what a take's render time follows: its samples times its stages
func (t render) cost() float64 {
	return t.d.totalSeconds() * t.v.length * float64(len(t.d.Layer)+len(t.d.Bus)+1)
}

// takeVariances is each variant's variance at one velocity. A variant's stroke
// lands at its own place in [-1,1], the places spread evenly over the set and
// drawn in a seeded order, so one velocity layer's variant n is another's
// stroke n.
func takeVariances(d *SoundDef, p SoundShape, vel float64) []variance {
	n := d.Variants
	if n < 1 {
		n = SoundVariants
	}
	pw, lw := d.PitchWalk, d.LengthWalk
	if pw == 0 {
		pw = SoundPitchWalk
	}
	if lw == 0 {
		lw = SoundLengthWalk
	}
	bp, bl := norm(p.Pitch), norm(p.Length)
	if d.FixedLength {
		bl, lw = 1.0, 0
	}
	if d.Loop {
		// one take at its own pitch and length: a walk would move its rates off the seam
		n, bl, pw, lw = 1, 1.0, 0, 0
	}
	sr := rand.New(rand.NewPCG(fnv64a(d.Name), 0))
	at := sr.Perm(n)
	out := make([]variance, n)
	for i := range n {
		f := float64(i)/float64(n) - 0.5
		out[i] = variance{
			pitch:  clampScale(bp*(1+pw*f), minPitchScale, maxPitchScale),
			length: clampScale(bl*(1+lw*f), minLengthScale, maxLengthScale),
			vel:    vel,
			stroke: 2*(float64(at[i])+sr.Float64())/float64(n) - 1,
		}
	}
	return out
}

// RenderPreview renders one take at unity variance, bypassing the registry and the
// variant walk: the editor's per-keystroke path, well under a millisecond for a
// 200ms spec. Validation runs first, so a mutation that would produce non-finite
// samples is reported rather than played. The result is the canonical sound, not
// variant 0: the variants deviate from it either way. RenderVariants renders the set.
func RenderPreview(d *SoundDef, p SoundShape) ([]float64, error) {
	if err := ValidateSound(d); err != nil {
		return nil, err
	}
	bp, bl := norm(p.Pitch), norm(p.Length)
	if d.FixedLength || d.Loop {
		bl = 1.0
	}
	v := variance{
		pitch:  clampScale(bp, minPitchScale, maxPitchScale),
		length: clampScale(bl, minLengthScale, maxLengthScale),
		vel:    1,
	}
	return renderSound(d, v, rand.New(rand.NewPCG(fnv64a(d.Name), 1))), nil
}

// renderSound is total: ValidateSound has already excluded every input that
// could fail. It runs on the wiring goroutine, before the mixer exists.
func renderSound(d *SoundDef, v variance, rng *rand.Rand) floatBuffer {
	ts := v.length
	total := samplesOf(d.totalSeconds() * ts)
	// A loop renders on past its end by the seam, which foldSeam lays over its head
	seam := 0
	if d.Loop {
		seam = min(samplesOf(LoopSeam.Seconds()), total/2)
		total += seam
	}
	master := make(floatBuffer, total)

	buses := make(map[string]floatBuffer, len(d.Bus))
	for i := range d.Bus {
		buses[d.Bus[i].Name] = make(floatBuffer, total)
	}
	named := make(map[string]floatBuffer, len(d.Layer))
	lift := liftOf(d, v)
	scratch := make(floatBuffer, total) // every layer's but a named one's, which later layers read

	for i := range d.Layer {
		l := &d.Layer[i]
		off := samplesOf(l.Offset * ts)
		n := total - off
		if l.Length > 0 {
			n = min(samplesOf(l.Length*ts), total-off)
		}
		if n <= 0 {
			continue
		}
		buf := scratch[:n]
		if l.Name != "" {
			buf = make(floatBuffer, n)
			named[l.Name] = buf // aliased read-only by mixAt and later refs
		}
		renderSource(buf, &l.Source, v, ts, lift, rng, named)
		applyChain(buf, l.Chain, v, ts, lift)
		mixAt(busOf(master, buses, l.Bus), buf, off, gainOf(l.Gain)*v.respond(l.VelGain, l.Stroke))
	}

	for _, bi := range busOrder(d) {
		b := &d.Bus[bi]
		buf := buses[b.Name]
		applyChain(buf, b.Chain, v, ts, lift)
		mixAt(busOf(master, buses, b.To), buf, samplesOf(b.Offset*ts), gainOf(b.Gain))
	}

	applyChain(master, d.Chain, v, ts, lift)
	sanitize(master)
	master = foldSeam(master, seam)
	if !d.Raw {
		normalizePeak(master, normOf(d.Norm))
	}
	return master
}

// liftOf is how far the sound's shapers could raise a sample's miss on its way
// out: the product of their drives past one, and without end where it is
// clipped, as a clip's knee jumps a third of its peak for the least shift across
func liftOf(d *SoundDef, v variance) float64 {
	k := 1.0
	of := func(chain []Proc) {
		for i := range chain {
			switch p := &chain[i]; p.Kind {
			case "shape":
				k *= max(p.Drive*v.respond(p.VelTrack, p.Stroke), 1)
			case "clip":
				k = math.Inf(1)
			}
		}
	}
	of(d.Chain)
	for i := range d.Bus {
		of(d.Bus[i].Chain)
	}
	for i := range d.Layer {
		of(d.Layer[i].Chain)
	}
	return k
}

// foldSeam cuts the seam off b's end and crosses it into b's head, so the sample
// after the last is the first: what followed the end fades into what began
func foldSeam(b floatBuffer, seam int) floatBuffer {
	total := len(b) - seam
	for i := range seam {
		w := float64(i) / float64(seam)
		b[i] = b[total+i]*(1-w) + b[i]*w
	}
	return b[:total:total]
}

func busOf(master floatBuffer, buses map[string]floatBuffer, name string) floatBuffer {
	if name == "" {
		return master
	}
	return buses[name]
}

// busOrder returns bus indices deepest-first, so a bus is flushed into its
// target only after everything feeding it has been flushed into it.
func busOrder(d *SoundDef) []int {
	idx := make(map[string]int, len(d.Bus))
	for i := range d.Bus {
		idx[d.Bus[i].Name] = i
	}
	depth := make([]int, len(d.Bus))
	for i := range d.Bus {
		cur := i
		for d.Bus[cur].To != "" {
			cur = idx[d.Bus[cur].To]
			depth[i]++
		}
	}
	order := make([]int, len(d.Bus))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return depth[b] - depth[a] })
	return order
}

// renderSource renders a layer's source into buf, whatever it held
func renderSource(buf floatBuffer, s *Source, v variance, ts, lift float64, rng *rand.Rand, named map[string]floatBuffer) {
	switch s.Kind {
	case "impulse", "burst", "ref", "silence":
		clear(buf) // which these leave as it is between what they write
	}
	switch s.Kind {
	case "osc":
		f := s.Freq * v.pitch * v.respond(s.VelTrack, 0)
		renderOsc(buf, waveOf(s.Wave), f, f, "", 0, s.Vibrato, lift, rng)
	case "sweep":
		end := s.FreqEnd
		if end <= 0 {
			end = s.Freq
		}
		renderOsc(buf, waveOf(s.Wave), s.Freq*v.pitch*v.respond(s.VelTrack, 0), end*v.pitch, s.Curve, s.CurveK, s.Vibrato, lift, rng)
	case "fm":
		mod := s.ModFreq
		if mod <= 0 {
			mod = s.Freq * s.Ratio
		}
		renderFM(buf, s.Freq*v.pitch, mod*v.pitch, s.Index, s.IndexEnd, s.IndexCurve, lift)
	case "noise":
		for i := range buf {
			buf[i] = rng.Float64()*2 - 1
		}
	case "impulse":
		for i := range buf {
			if rng.Float64() < s.Density {
				if rng.Float64() > 0.5 {
					buf[i] = 1.0
				} else {
					buf[i] = -1.0
				}
			}
		}
	case "burst":
		renderBurst(buf, s.Burst, ts, rng)
	case "ref":
		copy(buf, named[s.Ref])
	case "silence":
	}
}

// renderOsc generates one partial, static where f0 == f1, else gliding, linearly or
// along end + (start-end)*exp(-k*t); vibrato multiplies the frequency, so partials of
// separate layers share one modulation. A steady sine is carried (turn); one that
// moves reads the table, its miss growing by lift, under a vibrato by 2π·depth times
// the turns at the top frequency too; a wave with an edge moves a whole step for any shift
func renderOsc(buf floatBuffer, wave int, f0, f1 float64, curve string, k float64, vib *LFO, lift float64, rng *rand.Rand) {
	sr := float64(AudioSampleRate)
	if f0 == f1 && vib == nil {
		if wave == waveSine {
			turn(buf, f0/sr)
			return
		}
		phase, inc := 0.0, f0/sr
		for i := range buf {
			buf[i] = waveSample(wave, phase, rng)
			if phase += inc; phase >= 1 {
				phase -= 1
			}
		}
		return
	}
	n := float64(len(buf))
	if k <= 0 {
		k = 8
	}
	lerp := wave == waveSine && tabled(lift)
	var phase, lfo, lfoInc float64
	lerpVib := false
	if vib != nil {
		lfoInc = vib.Rate / sr
		lerpVib = wave == waveSine && tabled(lift*2*math.Pi*vib.Depth*max(f0, f1)*n/sr)
	}
	exp := f0 != f1 && curve == "exp"
	var glide fall // e^(-k·t)
	var g float64
	if exp {
		glide = newFall(n / k)
	}
	for i := range buf {
		t := float64(i) / n
		var f float64
		switch {
		case f0 == f1:
			f = f0 // under a vibrato
		case exp:
			g = glide.at(i, g)
			f = f1 + (f0-f1)*g
			g *= glide.step
		default:
			f = f0 + (f1-f0)*t
		}
		if vib != nil {
			a := 2 * math.Pi * (lfo + vib.Phase)
			if lerpVib {
				f *= 1 + vib.Depth*vmath.SinLerp(a)
			} else {
				f *= 1 + vib.Depth*math.Sin(a)
			}
			if lfo += lfoInc; lfo >= 1 {
				lfo -= 1
			}
		}
		if lerp {
			buf[i] = vmath.SinLerp(2 * math.Pi * phase)
		} else {
			buf[i] = waveSample(wave, phase, rng)
		}
		if phase += f / sr; phase >= 1 {
			phase -= 1
		}
	}
}

// renderFM is 2-operator FM with an index envelope: a constant index when
// curve is empty, otherwise index -> indexEnd along the named shape.
// The quadratic form is the metal-hit spectrum: rich at onset, pure at tail.
// The modulator's miss moves the carrier's phase 2π times the index, and both
// grow by lift on the way out.
func renderFM(buf floatBuffer, carrier, mod, idx, idxEnd float64, curve string, lift float64) {
	sr := float64(AudioSampleRate)
	n := float64(len(buf))
	cInc, mInc := carrier/sr, mod/sr
	var cp, mp float64
	top := idx
	if curve != "" {
		top = max(idx, idxEnd)
	}
	lerp, lerpMod := tabled(lift), tabled(lift*2*math.Pi*top)
	for i := range buf {
		k := idx
		if curve != "" {
			k = idx + (idxEnd-idx)*shapeCurve(curve, float64(i)/n)
		}
		var m float64
		if lerpMod {
			m = vmath.SinLerp(2 * math.Pi * mp)
		} else {
			m = math.Sin(2 * math.Pi * mp)
		}
		if a := 2 * math.Pi * (cp + k*m); lerp {
			buf[i] = vmath.SinLerp(a)
		} else {
			buf[i] = math.Sin(a)
		}
		if cp += cInc; cp >= 1 {
			cp -= 1
		}
		if mp += mInc; mp >= 1 {
			mp -= 1
		}
	}
}

func renderBurst(buf floatBuffer, b *Burst, ts float64, rng *rand.Rand) {
	sr := float64(AudioSampleRate)
	ln := samplesOf(b.Len * ts)
	gp := int(b.Gap * ts * sr)
	tau := b.Tau * ts * sr
	if tau == 0 {
		tau = math.Inf(1) // a flat burst: a fall that never falls
	}
	pos := 0
	for k := 0; k < b.Count && pos < len(buf); k++ {
		amp := 1 - float64(k)*b.Decay
		if b.AmpJitter > 0 {
			amp *= 1 - b.AmpJitter*rng.Float64()
		}
		if amp < 0 {
			amp = 0
		}
		f, e := newFall(tau), 0.0
		for i := 0; i < ln && pos < len(buf); i++ {
			e = f.at(i, e)
			buf[pos] = (rng.Float64()*2 - 1) * e * amp
			e *= f.step
			pos++
		}
		g := gp
		if b.Jitter > 0 {
			g += int(float64(gp) * b.Jitter * (rng.Float64()*2 - 1))
			if g < 0 {
				g = 0
			}
		}
		pos += g
	}
}

// applyChain runs processors in order, in place. Time parameters scale with
// the length variance; frequencies scale with pitch only where track_pitch
// says so; modulation rates never scale, matching the fixed buzz rates the
// hand-written presets used. Velocity and stroke move a filter's frequency,
// a decay's tau and a shaper's drive where the processor asks. A tremolo's or a
// ring's sine reads the table where lift, the sound's, leaves it within reach.
func applyChain(buf floatBuffer, chain []Proc, v variance, ts, lift float64) {
	sr := float64(AudioSampleRate)
	for i := range chain {
		p := &chain[i]
		pf := 1.0
		if p.TrackPitch {
			pf = v.pitch
		}
		r := 1.0
		if p.VelTrack != 0 || p.Stroke != 0 {
			r = v.respond(p.VelTrack, p.Stroke)
			pf = min(pf*r, maxRespondHz/max(p.Freq, p.FreqEnd, 1))
		}
		q := p.Q
		if q <= 0 {
			q = 0.707
		}
		switch p.Kind {
		case "lp":
			filterBiquadLP(buf, p.Freq*pf, q)
		case "hp":
			filterBiquadHP(buf, p.Freq*pf, q)
		case "bp":
			filterBiquadBP(buf, p.Freq*pf, q)
		case "sweepbp":
			end := p.FreqEnd
			if end <= 0 {
				end = p.Freq
			}
			sweepBiquadBP(buf, p.Freq*pf, end*pf, q)
		case "ar":
			applyEnvelope(buf, p.Attack*ts, p.Release*ts)
		case "decay":
			applyDecayEnvelope(buf, p.Attack*ts, p.Tau*ts*sr*r)
		case "am":
			applyAM(buf, p.Rate, p.Depth, p.Phase, tabled(lift))
		case "ringmod":
			applyRingMod(buf, p.Rate, p.Phase, tabled(lift))
		case "shape":
			applyWaveshaper(buf, p.Drive*r)
		case "clip":
			applyOverdrive(buf, p.Drive*r)
		case "gain":
			g := gainOf(p.Amount)
			for j := range buf {
				buf[j] *= g
			}
		case "eq":
			equalize(buf, p.Bands)
		}
	}
}

func mixAt(dst, src floatBuffer, off int, g float64) {
	if off >= len(dst) {
		return
	}
	n := min(len(src), len(dst)-off)
	dst = dst[off:][:n]
	for i, v := range src[:n] {
		dst[i] += v * g
	}
}

// sanitize scrubs non-finite samples before normalization. Validation makes
// this unreachable; it is cheap insurance against a filter corner on input
// that ultimately comes from disk.
func sanitize(b floatBuffer) {
	for i, v := range b {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			b[i] = 0
		}
	}
}

func waveSample(wave int, phase float64, rng *rand.Rand) float64 {
	switch wave {
	case waveSquare:
		if phase < 0.5 {
			return 1.0
		}
		return -1.0
	case waveSaw:
		return 2.0 * (phase - 0.5)
	case waveNoise:
		return rng.Float64()*2 - 1
	default:
		return math.Sin(2 * math.Pi * phase)
	}
}

// waveOf names a source's or a voice's wave; the string and the modal bank are
// voices' alone, which ValidateSound never admits
func waveOf(s string) int {
	switch s {
	case "square":
		return waveSquare
	case "saw":
		return waveSaw
	case "noise":
		return waveNoise
	case "string":
		return waveString
	case "modal":
		return waveModal
	default:
		return waveSine
	}
}

func shapeCurve(name string, t float64) float64 {
	switch name {
	case "quad":
		return t * t
	case "cube":
		return t * t * t
	case "sqrt":
		return math.Sqrt(t)
	default:
		return t
	}
}

func samplesOf(sec float64) int {
	n := int(sec * float64(AudioSampleRate))
	if n < 1 {
		return 1
	}
	return n
}

func fnv64a(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}
