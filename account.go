package audio

import (
	"cmp"
	"math"
	"math/cmplx"
	"slices"
	"sort"
)

// The accounting holds a rip's notes to the recording: each note's harmonics are
// measured frame by frame, one template a pitch and one activation a note explain
// them together, and a note whose sound the others account for goes, while a
// strike the decoder dropped comes back where the kept notes leave its sound
// unexplained. The constants are the measurement's shape; accScore holds the fit.
const (
	accHarmonics = 16     // harmonics measured a note
	accKeys      = 128    // MIDI's keys, a template each: whatever range the frames have
	accMaxHz     = 6000.0 // under this frequency
	accBefore    = 6      // frames measured before a note's start, for its rise
	accAfter     = 8      // and after its end
	accSpan      = 1720   // frames a note is measured over at most, twenty seconds
	accOnset     = 8      // frames from the start its evidence is read over
	accRise      = 4      // frames after the start an activation may still rise freely
	accSwell     = 1.0116 // and after that by a tenth of a decibel a frame, a held note's swell, never a strike's
	accSweeps    = 5      // passes over the frames fitting the activations and templates
	accInner     = 4      // activation updates a frame each pass
	accDup       = 2      // frames within which two notes of one pitch are one
	accCovered   = 0.7    // the share of a note's harmonics the fit cannot see past which it has no say
	accHeld      = 86     // frames a note the fit cannot see lasts to stay on the heads' word, a second
	accPartials  = 6      // partials the memory follows through a note's start
	accMemGap    = 4      // frames either side of the start over which the window smears the attack
	accMemSpan   = 8      // frames the memory reads before that gap and after it
	accSame      = 0.15   // bins within which two notes' partials are one sound
	accStepCap   = 3.0    // the step a partial's new sound is read up to, in the sound before
)

// accNote is a note as the accounting measures it: its frames, its harmonics'
// magnitudes there, its activation, the other notes' harmonics under its own,
// and the memory of the sound at its first partials through its start
type accNote struct {
	ripNote
	whole  *ripNote // a sound followed across cells, measured as the note the strikes read in its first
	of     *accNote // a followed sound in a cell it moved on to: fitted, and judged with the first
	cand   bool     // a strike the decoder dropped, judged against the kept notes
	t0, t1 int      // frames measured
	f0     float64
	nh     int
	floor  []float32 // the floor's shape at each harmonic
	mag    []float32 // (t1-t0) × nh, a unit sine reading one
	g      []float32 // t1-t0
	terms  []accTerm // by harmonic, termAt[h] to termAt[h+1]
	termAt []int32
	mem    []complex64 // 2·accMemSpan frames × its partials: the sound at each, other pitches' partials taken out
	memCov []uint8     // per partial, the frames after the start another pitch's partial sits on it
	step   float64     // the share of the sound at its free partials the memory does not predict
}

// accTerm is another note's harmonic k under one of this note's, at c of its
// magnitude through the window's lobe
type accTerm struct {
	j int32
	k uint8
	c float32
}

func (n *accNote) frames() int { return n.t1 - n.t0 }

// first is the first frame the measurement needs, where the memory starts
func (n *accNote) first() int { return min(n.t0, n.start-accMemGap-accMemSpan) }

// accLobe is a Hann window's response d bins off its centre, one at zero, zero
// past two
func accLobe(d float64) float64 {
	d = math.Abs(d)
	if d >= 2 {
		return 0
	}
	if math.Abs(d-1) < 1e-6 {
		return 0.5
	}
	if d < 1e-6 {
		return 1
	}
	return math.Abs(math.Sin(math.Pi*d) / (math.Pi * d) / (1 - d*d))
}

// accFloorShape is the floor's spectral shape, a pink slope
func accFloorShape(hz float64) float32 { return float32(math.Sqrt(100 / math.Max(hz, 100))) }

// accNotes lays the notes out for the measurement, in time order
func accNotes(notes []ripNote, cand bool, tuning float64, frames int) []*accNote {
	out := make([]*accNote, 0, len(notes))
	lay := func(a *accNote) bool {
		a.f0 = NoteFreq(a.midi) * math.Pow(2, tuning/1200)
		a.t0 = max(a.start-accBefore, 0)
		a.t1 = min(max(a.end+accAfter, a.start+accMemGap+accMemSpan+1), a.start+accSpan, frames)
		a.nh = min(accHarmonics, int(accMaxHz/a.f0))
		if a.t1 <= a.t0 || a.nh < 1 {
			return false
		}
		a.floor = make([]float32, a.nh)
		for h := range a.floor {
			a.floor[h] = accFloorShape(float64(h+1) * a.f0)
		}
		out = append(out, a)
		return true
	}
	for _, n := range notes {
		a := &accNote{ripNote: n, cand: cand}
		if len(n.cells) < 2 {
			lay(a)
			continue
		}
		// a sound that moves is at no one pitch's harmonics. The fit reads it in each
		// cell while it is there, from its first entry to its last leaving; the cell it
		// was struck in is the note the strikes read, and its verdict is the whole's
		whole := n
		a.whole, a.midi, a.end = &whole, n.cells[0].midi, n.cells[0].end
		if !lay(a) {
			continue
		}
		var later []*accNote
		for _, v := range n.cells[1:] {
			i := slices.IndexFunc(later, func(o *accNote) bool { return o.midi == v.midi })
			if i < 0 {
				later = append(later, &accNote{ripNote: ripNote{start: v.start, end: v.end, midi: v.midi, vel: n.vel}, of: a})
				continue
			}
			later[i].end = v.end
		}
		for _, o := range later {
			lay(o)
		}
	}
	slices.SortFunc(out, byFrame)
	return out
}

// accBin is the Hz a bin of the measuring window spans
const accBin = float64(RipRate) / RipN

// accMeasure reads each note's harmonics off the recording, frame by frame
// under a Hann window of the rip's length, each harmonic's magnitude
// interpolated between the bins either side, and its memory through its start,
// and moves each follow on; a note measured before keeps its activation, a new
// one starts low
func accMeasure(x []float64, notes []*accNote, follows []*accFollow) {
	slices.SortFunc(notes, byFrame)
	for _, n := range notes {
		n.mag = make([]float32, n.frames()*n.nh)
		if len(n.g) != n.frames() {
			n.g = make([]float32, n.frames())
			for u := range n.g {
				n.g[u] = 0.01
			}
		}
		n.mem, n.memCov = make([]complex64, 2*accMemSpan*n.partials()), make([]uint8, n.partials())
	}
	s := newSTFT(RipN)
	scale := 4.0 / RipN
	var m accMemory
	var active []*accNote
	var following []*accFollow
	slices.SortStableFunc(follows, func(a, b *accFollow) int { return a.from - b.from })
	next, nextFollow := 0, 0
	T := 0
	for _, n := range notes {
		T = max(T, n.t1)
	}
	for t := 0; t < T; t++ {
		active = slices.DeleteFunc(active, func(n *accNote) bool { return n.t1 <= t })
		for next < len(notes) && notes[next].first() <= t {
			active = append(active, notes[next])
			next++
		}
		following = slices.DeleteFunc(following, func(w *accFollow) bool { return w.done || w.last <= t })
		for nextFollow < len(follows) && follows[nextFollow].from <= t {
			following = append(following, follows[nextFollow])
			nextFollow++
		}
		if len(active) == 0 && len(following) == 0 {
			continue
		}
		mag := s.at(x, t*RipHop)
		for _, w := range following {
			w.step(t, &m, s, scale, active)
		}
		for _, n := range active {
			if k := n.memFrame(t); k >= 0 {
				m.remember(n, k, t, s, scale, active)
			}
			if t < n.t0 {
				continue
			}
			row := n.mag[(t-n.t0)*n.nh:][:n.nh]
			for h := range n.nh {
				pos := float64(h+1) * n.f0 / accBin
				b := int(pos)
				if b+1 >= len(mag) {
					break
				}
				frac := pos - float64(b)
				row[h] = float32((mag[b]*(1-frac) + mag[b+1]*frac) * scale)
			}
		}
	}
	for _, n := range notes {
		n.step = n.memStep()
	}
}

// partials is how many of a note's harmonics its memory follows
func (n *accNote) partials() int { return min(accPartials, n.nh) }

// memFrame is frame t's index among the note's memory frames, the accMemSpan
// before the gap around its start then the accMemSpan after, or -1
func (n *accNote) memFrame(t int) int {
	switch u := t - n.start; {
	case u >= -accMemGap-accMemSpan && u < -accMemGap:
		return u + accMemGap + accMemSpan
	case u > accMemGap && u <= accMemGap+accMemSpan:
		return accMemSpan + u - accMemGap - 1
	}
	return -1
}

// accMemory holds the small least-squares fit the memory reads a partial with:
// the sinusoids within the window's lobe of it, its own and the other reported
// pitches' partials, fitted together to the bins they span
type accMemory struct {
	fs     []float64 // the sinusoids' frequencies, in bins, the note's own first
	a      [][]float64
	g      []float64 // each sinusoid's lobe at the bin being read
	re     []float64
	im     []float64
	e      []float64 // the first column of the normal equations' inverse
	b0, b1 int       // the bins the last fit read
	lobes  []float64 // each sinusoid's lobe at each of them, read for the noise
	na, nc [][]float64
}

// remember reads note n's partials at its memory frame k, frame t of the
// spectrum s: each partial's complex amplitude with the other reported pitches'
// partials within the lobe fitted beside it; one within accSame bins is the same
// sound and marks the partial covered instead
func (m *accMemory) remember(n *accNote, k, t int, s *stft, scale float64, active []*accNote) {
	P := n.partials()
	for h := range P {
		z, covered := m.partial(n, h, t, s, scale, active)
		if covered && k >= accMemSpan {
			n.memCov[h]++
		}
		n.mem[k*P+h] = complex64(z)
	}
}

// partial reads harmonic h of note n at frame t of the spectrum s, fitted
// beside the other reported pitches' partials within its lobe, and whether one
// of them sits on it
func (m *accMemory) partial(n *accNote, h, t int, s *stft, scale float64, active []*accNote) (complex128, bool) {
	f := float64(h+1) * n.f0 / accBin
	m.fs = append(m.fs[:0], f)
	covered := false
	for _, o := range active {
		if o == n || o.cand || o.midi == n.midi || t < o.start-1 {
			continue
		}
		k0 := int(math.Round(f * accBin / o.f0))
		for q := max(k0-1, 1); q <= min(k0+1, o.nh); q++ {
			switch d := math.Abs(float64(q)*o.f0/accBin - f); {
			case d < accSame:
				covered = true
			case d < 2:
				m.fs = append(m.fs, float64(q)*o.f0/accBin)
			}
		}
	}
	return m.solve(s, scale), covered
}

// accNoiseLag is how a Hann window correlates a noise's bins, a bin and two
// apart, as the window's square's spectrum: a reading of noise is read through it
var accNoiseLag = [...]float64{1, 2.0 / 3, 1.0 / 6}

// noise is the power a noise leaves in the last fit's first amplitude, the
// residual of its bins past the sinusoids fitted read as such a noise, white
// across them; infinite where the bins leave the fit no residual to read
func (m *accMemory) noise(s *stft, scale float64) float64 {
	u, nb := len(m.fs), m.b1-m.b0+1
	if nb <= u || math.IsInf(m.e[0], 0) {
		return math.Inf(1)
	}
	m.lobes = m.lobes[:0]
	var rss float64
	for b := m.b0; b <= m.b1; b++ {
		xr, xi := s.re[b]*scale, s.im[b]*scale
		if b%2 == 1 {
			xr, xi = -xr, -xi
		}
		for i := range u {
			g := accLobe(float64(b) - m.fs[i])
			m.lobes = append(m.lobes, g)
			xr, xi = xr-g*m.re[i], xi-g*m.im[i]
		}
		rss += xr*xr + xi*xi
	}
	// the normal equations again (a), and beside them the lobes through the
	// noise's correlation (c): a noise in the bins leaves tr(a⁻¹c) of itself in
	// the sinusoids, and eᵀce in the first, e the first column of a⁻¹
	for len(m.na) < u {
		m.na, m.nc = append(m.na, nil), append(m.nc, nil)
	}
	a, c := m.na[:u], m.nc[:u]
	for i := range u {
		a[i], c[i] = append(a[i][:0], make([]float64, 2*u)...), append(c[i][:0], make([]float64, u)...)
		for j := range u {
			for b := range nb {
				a[i][j] += m.lobes[b*u+i] * m.lobes[b*u+j]
				for d := max(b-2, 0); d <= min(b+2, nb-1); d++ {
					c[i][j] += m.lobes[b*u+i] * accNoiseLag[max(b-d, d-b)] * m.lobes[d*u+j]
				}
			}
			a[i][u+j] = c[i][j]
		}
		a[i][i] += 1e-6
	}
	for col := range u { // Gauss-Jordan: a's right half becomes a⁻¹c
		p := col
		for r := col + 1; r < u; r++ {
			if math.Abs(a[r][col]) > math.Abs(a[p][col]) {
				p = r
			}
		}
		a[col], a[p] = a[p], a[col]
		if math.Abs(a[col][col]) < 1e-12 {
			return math.Inf(1)
		}
		for j := 2*u - 1; j >= col; j-- {
			a[col][j] /= a[col][col]
		}
		for r := range u {
			if r != col {
				for j := 2*u - 1; j >= col; j-- {
					a[r][j] -= a[r][col] * a[col][j]
				}
			}
		}
	}
	var held, first float64
	for i := range u {
		held += a[i][u+i]
		for j := range u {
			first += m.e[i] * c[i][j] * m.e[j]
		}
	}
	if float64(nb)-held <= 0 {
		return math.Inf(1)
	}
	return rss / (float64(nb) - held) * first
}

// solve fits the sinusoids at m.fs to the bins within the lobe of any of them,
// by the normal equations, and returns the first's complex amplitude
func (m *accMemory) solve(s *stft, scale float64) complex128 {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, f := range m.fs {
		lo, hi = math.Min(lo, f), math.Max(hi, f)
	}
	b0, b1 := max(int(math.Floor(lo-2))+1, 1), min(int(math.Ceil(hi+2))-1, len(s.mag)-2)
	m.b0, m.b1 = b0, b1
	u := len(m.fs)
	for len(m.a) < u {
		m.a = append(m.a, make([]float64, 0))
	}
	m.re, m.im, m.g, m.e = m.re[:0], m.im[:0], m.g[:0], m.e[:0]
	for i := range u {
		m.a[i] = append(m.a[i][:0], make([]float64, u)...)
		m.re, m.im, m.g, m.e = append(m.re, 0), append(m.im, 0), append(m.g, 0), append(m.e, 0)
	}
	m.e[0] = 1
	for b := b0; b <= b1; b++ {
		xr, xi := s.re[b]*scale, s.im[b]*scale
		if b%2 == 1 { // the window's centre as the phase's reference
			xr, xi = -xr, -xi
		}
		for i := range u {
			m.g[i] = accLobe(float64(b) - m.fs[i])
		}
		for i := range u {
			if m.g[i] == 0 {
				continue
			}
			m.re[i] += m.g[i] * xr
			m.im[i] += m.g[i] * xi
			for j := range u {
				m.a[i][j] += m.g[i] * m.g[j]
			}
		}
	}
	for i := range u { // a ridge keeps two partials nearly one apart
		m.a[i][i] += 1e-6
	}
	// Gaussian elimination with the two right-hand sides, the real and the imaginary
	for c := range u {
		p := c
		for r := c + 1; r < u; r++ {
			if math.Abs(m.a[r][c]) > math.Abs(m.a[p][c]) {
				p = r
			}
		}
		m.a[c], m.a[p] = m.a[p], m.a[c]
		m.re[c], m.re[p] = m.re[p], m.re[c]
		m.im[c], m.im[p] = m.im[p], m.im[c]
		m.e[c], m.e[p] = m.e[p], m.e[c]
		if math.Abs(m.a[c][c]) < 1e-12 {
			m.e[0] = math.Inf(1)
			return 0
		}
		for r := c + 1; r < u; r++ {
			f := m.a[r][c] / m.a[c][c]
			for j := c; j < u; j++ {
				m.a[r][j] -= f * m.a[c][j]
			}
			m.re[r] -= f * m.re[c]
			m.im[r] -= f * m.im[c]
			m.e[r] -= f * m.e[c]
		}
	}
	for c := u - 1; c >= 0; c-- {
		for j := c + 1; j < u; j++ {
			m.re[c] -= m.a[c][j] * m.re[j]
			m.im[c] -= m.a[c][j] * m.im[j]
			m.e[c] -= m.a[c][j] * m.e[j]
		}
		m.re[c] /= m.a[c][c]
		m.im[c] /= m.a[c][c]
		m.e[c] /= m.a[c][c]
	}
	return complex(m.re[0], m.im[0])
}

// accLine fits a partial's sound over the frames from t0 as a line in its
// log-amplitude, the slope held within lo and hi a frame (accLevel), and a line
// in its phase (accPhase), and returns the sound the lines predict at frame 0
func accLine(z []complex64, t0 int, adv, lo, hi float64) complex128 {
	level, _, ok := accLevel(z, t0, lo, hi)
	if !ok {
		return 0
	}
	phase, _ := accPhase(z, t0, adv)
	return cmplx.Rect(math.Exp(level), phase)
}

// accLevel fits a partial's sound over the frames from t0 as a line in its
// log-amplitude, each frame weighted by its magnitude, the slope held within lo
// and hi a frame: the level it predicts at frame 0, and its slope
func accLevel(z []complex64, t0 int, lo, hi float64) (level, slope float64, ok bool) {
	var top float64
	for _, v := range z {
		top = math.Max(top, cmplx.Abs(complex128(v)))
	}
	if top <= 0 {
		return 0, 0, false
	}
	var sw, st, stt, sy, sty float64
	for i, v := range z {
		mag := cmplx.Abs(complex128(v))
		w, t, y := mag/top, float64(t0+i), math.Log(mag+1e-12)
		sw, st, stt, sy, sty = sw+w, st+w*t, stt+w*t*t, sy+w*y, sty+w*t*y
	}
	det := sw*stt - st*st
	if det <= 1e-9 {
		return 0, 0, false
	}
	slope = min(max((sw*sty-st*sy)/det, lo), hi)
	return (sy - slope*st) / sw, slope, true
}

// accPhase fits a line to a partial's phase over the frames from t0, about the
// nominal advance adv a frame and unwrapped, each frame weighted by its
// magnitude: the phase it predicts at frame 0, and its slope over the advance
func accPhase(z []complex64, t0 int, adv float64) (phase, slope float64) {
	var top float64
	for _, v := range z {
		top = math.Max(top, cmplx.Abs(complex128(v)))
	}
	if top <= 0 {
		return 0, 0
	}
	var sw, st, stt, sp, stp, prev float64
	for i, v := range z {
		zi := complex128(v)
		w, t := cmplx.Abs(zi)/top, float64(t0+i)
		p := cmplx.Phase(zi) - adv*t
		if i > 0 {
			d := p - prev
			p = prev + math.Atan2(math.Sin(d), math.Cos(d))
		}
		prev = p
		sw, st, stt, sp, stp = sw+w, st+w*t, stt+w*t*t, sp+w*p, stp+w*t*p
	}
	det := sw*stt - st*st
	if det <= 1e-9 {
		return 0, 0
	}
	slope = (sw*stp - st*sp) / det
	return (sp - slope*st) / sw, slope
}

// memStep is what the memory of the sound before a note's start does not
// predict of the sound after it, at each of its partials no other pitch's
// partial sits on: the step between the lines fitted either side of the
// attack, in the sound before, weighed by that sound; a ring that sounds on
// leaves no step, a strike one as large as its new sound, whatever its phase
func (n *accNote) memStep() float64 {
	P := n.partials()
	var num, den float64
	for h := range P {
		if n.memCov[h] >= accMemSpan/2 {
			continue
		}
		adv := 2 * math.Pi * float64(h+1) * n.f0 * RipHop / RipRate
		before := make([]complex64, accMemSpan)
		after := make([]complex64, accMemSpan)
		for k := range accMemSpan {
			before[k], after[k] = n.mem[k*P+h], n.mem[(accMemSpan+k)*P+h]
		}
		zb := accLine(before, -accMemGap-accMemSpan, adv, -0.5, 0.05)
		za := accLine(after, accMemGap+1, adv, -0.5, 0.5)
		ring := cmplx.Abs(zb)
		if ring <= 0 {
			continue
		}
		num += ring * math.Min(cmplx.Abs(za-zb)/ring, accStepCap)
		den += ring
	}
	if den <= 0 {
		return accStepCap
	}
	return num / den
}

// accFollow reads a note's partials through the cover a hit opens over it:
// from the memory's span before the gap before the hit, where a line through
// each partial's level predicts its ring, frame by frame until a span in which
// the hit's sound at them, the noise over theirs before it, is under the ring's.
// It reads that span a memory's span past where the memory reads at most.
type accFollow struct {
	n           *accNote
	cover, from int         // the hit's frame and the first frame read
	last        int         // past the last frame it may read
	z           []complex64 // the frames read × the note's partials
	nu          []float64   // the noise each reading holds, infinite where another pitch's partial sits on it
	level       []float64   // per partial, its ring's log level at the hit, NaN where it is not followed
	slope, base []float64   // and its slope a frame, and its noise before the hit
	phase, turn []float64   // and its ring's phase at the hit and its advance a frame
	clear       int         // the frames in a row the hit's sound has been under the ring's
	end         int         // the first frame of the span read past the cover; -1 where none was
	same, found bool        // past the cover: the sound is the ring's or less; it is the note's own, over its noise
	strike      bool        // n is a strike of a pitch sounding, else a note held into the cover
	done        bool
}

func newAccFollow(n *accNote, cover int) *accFollow {
	last := min(n.t1, cover+accMemGap+1+2*accMemSpan)
	return &accFollow{n: n, cover: cover, from: cover - accMemGap - accMemSpan, last: last, end: -1}
}

// step reads frame t of the spectrum s and moves the follow on by it
func (w *accFollow) step(t int, m *accMemory, s *stft, scale float64, active []*accNote) {
	P := w.n.partials()
	for h := range P {
		z, covered := m.partial(w.n, h, t, s, scale, active)
		nu := m.noise(s, scale)
		if covered {
			nu = math.Inf(1)
		}
		w.z, w.nu = append(w.z, complex64(z)), append(w.nu, nu)
	}
	if t < w.cover {
		return
	}
	if w.level == nil && !w.lines() {
		w.done = true
		return
	}
	k := t - w.from
	var hit, ring float64
	for h := range P {
		if !math.IsNaN(w.level[h]) {
			hit += math.Max(w.nu[k*P+h]-w.base[h], 0)
			ring += w.ring(h, t)
		}
	}
	if hit < ring {
		w.clear++
	} else {
		w.clear = 0
	}
	if w.clear == accMemSpan {
		w.read(t)
		w.done = true
	}
}

// ring is the power partial h's ring has at frame t, as its line predicts
func (w *accFollow) ring(h, t int) float64 {
	return math.Exp(2 * (w.level[h] + w.slope[h]*float64(t-w.cover)))
}

// rung is the sound partial h's ring has at frame t, as its lines predict
func (w *accFollow) rung(h, t int) complex128 {
	u := float64(t - w.cover)
	return cmplx.Rect(math.Exp(w.level[h]+w.slope[h]*u), w.phase[h]+w.turn[h]*u)
}

// lines fits each partial's ring over the memory's span before the gap before
// the hit, a ring rising no faster than a held note swells; a partial another
// pitch's sits on over half of it is not followed. False where none is, or the
// partials followed hold no sound of their own over their noise there.
func (w *accFollow) lines() bool {
	P := w.n.partials()
	w.level, w.slope, w.base = make([]float64, P), make([]float64, P), make([]float64, P)
	w.phase, w.turn = make([]float64, P), make([]float64, P)
	before := make([]complex64, accMemSpan)
	var own, noise float64
	followed := false
	for h := range P {
		w.level[h] = math.NaN()
		var nu, pow float64
		heard := 0
		for k := range accMemSpan {
			before[k] = w.z[k*P+h]
			if v := w.nu[k*P+h]; !math.IsInf(v, 1) {
				nu, pow, heard = nu+v, pow+accPower(before[k]), heard+1
			}
		}
		if heard < accMemSpan/2 {
			continue
		}
		level, slope, ok := accLevel(before, -accMemGap-accMemSpan, -0.5, math.Log(accSwell))
		if !ok {
			continue
		}
		adv := 2 * math.Pi * float64(h+1) * w.n.f0 * RipHop / RipRate
		phase, turn := accPhase(before, -accMemGap-accMemSpan, adv)
		w.level[h], w.slope[h], w.phase[h], w.turn[h] = level, slope, phase, adv+turn
		w.base[h], followed = nu/float64(heard), true
		own, noise = own+pow, noise+nu
	}
	return followed && own > 2*noise
}

// read reads the span past the cover that ends at frame t: whether the
// partials followed hold a sound of their own over their noise, and whether
// what they hold past the ring their lines predict, the noise taken out, is no
// more than the ring: a ring on its lines, or damped, holds less; a sound
// struck beside the ring or in its place, more
func (w *accFollow) read(t int) {
	P := w.n.partials()
	w.end = t - accMemSpan + 1
	var got, past, ring, noise float64
	for u := w.end; u <= t; u++ {
		k := u - w.from
		for h := range P {
			if math.IsNaN(w.level[h]) {
				continue
			}
			z := complex128(w.z[k*P+h])
			got, past = got+accPower(w.z[k*P+h]), past+cmplx.Abs(z-w.rung(h, u))*cmplx.Abs(z-w.rung(h, u))
			ring, noise = ring+w.ring(h, u), noise+w.nu[k*P+h]
		}
	}
	w.found = got > 2*noise
	w.same = !w.found || past-noise <= ring
}

// accPower is a reading's power
func accPower(z complex64) float64 {
	r, i := float64(real(z)), float64(imag(z))
	return r*r + i*i
}

// covered reports whether the hit's sound covered the note past frame t: the
// span read past the cover starts after it
func (w *accFollow) covered(t int) bool { return w.end > t }

// rang reports whether a strike's follow read it as the ring of its pitch,
// still sounding, past a cover that reached the memory's span after it: no
// note, whoever rules the strikes
func (w *accFollow) rang(sounding bool) bool {
	return w != nil && sounding && w.covered(w.n.start+accMemGap) && w.same
}

// accTerms finds, for each note, the harmonics of every note it overlaps in time
// that fall within its window's lobe of its own harmonics; a candidate sees no
// other candidate, as each is judged against the kept notes alone
func accTerms(notes []*accNote) {
	for i, n := range notes {
		n.terms, n.termAt = n.terms[:0], make([]int32, n.nh+1)
		for h := range n.nh {
			n.termAt[h] = int32(len(n.terms))
			n.terms = append(n.terms, accTerm{j: int32(i), k: uint8(h), c: 1})
			fh := float64(h+1) * n.f0
			for j, o := range notes {
				if o.t0 >= n.t1 {
					break
				}
				if j == i || o.t1 <= n.t0 || n.cand && o.cand {
					continue
				}
				lo, hi := max(int((fh-2*accBin)/o.f0), 1), min(int((fh+2*accBin)/o.f0)+1, o.nh)
				for k := lo; k <= hi; k++ {
					if c := accLobe((float64(k)*o.f0 - fh) / accBin); c > 0.01 {
						n.terms = append(n.terms, accTerm{j: int32(j), k: uint8(k - 1), c: float32(c)})
					}
				}
			}
		}
		n.termAt[n.nh] = int32(len(n.terms))
	}
}

// accFit is the model of the recording the notes make: a template a pitch, the
// share of each harmonic in a note's sound, and a floor a frame under them all
type accFit struct {
	notes []*accNote
	w     [accKeys][accHarmonics]float32
	b     []float32
	local []int // a note's frame index at the frame being fitted, -1 when not sounding
}

func newAccFit(notes []*accNote, frames int) *accFit {
	f := &accFit{notes: notes, b: make([]float32, frames), local: make([]int, len(notes))}
	for p := range f.w {
		var sum float32
		for h := range f.w[p] {
			f.w[p][h] = float32(math.Pow(float64(h+1), -0.7))
			sum += f.w[p][h]
		}
		for h := range f.w[p] {
			f.w[p][h] /= sum
		}
	}
	for t := range f.b {
		f.b[t] = 1e-4
	}
	for i := range f.local {
		f.local[i] = -1
	}
	return f
}

// predict is harmonic h of note i at the frame the local indices are set for:
// the floor, its own sound and the other sounding notes' harmonics under it,
// and apart what other notes of its own pitch add, the ring a restrike rises over
func (f *accFit) predict(i, h, t int) (p, own, ring float32) {
	n := f.notes[i]
	p = f.b[t] * n.floor[h]
	for _, tm := range n.terms[n.termAt[h]:n.termAt[h+1]] {
		u := f.local[tm.j]
		if u < 0 {
			continue
		}
		o := f.notes[tm.j]
		v := o.g[u] * f.w[o.midi][tm.k] * tm.c
		p += v
		switch {
		case int(tm.j) == i:
			own = v
		case o.midi == n.midi:
			ring += v
		}
	}
	return p, own, ring
}

// sweep fits the activations frame by frame, and the floor, by multiplicative
// updates of the Kullback-Leibler fit, a frozen note's activation held; the
// templates are updated after it unless held, from what the frames accumulated
func (f *accFit) sweep(frozen func(*accNote) bool, templates bool) {
	notes := f.notes
	var numW, denW [accKeys][accHarmonics]float64
	var active []int
	next := 0
	for t := range f.b {
		active = slices.DeleteFunc(active, func(i int) bool { return notes[i].t1 <= t })
		for next < len(notes) && notes[next].t0 <= t {
			active = append(active, next)
			next++
		}
		if len(active) == 0 {
			continue
		}
		for _, i := range active {
			f.local[i] = t - notes[i].t0
		}
		var acc *accTemplates
		if templates {
			acc = &accTemplates{&numW, &denW}
		}
		f.settle(t, active, -1, frozen, acc)
		for _, i := range active {
			f.local[i] = -1
		}
	}
	if templates {
		f.share(&numW, &denW)
	}
	// a note's activation may rise through its attack and only swell after; a
	// followed sound comes and goes in the cells it moved on to
	for _, n := range notes {
		if frozen != nil && frozen(n) || n.of != nil {
			continue
		}
		for u := n.start - n.t0 + accRise + 1; u < len(n.g); u++ {
			if u > 0 && n.g[u] > n.g[u-1]*accSwell {
				n.g[u] = n.g[u-1] * accSwell
			}
		}
	}
}

// accTemplates accumulates what a frame says of each template's harmonics
type accTemplates struct {
	num, den *[accKeys][accHarmonics]float64
}

// settle fits the activations of the notes active at frame t, their local
// indices set, and the floor there, over accInner multiplicative updates, a
// frozen note's held and note skip absent; the last update feeds the templates'
// accumulators when given
func (f *accFit) settle(t int, active []int, skip int, frozen func(*accNote) bool, acc *accTemplates) {
	notes := f.notes
	const eps = 1e-9
	num, den := make([]float32, len(notes)), make([]float32, len(notes))
	for it := range accInner {
		last := it == accInner-1
		for _, i := range active {
			num[i], den[i] = 0, 0
		}
		var numB, denB float32
		for _, i := range active {
			if i == skip {
				continue
			}
			n := notes[i]
			row := n.mag[f.local[i]*n.nh:][:n.nh]
			for h := range n.nh {
				p, _, _ := f.predict(i, h, t)
				r := row[h] / (p + eps)
				numB, denB = numB+r*n.floor[h], denB+n.floor[h]
				for _, tm := range n.terms[n.termAt[h]:n.termAt[h+1]] {
					u := f.local[tm.j]
					if u < 0 {
						continue
					}
					o := notes[tm.j]
					wk := f.w[o.midi][tm.k] * tm.c
					num[tm.j] += r * wk
					den[tm.j] += wk
					if last && acc != nil {
						acc.num[o.midi][tm.k] += float64(r * o.g[u] * tm.c)
						acc.den[o.midi][tm.k] += float64(o.g[u] * tm.c)
					}
				}
			}
		}
		for _, j := range active {
			if j == skip || frozen != nil && frozen(notes[j]) {
				continue
			}
			notes[j].g[f.local[j]] *= (num[j] + eps) / (den[j] + eps)
		}
		f.b[t] *= (numB + eps) / (denB + eps)
	}
}

// share applies the templates' update, each pitch's shared with its neighbours
// within two semitones at half their weight where its own notes are few, and
// renormalizes each to a unit sum with the activations scaled to match
func (f *accFit) share(numW, denW *[accKeys][accHarmonics]float64) {
	const eps = 1e-9
	var count [accKeys]float64
	for _, n := range f.notes {
		count[n.midi]++
	}
	var next [accKeys][accHarmonics]float32
	for p := range next {
		var sum float64
		for h := range next[p] {
			var acc, wt float64
			for d := -2; d <= 2; d++ {
				q := p + d
				if q < 0 || q >= accKeys || count[q] == 0 {
					continue
				}
				share := count[q]
				if d != 0 {
					share *= 0.5
				}
				acc += share * float64(f.w[q][h]) * (numW[q][h] + eps) / (denW[q][h] + eps)
				wt += share
			}
			if wt == 0 {
				next[p][h] = f.w[p][h]
			} else {
				next[p][h] = float32(acc / wt)
			}
			sum += float64(next[p][h])
		}
		for h := range next[p] {
			next[p][h] = float32(float64(next[p][h]) / (sum + eps))
		}
		if sum > 0 && count[p] > 0 {
			for _, n := range f.notes {
				if n.midi == p {
					for u := range n.g {
						n.g[u] *= float32(sum)
					}
				}
			}
		}
	}
	f.w = next
}

// accEvidence is what the fit says of one note over its onset: the share of its
// points that are its own sound, how much of its fundamental and of its odd
// harmonics the others leave unexplained, the rise of the sound measured at its
// harmonics over the frames before, its own level in dB, its share over every
// frame measured, the share of its harmonics the fit cannot see as its own,
// under the floor or another pitch's, and the step its memory reads at its
// free partials
type accEvidence struct {
	share, unF0, unOdd, rise, level, span, covered, step float64
}

// evidences is every note's evidence
func (f *accFit) evidences() []accEvidence {
	out := make([]accEvidence, len(f.notes))
	for i := range f.notes {
		out[i] = f.evidence(i)
	}
	return out
}

func (f *accFit) evidence(i int) accEvidence {
	n := f.notes[i]
	const eps = 1e-9
	var sumM, sumOwn, mF0, unF0, mOdd, unOdd, resOn, resPre, peak, spanM, spanOwn float64
	var hM, hNotes, hFloor [accHarmonics]float64 // each harmonic over the onset: measured, other pitches' notes, the floor
	for t := n.t0; t < n.t1; t++ {
		u := t - n.t0
		onset := t >= n.start-1 && t < n.start+accOnset
		if !onset && t >= n.start-2 && t < n.start+accOnset {
			continue
		}
		active := f.notesAt(t)
		for _, j := range active {
			f.local[j] = t - f.notes[j].t0
		}
		row := n.mag[u*n.nh:][:n.nh]
		var res float64
		for h := range n.nh {
			p, own, ring := f.predict(i, h, t)
			m, others := float64(row[h]), float64(p-own)
			un := math.Max(m-others, 0)
			res += m
			if t >= n.start {
				spanM, spanOwn = spanM+m, spanOwn+float64(own)
			}
			if !onset {
				continue
			}
			floor := float64(f.b[t] * n.floor[h])
			hM[h], hNotes[h], hFloor[h] = hM[h]+m, hNotes[h]+others-float64(ring)-floor, hFloor[h]+floor
			sumM, sumOwn = sumM+m, sumOwn+float64(own)
			peak = math.Max(peak, float64(own))
			if h == 0 {
				mF0, unF0 = mF0+m, unF0+un
			}
			if h%2 == 0 {
				mOdd, unOdd = mOdd+m, unOdd+un
			}
		}
		switch {
		case onset:
			resOn = math.Max(resOn, res)
		case t < n.start:
			resPre = math.Max(resPre, res)
		}
		for _, j := range active {
			f.local[j] = -1
		}
	}
	var covered float64 // the harmonics the fit cannot see as the note's: under the floor, or a third of them another pitch's
	for h := range n.nh {
		if hM[h] <= 2*hFloor[h] || hNotes[h] >= hM[h]/3 {
			covered++
		}
	}
	covered /= float64(n.nh)
	return accEvidence{
		share: sumOwn / (sumM + eps), unF0: unF0 / (mF0 + eps), unOdd: unOdd / (mOdd + eps),
		rise:  min(max(20*math.Log10((resOn+1e-7)/(resPre+1e-7)), -20), 60),
		level: 20 * math.Log10(peak+1e-7), span: spanOwn / (spanM + eps), covered: covered, step: n.step,
	}
}

// notesAt is the notes measured at frame t
func (f *accFit) notesAt(t int) []int {
	var out []int
	for j, o := range f.notes {
		if o.t0 > t {
			break
		}
		if o.t1 > t {
			out = append(out, j)
		}
	}
	return out
}

// accScore weighs a note's evidence with what the front end said of it into the
// odds that it is a note of the recording: a logistic fit on graded recordings, a
// piano in a room and through a phone, a keyboard and a distorted guitar
// rendered from the same piece. Reported notes and candidates are weighed apart.
type accScore struct {
	bias, share, unF0, unOdd, rise, strike, support, low, level, ringing, span, step float64
}

var (
	accReported  = accScore{-4.30, 1.60, 1.57, 1.22, 0.62, 0.12, 3.49, -0.13, 0.19, 1.04, 0.87, 0.98}
	accCandidate = accScore{-4.85, 0.21, -1.40, 2.46, 0.44, 0.33, 4.68, -0.33, 0.93, 0.95, 0.63, 0.33}
	// accBar and accCandBar are the odds a reported note keeps and a candidate
	// comes back at
	accBar, accCandBar = 0.35, 0.5
)

// accInput is a note's evidence beside what the front end heard of it
type accInput struct {
	accEvidence
	strike, support float64 // the strike head's sureness, the pitch head's salience over the register's reference
	low, ringing    bool    // the bass register; another note sounding in its pitch's cell at its start
}

func accLogit(p float64) float64 {
	p = min(max(p, 1e-4), 1-1e-4)
	return math.Log(p / (1 - p))
}

func accFlag(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (s accScore) odds(in accInput, ref float64) float64 {
	v := s.bias + s.share*math.Log(math.Max(in.share, 1e-3)) + s.unF0*in.unF0 + s.unOdd*in.unOdd + s.rise*in.rise/10 +
		s.strike*accLogit(in.strike) + s.support*min(in.support, 1.5) + s.low*accFlag(in.low) +
		s.level*min(max(in.level-ref, -60), 10)/10 + s.ringing*accFlag(in.ringing) + s.span*math.Log(math.Max(in.span, 1e-3)) +
		s.step*math.Log(math.Max(in.step, 0.05))
	return 1 / (1 + math.Exp(-v))
}

// The row a judge reads of a strike, RipRowSize values: the eleven terms the
// scores weigh (terms), then over the frames from accRowBefore before the
// strike's to accRowAfter after it, a frame at a time, the strike plane at
// accRowPitches from its pitch, the salience there over its register's reference,
// the release and velocity planes at its pitch, and the flux over its level.
const (
	RipRowVersion = 1
	RipRowSize    = accRowTerms + accRowFrames*(2*len(accRowPitches)+3)
	accRowTerms   = 11
	accRowBefore  = 4
	accRowAfter   = 8
	accRowFrames  = accRowBefore + accRowAfter + 1
	accRowFlux    = 95 // the percentile of the recording's flux a row reads it over
)

// accRowPitches are the semitones from a strike's pitch a row reads the strike
// and salience planes at: its own, then the partials and neighbours either side
var accRowPitches = [...]int{0, -24, -19, -12, -7, -5, -4, -3, -2, -1, 1, 2, 3, 4, 5, 7, 12, 19, 24}

// terms is what a score weighs of a note's input, scaled as odds scales it, in
// the order it holds them
func (in accInput) terms(ref float64) [accRowTerms]float64 {
	return [...]float64{math.Log(math.Max(in.share, 1e-3)), in.unF0, in.unOdd, in.rise / 10, accLogit(in.strike), min(in.support, 1.5),
		accFlag(in.low), min(max(in.level-ref, -60), 10) / 10, accFlag(in.ringing), math.Log(math.Max(in.span, 1e-3)),
		math.Log(math.Max(in.step, 0.05))}
}

// row appends to row the row of note n, struck in its pitch's cell where it
// starts: in its input, ref the level its own is read against, refs the
// registers' reference loudness, flux the recording's flux level. A cell
// outside the frames or the pitches, or of a plane the front end lacks, is 0.
func (f *RipFrames) row(row []float32, n *accNote, in accInput, ref float64, refs [2]float64, flux float64) []float32 {
	for _, v := range in.terms(ref) {
		row = append(row, float32(v))
	}
	T, at := f.frames(), f.head
	reg := refs[1]
	if in.low {
		reg = refs[0]
	}
	from, to := n.start-accRowBefore, n.start+accRowAfter
	for t := from; t <= to; t++ {
		for _, d := range accRowPitches {
			row = append(row, at(f.Strike, t, n.midi+d))
		}
	}
	for t := from; t <= to; t++ {
		for _, d := range accRowPitches {
			if reg > 0 {
				row = append(row, float32(float64(at(f.Salience, t, n.midi+d))/reg))
			} else {
				row = append(row, 0)
			}
		}
	}
	for _, h := range [...][]float32{f.Release, f.Velocity} {
		for t := from; t <= to; t++ {
			row = append(row, at(h, t, n.midi))
		}
	}
	for t := from; t <= to; t++ {
		if flux > 0 && t >= 0 && t < T {
			row = append(row, float32(f.Flux[t]/flux))
		} else {
			row = append(row, 0)
		}
	}
	return row
}

// fluxLevel is the level a row reads the flux over, its accRowFlux'th percentile
// over the recording: a live rip's frames carry it over what was heard
func (f *RipFrames) fluxLevel() float64 {
	if f.refs != nil || f.frames() == 0 {
		return f.fluxRef
	}
	flux := slices.Clone(f.Flux)
	slices.Sort(flux)
	return flux[len(flux)*accRowFlux/100]
}

// accAsk is what a rip asks of the accounting beside its notes: a judge to
// rule in the installed scores' place, every strike judged listed, and each
// one's row with it
type accAsk struct {
	judge         *RipJudge
	strikes, rows bool
}

// accStrike is how sure a strike is for a judge to be asked of it, and
// accJudgeBar the odds its note stays or comes back at
const accStrike, accJudgeBar = 0.5, 0.5

// account holds the registers' notes to the recording x: two notes of one pitch
// at one start are one; the notes are fitted together and one whose sound the
// others account for goes; then every strike over the bar the decoder dropped is
// judged against the notes kept, and comes back where its sound is its own. A
// judge rules both in the scores' place, over every strike surer than accStrike.
// A drum's hit or a burst of no pitch covers the notes sounding under it, which
// are read again past it (accFollow).
func (f *RipFrames) account(x []float64, p RipParams, ask accAsk, hits [InstrClap][]ripHit, bass, melody []ripNote) ([]ripNote, []ripNote, []RipStrike) {
	if f.Strike == nil {
		return bass, melody, nil
	}
	judge, rows := ask.judge, ask.judge != nil || ask.strikes && ask.rows
	refs := f.accRefs()
	notes := accNotes(accDedup(slices.Concat(bass, melody)), false, f.Tuning, f.frames())
	lay := func(every bool) []*accNote {
		return accNotes(f.accCandidates(p, notes, refs, every), true, f.Tuning, f.frames())
	}
	// the installed scores weigh the candidates over the decoder's bars; a judge
	// rules every strike, which the read lists whoever rules
	var cands, every []*accNote
	if judge == nil {
		cands = lay(false)
	}
	if judge != nil || ask.strikes {
		every = lay(true)
	}
	all := slices.Concat(notes, cands)
	if judge != nil {
		cands, all = every, slices.Concat(notes, every)
	} else if rows {
		all = append(all, every...)
	}
	follows := accFollowing(f.covers(hits, p), notes, all)
	struck := map[*accNote]*accFollow{}
	for _, w := range follows {
		if w.strike {
			struck[w.n] = w
		}
	}
	accMeasure(x, all, follows)
	accTerms(notes)
	fit := newAccFit(notes, f.frames())
	for range accSweeps {
		fit.sweep(nil, true)
	}
	ev := fit.evidences()
	var judged []accEvidence
	for i, n := range notes {
		if n.of == nil {
			judged = append(judged, ev[i])
		}
	}
	ref := accRef(judged)
	var flux float64
	if rows {
		flux = f.fluxLevel()
	}
	var scratch []float32
	// row is a strike's row, one of its own where the read keeps the rows
	row := func(n *accNote, in accInput) []float32 {
		if scratch = f.row(scratch[:0], n, in, ref, refs, flux); ask.strikes && ask.rows {
			return slices.Clone(scratch)
		}
		return scratch
	}
	var strikes []RipStrike
	list := func(st RipStrike) {
		if !ask.rows {
			st.Row = nil
		}
		if ask.strikes {
			strikes = append(strikes, st)
		}
	}
	var kept, dropped []*accNote
	for i, n := range notes {
		if n.of != nil {
			continue
		}
		// a held note whose harmonics all sit under louder pitches' is one the fit
		// cannot see, a soft line under a chord: it stays on the heads' word
		st := RipStrike{Frame: n.start, MIDI: n.midi, Reported: true, Held: ev[i].covered > accCovered && n.end-n.start >= accHeld}
		if st.Kept = st.Held; !st.Held || ask.strikes {
			in := f.accInput(n, ev[i], notes, refs)
			if rows {
				st.Row = row(n, in)
			}
			if judge != nil {
				st.Odds = judge.odds(judgeReported, st.Row)
				st.Kept = st.Held || st.Odds >= accJudgeBar
			} else {
				st.Odds = accReported.odds(in, ref)
				st.Kept = st.Held || st.Odds >= accBar
			}
		}
		if struck[n].rang(accRinging(n, notes)) {
			st.Kept = false
		}
		if st.Kept {
			kept = append(kept, n)
		} else {
			dropped = append(dropped, n)
		}
		if n.whole != nil {
			st.MIDI = n.whole.midi
		}
		list(st)
	}
	// a kept sound's later cells explain what sounds over them, and are no notes
	for _, n := range notes {
		if n.of != nil && slices.Contains(kept, n.of) {
			kept = append(kept, n)
		}
	}
	accRingOn(kept, dropped)
	accLost(follows, kept, false)
	reported, floor := kept, fit.b
	if judge == nil && rows {
		floor = slices.Clone(fit.b) // as it is before the candidates' fit moves it
	}
	var weighed []RipStrike // the candidates the installed scores weighed
	// one with no strike of its pitch listed near it, under accStrike, is listed
	// itself, fitted from its activation before the candidates' fit
	var alone []*accNote
	var aloneG [][]float32
	gap := int(p.StrikeGap / f.Hop)
	for _, n := range cands {
		under := float64(f.Strike[f.cell(n.start, n.midi)]) < accStrike
		if ask.strikes && under && !slices.ContainsFunc(every, func(e *accNote) bool { return e.midi == n.midi && max(e.start-n.start, n.start-e.start) < gap }) {
			alone, aloneG = append(alone, n), append(aloneG, slices.Clone(n.g))
		}
	}
	if len(cands) > 0 {
		all, ev := fit.against(reported, cands, fit.b)
		for i, n := range all {
			switch st := (RipStrike{Frame: n.start, MIDI: n.midi}); {
			case !n.cand:
			case judge != nil:
				// its pitch rings where a kept note of it sounds, never another candidate
				in := f.accInput(n, ev[i], reported, refs)
				st.Row = row(n, in)
				st.Odds = judge.odds(judgeDropped, st.Row)
				if st.Kept = st.Odds >= accJudgeBar && !struck[n].rang(in.ringing) && f.accRuns(n, p, refs); st.Kept {
					kept = append(kept, n)
				}
				list(st)
			default:
				// a strike on a pitch still sounding is the decoder's StrikeAgain to judge: the
				// fit cannot tell a held note's swell from a new strike, and one admitted cuts it
				in := f.accInput(n, ev[i], all, refs)
				if !in.ringing || ask.strikes {
					st.Odds = accCandidate.odds(in, ref)
				}
				if st.Kept = !in.ringing && st.Odds >= accCandBar; st.Kept {
					kept = append(kept, n)
				}
				if ask.strikes {
					weighed = append(weighed, st)
				}
			}
		}
	}
	accLost(follows, reported, true)
	if judge != nil {
		// a strike that came back on a pitch still sounding ends the kept note before
		// it, but for a followed sound, whose cells are not the accounting's to part
		for _, n := range kept[len(reported):] {
			for _, k := range reported {
				if k.midi == n.midi && k.of == nil && k.whole == nil && k.start < n.start && k.end > n.start {
					k.end = n.start
				}
			}
		}
	} else if ask.strikes {
		// every strike is listed as a judge would be asked of it, measured against
		// the same kept notes, with what the installed scores made of the candidate
		// of its pitch nearest it within StrikeGap
		for i, n := range alone {
			copy(n.g, aloneG[i])
		}
		var ev []accEvidence
		listed, at := slices.Concat(every, alone), len(strikes)
		all := listed
		if rows && len(listed) > 0 {
			all, ev = fit.against(reported, listed, floor)
		}
		for i, n := range all {
			if st := (RipStrike{Frame: n.start, MIDI: n.midi}); n.cand {
				if rows {
					st.Row = row(n, f.accInput(n, ev[i], reported, refs))
				}
				list(st)
			}
		}
		for _, w := range weighed {
			best, off := -1, gap
			for i, st := range strikes[at:] {
				if d := max(st.Frame-w.Frame, w.Frame-st.Frame); st.MIDI == w.MIDI && d < off {
					best, off = at+i, d
				}
			}
			if best >= 0 && (w.Kept || !strikes[best].Kept) {
				strikes[best].Odds, strikes[best].Kept = w.Odds, w.Kept
			}
		}
	}
	bass, melody = bass[:0], melody[:0]
	for _, n := range kept {
		if n.of != nil {
			continue
		}
		out := n.ripNote
		if n.whole != nil {
			out = *n.whole
		}
		if n.midi < RipBassTop {
			bass = append(bass, out)
		} else {
			melody = append(melody, out)
		}
	}
	byStart := func(a, b ripNote) int { return cmp.Or(a.start-b.start, a.midi-b.midi) }
	slices.SortFunc(bass, byStart)
	slices.SortFunc(melody, byStart)
	slices.SortStableFunc(strikes, func(a, b RipStrike) int { return cmp.Or(a.Frame-b.Frame, a.MIDI-b.MIDI) })
	return bass, melody, strikes
}

// accRuns makes a strike a judge brings back the note the decoder reads from a
// strike there, to its end (register.until), and reports whether it lasts past
// MinNote: a strike whose pitch sounds no longer is no note
func (f *RipFrames) accRuns(n *accNote, p RipParams, refs [2]float64) bool {
	lo, hi, ref := RipBassTop, f.Pitches().Max, refs[1]
	if n.midi < RipBassTop {
		lo, hi, ref = f.Pitches().Min, RipBassTop, refs[0]
	}
	r := register{f: f, lo: lo, states: hi - lo, reach: hi - lo, ref: ref}
	end := r.until(n.start, n.midi-lo, p)
	if end-n.start <= max(int(p.MinNote/f.Hop), 1) {
		return false
	}
	n.ripNote = r.note(n.start, end, n.midi-lo)
	return true
}

// against fits the candidates against the notes kept, whose activations hold,
// on the fit's templates and the floor b, which it moves, and returns them
// together in the order fitted and each one's evidence
func (f *accFit) against(kept, cands []*accNote, b []float32) ([]*accNote, []accEvidence) {
	all := slices.Concat(kept, cands)
	slices.SortFunc(all, byFrame)
	accTerms(all)
	fit := &accFit{notes: all, w: f.w, b: b, local: make([]int, len(all))}
	for i := range fit.local {
		fit.local[i] = -1
	}
	frozen := func(n *accNote) bool { return !n.cand }
	for range accSweeps - 2 {
		fit.sweep(frozen, false)
	}
	return all, fit.evidences()
}

// byFrame orders notes by their first measured frame, as the fits sweep them
func byFrame(a, b *accNote) int { return cmp.Or(a.t0-b.t0, a.midi-b.midi) }

// accRefs is each register's reference loudness, the bass's then the melody's
func (f *RipFrames) accRefs() [2]float64 {
	var refs [2]float64
	if r, ok := f.register(f.Pitches().Min, RipBassTop); ok {
		refs[0] = r.ref
	}
	if r, ok := f.register(RipBassTop, f.Pitches().Max); ok {
		refs[1] = r.ref
	}
	return refs
}

// covers are the frames a hit or a burst of no pitch covers the notes sounding
// at, in time: each drum's hits and the struck head's peaks over Struck, two
// within accDup of each other one
func (f *RipFrames) covers(hits [InstrClap][]ripHit, p RipParams) []int {
	var at []int
	for _, hs := range hits {
		for _, h := range hs {
			at = append(at, h.frame)
		}
	}
	if f.Struck != nil {
		for _, h := range pickHits(f.Struck, max(int(p.OnsetGap/f.Hop), 1), RipParams{OnsetMin: p.Struck}, f.Hop, 1) {
			at = append(at, h.frame)
		}
	}
	slices.Sort(at)
	out := at[:0]
	for _, t := range at {
		if len(out) == 0 || t-out[len(out)-1] > accDup {
			out = append(out, t)
		}
	}
	return out
}

// accFollowing is what the covers ask to be read past them: each strike of a
// pitch a reported note sounds at, through the latest cover opened within the
// memory's reach before it to accDup after it; and each reported note held into
// a cover a span past its memory, where no strike of its pitch is read there.
// A sound followed across cells has no one pitch to read, and is not followed.
func accFollowing(covers []int, notes, all []*accNote) []*accFollow {
	var out []*accFollow
	one := func(n *accNote) bool { return n.of == nil && n.whole == nil }
	for _, n := range all {
		if !one(n) || !accRinging(n, notes) {
			continue
		}
		i := sort.SearchInts(covers, n.start+accDup+1) - 1
		if i < 0 || covers[i] < n.start-accMemGap-accMemSpan || covers[i]-accMemGap-accMemSpan < 0 {
			continue
		}
		w := newAccFollow(n, covers[i])
		w.strike = true
		out = append(out, w)
	}
	struck := slices.Clone(out)
	for _, k := range notes {
		if !one(k) {
			continue
		}
		for _, c := range covers[sort.SearchInts(covers, k.start+accMemGap+accMemSpan):] {
			if c >= k.end {
				break
			}
			if !slices.ContainsFunc(struck, func(w *accFollow) bool { return w.n.midi == k.midi && w.cover == c }) {
				out = append(out, newAccFollow(k, c))
			}
		}
	}
	return out
}

// accLost ends a kept note held into a cover where it is not found past the
// cover, the strike of a pitch still sounding read there too, where the cover
// began: the earliest frame it is not accounted for. It lengthens no note.
// cands says whether the strikes followed are the candidates or the reported.
func accLost(follows []*accFollow, kept []*accNote, cands bool) {
	for _, w := range follows {
		if w.end < 0 || !w.covered(w.cover) || w.found || w.strike && w.n.cand != cands || !w.strike && cands {
			continue
		}
		for _, k := range kept {
			if k.of != nil || k.whole != nil || k.midi != w.n.midi {
				continue
			}
			if w.strike && k != w.n && k.start < w.n.start-accDup && k.end >= w.n.start-accDup || !w.strike && k == w.n {
				k.end = min(k.end, max(w.cover, k.start+1))
			}
		}
	}
}

// accRinging reports whether another note of n's pitch sounds where n starts,
// or another's glide passes through its pitch's cell there
func accRinging(n *accNote, notes []*accNote) bool {
	for _, o := range notes {
		if o == n {
			continue
		}
		if o.midi == n.midi && o.start < n.start-accDup && o.end > n.start-accDup {
			return true
		}
		for _, v := range o.cells {
			if len(o.cells) > 1 && v.midi == n.midi && v.start-accDup <= n.start && n.start < v.end {
				return true
			}
		}
	}
	return false
}

// accRingOn lets a kept note sound on through a dropped note of its pitch that
// started where it ended: the decoder cuts a note at every strike of its pitch,
// and a strike its ring explains is no new note but the same one still sounding
func accRingOn(kept, dropped []*accNote) {
	for _, d := range dropped {
		for _, k := range kept {
			if k.midi == d.midi && k.start < d.start && k.end >= d.start-accDup && k.end < d.end {
				k.end = d.end
			}
		}
	}
}

// accDedup merges two notes of one pitch starting within accDup frames of each
// other while the first sounds, as the strike and the bass line's own path can
// both report one note, keeping the earlier start and the later end
func accDedup(notes []ripNote) []ripNote {
	slices.SortFunc(notes, func(a, b ripNote) int { return cmp.Or(a.midi-b.midi, a.start-b.start) })
	out := notes[:0]
	for _, n := range notes {
		if k := len(out) - 1; k >= 0 && out[k].midi == n.midi && n.start-out[k].start <= accDup && out[k].end > n.start {
			out[k].end = max(out[k].end, n.end)
			out[k].vel = max(out[k].vel, n.vel)
			continue
		}
		out = append(out, n)
	}
	return out
}

// accRef is the level the notes' own levels are read against, the ninetieth
// percentile of the reported notes'
func accRef(ev []accEvidence) float64 {
	levels := make([]float64, 0, len(ev))
	for _, e := range ev {
		levels = append(levels, e.level)
	}
	if len(levels) == 0 {
		return 0
	}
	sort.Float64s(levels)
	return levels[len(levels)*9/10]
}

// accInput reads what the heads said of a note beside its evidence
func (f *RipFrames) accInput(n *accNote, ev accEvidence, notes []*accNote, refs [2]float64) accInput {
	in := accInput{accEvidence: ev, low: n.midi < RipBassTop}
	at := func(h []float32, t, midi int) float64 {
		if h == nil || t < 0 || t >= f.frames() {
			return 0
		}
		return float64(h[f.cell(t, midi)])
	}
	for t := n.start - 2; t <= n.start+2; t++ {
		in.strike = math.Max(in.strike, at(f.Strike, t, n.midi))
	}
	ref := refs[1]
	if in.low {
		ref = refs[0]
	}
	if ref > 0 {
		for t := n.start; t < n.start+6; t++ {
			in.support = math.Max(in.support, at(f.Salience, t, n.midi)/ref)
		}
	}
	in.ringing = accRinging(n, notes)
	return in
}

// accCandidates is every strike over the bar that starts no note, read as the
// decoder reads one, its pitch sounding over Voicing of its register's reference
// until another strike, outside StrikeGap of a reported note of its pitch. With
// every the bar is accStrike in both registers, the strongest within StrikeGap
// stands, and a strike in a cell a followed sound moved on to is none.
func (f *RipFrames) accCandidates(p RipParams, reported []*accNote, refs [2]float64, every bool) []ripNote {
	T, gap := f.frames(), int(p.StrikeGap/f.Hop)
	at := func(h []float32, t, midi int) float32 {
		if t < 0 || t >= T {
			return 0
		}
		return h[f.cell(t, midi)]
	}
	var out []ripNote
	rg := f.Pitches()
	for reg, lo, hi := 0, rg.Min, RipBassTop; lo < rg.Max; reg, lo, hi = reg+1, hi, rg.Max {
		r := register{f: f, lo: lo, states: hi - lo, reach: hi - lo, ref: refs[reg]}
		if r.ref <= 0 {
			continue
		}
		bar := p.Strike
		switch {
		case every:
			bar = accStrike
		case reg == 0:
			bar = p.StrikeLow
		}
		for s := range r.states {
			midi := lo + s
			peak := func(t int) bool {
				v := at(f.Strike, t, midi)
				return float64(v) >= bar && v >= at(f.Strike, t-1, midi) && v > at(f.Strike, t+1, midi)
			}
			var starts, stand []int
			var passed []*accNote
			for _, k := range reported {
				if k.midi == midi {
					starts = append(starts, k.start)
					if every && k.of != nil {
						passed = append(passed, k)
					}
				}
			}
			last := -gap
			for t := 0; t < T; t++ {
				if !peak(t) || !every && t-last < gap {
					continue
				}
				last = t
				stand = append(stand, t)
			}
			if every {
				peaks := stand
				slices.SortStableFunc(peaks, func(a, b int) int { return cmp.Compare(at(f.Strike, b, midi), at(f.Strike, a, midi)) })
				stand = nil
				for _, t := range peaks {
					if !slices.ContainsFunc(stand, func(u int) bool { return u-gap < t && t < u+gap }) {
						stand = append(stand, t)
					}
				}
				slices.Sort(stand)
			}
			for _, t := range stand {
				if slices.ContainsFunc(starts, func(a int) bool { return a-gap < t && t < a+gap }) ||
					slices.ContainsFunc(passed, func(k *accNote) bool { return k.start-accDup <= t && t < k.end }) {
					continue
				}
				end := t + 1
				for end < T && r.sal(end, s) >= p.Voicing*r.ref && !peak(end) {
					end++
				}
				out = append(out, r.note(t, min(max(end, t+5), T), s))
			}
		}
	}
	return out
}
