package audio

import (
	"cmp"
	"math"
	"math/cmplx"
	"slices"
)

// The slowing, in frames of 44.1 kHz. A strike is played once and at its own
// speed, from strikeLead before it until a window past its attack holds nothing of
// it; what lies between two strikes is what is drawn out.
const (
	strikeLead   = 132   // 3 ms before a strike's rise, over which it is faded in
	strikeAttack = 660   // 15 ms, a strike's rise and the burst after it
	strikeGap    = 1984  // 45 ms: a strike nearer the last one is played along with it
	strikeSettle = 11025 // a quarter second: how far from a strike the slowed sound is back on the clock
	stretchMost  = 4096  // the widest window, and the narrowest a pair of close strikes leaves
	stretchLeast = 512
)

// stretcher plays a sound at speed, under one, with its pitch kept: a phase vocoder
// between the strikes, each peak of a window turned as far as the sound itself
// turns in a hop, and the strikes as they were recorded, on the clock's time.
type stretcher struct {
	read   func(at int, left, right []float64) // fills both ears with the sound's frames from at
	speed  float64
	find   strikes
	to     int // the next frame out, counted at speed from the sound's start
	seg    stretchSpan
	have   bool // seg holds to
	n, hop int  // the window and the hop of the segment in hand
	next   int  // where the next window's middle falls, in frames out
	sum    [2][]float64
	sum0   int // the frame out sum begins at
	was    [2][]float64
	re, im []float64
	pr, pi []float64
	r2, i2 []float64
	mag    []float64
	peaks  []int
	noisy  []float64 // each bin's share of noise, as heard with the window's middle at heard
	heard  int
	draws  uint64
	win    map[int][]float64
}

// stretchSpan is the sound from one strike to the next. It plays as recorded from
// frame a, at frame out from, up to frame b, at frame out mid; then it is drawn
// out until to, where the next strike's own span begins.
type stretchSpan struct {
	a, b          int
	from, mid, to int
	strike, after int // the strike it begins with and the next, none where negative or noStrike
	clean         int // the first frame past the strike's attack
}

const noStrike = math.MaxInt / 4

// newStretcher plays read from frame at on, slowed to speed
func newStretcher(read func(at int, left, right []float64), at float64, speed float64) *stretcher {
	s := &stretcher{read: read, speed: speed, win: map[int][]float64{}}
	s.find.read = read
	s.to = int(math.Round(at / speed))
	return s
}

// out is the frame out a frame of the sound falls on
func (s *stretcher) out(at int) int { return int(math.Round(float64(at) / s.speed)) }

// fill writes the next frames out
func (s *stretcher) fill(left, right []float64) {
	for len(left) > 0 {
		if !s.have {
			s.begin()
		}
		n := min(len(left), stretchMost, s.seg.to-s.to)
		s.span(left[:n], right[:n])
		s.to += n
		left, right = left[n:], right[n:]
		if s.to >= s.seg.to {
			s.enter(s.find.after(s.seg.strike))
		}
	}
}

// begin finds the span the first frame out lies in, and plays from there: near a
// strike as it was recorded, past it from the sound as it stands
func (s *stretcher) begin() {
	at := int(math.Round(float64(s.to) * s.speed))
	if last := s.find.before(at + strikeLead); last >= 0 {
		s.lay(last-strikeLead, last, last)
	} else {
		s.lay(at, at, -noStrike)
	}
	if g := &s.seg; s.to > g.mid {
		g.b, g.mid = int(math.Round(s.middle(s.to))), s.to
		g.a = g.b - (g.mid - g.from)
	}
	s.restart()
	s.have = true
}

// enter begins the span of a strike
func (s *stretcher) enter(strike int) {
	s.lay(strike-strikeLead, strike, strike)
	s.restart()
}

// lay sets the span that begins at frame a with a strike, or with none
func (s *stretcher) lay(a, at, strike int) {
	g := stretchSpan{a: a, from: s.out(at) - (at - a), strike: strike, clean: a, after: s.find.after(strike), to: noStrike}
	if strike >= 0 {
		g.clean = s.find.end(strike) + strikeAttack
	} else {
		g.after = s.find.after(at)
	}
	s.n = stretchMost
	if g.after < noStrike {
		g.to = s.out(g.after) - strikeLead
		for s.n > stretchLeast && g.after-strikeLead-g.clean < s.n+s.n/2 {
			s.n /= 2
		}
	}
	s.hop = s.n / 4
	g.b = g.a
	if strike >= 0 {
		g.b = g.clean + s.n/2
	}
	if g.after < noStrike { // no window drawn out reaches the next
		g.b = min(g.b, g.after-strikeLead-s.n/2)
	}
	g.mid = g.from + g.b - g.a
	s.seg = g
}

// middle is the frame of the sound at the middle of the window out frame t lies
// under: on the clock, but near a strike, whose attack no window drawn out holds
func (s *stretcher) middle(t int) float64 {
	g := &s.seg
	line := float64(t) * s.speed
	if g.after == noStrike {
		// the next strike is looked for as the sound is played
		if g.after = s.find.after(max(g.strike, int(line))); g.after < noStrike {
			g.to = s.out(g.after) - strikeLead
		}
	}
	x0, y0 := float64(g.mid), float64(g.b)
	settle := float64(strikeSettle)
	near := func(x1, y1, x float64) float64 {
		if x1 <= x0 {
			return y1
		}
		return y0 + (y1-y0)*(x-x0)/(x1-x0)
	}
	last := float64(g.after - strikeLead - s.n/2)
	start := y0
	if g.strike >= 0 {
		start = float64(g.strike)
	}
	switch end := float64(g.after); {
	case g.after < noStrike && end-start < 2*settle: // a short span in one line
		return min(near(float64(g.to), last, float64(t)), last)
	case line < start+settle:
		return near((start+settle)/s.speed, start+settle, float64(t))
	case g.after < noStrike && line > end-settle:
		x0, y0 = (end-settle)/s.speed, end-settle
		return min(near(float64(g.to), last, float64(t)), last)
	}
	return line
}

// restart begins the windows of the span in hand: those before its middle hold the
// sound as recorded, so they are laid as it is, and the first turned one goes on
// from them
func (s *stretcher) restart() {
	g := &s.seg
	w := s.window()
	s.sum0 = g.mid
	for ear := range s.sum {
		s.sum[ear] = append(s.sum[ear][:0], make([]float64, s.n)...)
	}
	in := [2][]float64{make([]float64, s.n), make([]float64, s.n)}
	for k := 1; k*s.hop < s.n/2; k++ {
		s.read(g.b-k*s.hop-s.n/2, in[0], in[1])
		for ear := range s.sum {
			for i := k*s.hop + s.n/2; i < s.n; i++ {
				s.sum[ear][i-k*s.hop-s.n/2] += in[ear][i] * w[i] * w[i] / 1.5
			}
		}
	}
	s.spectrum(float64(g.b - s.hop))
	s.was = [2][]float64{append(s.was[0][:0], s.re...), append(s.was[1][:0], s.im...)}
	s.next, s.heard = g.mid, -noStrike
}

// span writes the frames out from to on, all of the span in hand
func (s *stretcher) span(left, right []float64) {
	g := &s.seg
	done := 0
	if s.to < g.mid {
		done = min(len(left), g.mid-s.to)
		s.read(g.a+s.to-g.from, left[:done], right[:done])
	}
	for done < len(left) {
		t := s.to + done
		for s.next-s.n/2 <= t { // every window over t
			s.turn()
		}
		n := min(len(left)-done, s.next-s.n/2-t)
		copy(left[done:done+n], s.sum[0][t-s.sum0:])
		copy(right[done:done+n], s.sum[1][t-s.sum0:])
		done += n
	}
	// the strike's own span fades in over what is drawn out before it
	if g.after < noStrike {
		var in [2][strikeLead]float64
		s.read(g.after-2*strikeLead, in[0][:], in[1][:])
		for i := max(0, g.to-strikeLead-s.to); i < len(left); i++ {
			k := s.to + i - (g.to - strikeLead)
			up := math.Sin(math.Pi / 2 * (float64(k) + 0.5) / strikeLead)
			down := math.Sqrt(1 - up*up)
			left[i] = left[i]*down + in[0][k]*up
			right[i] = right[i]*down + in[1][k]*up
		}
	}
}

func (s *stretcher) window() []float64 {
	w := s.win[s.n]
	if w == nil {
		w = make([]float64, s.n)
		for i := range w {
			w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(s.n))
		}
		s.win[s.n] = w
	}
	return w
}

// spectrum transforms the window whose middle is frame at, one ear in the real
// part and the other in the imaginary, into re and im
func (s *stretcher) spectrum(at float64) {
	n := s.n
	s.re, s.im = grown(s.re, n), grown(s.im, n)
	s.read(int(math.Round(at))-n/2, s.re, s.im)
	for i, w := range s.window() {
		s.re[i] *= w
		s.im[i] *= w
	}
	fft(s.re, s.im)
}

// peak finds the bins of the spectrum in hand no neighbor is over
func (s *stretcher) peak() {
	n, half := s.n, s.n/2
	s.mag = grown(s.mag, half+1)
	for k := range s.mag {
		j := (n - k) % n
		s.mag[k] = s.re[k]*s.re[k] + s.im[k]*s.im[k] + s.re[j]*s.re[j] + s.im[j]*s.im[j]
	}
	s.peaks = s.peaks[:0]
	for k := range s.mag {
		if v := s.mag[k]; v > 0 && (k < 1 || v >= s.mag[k-1]) && (k < 2 || v >= s.mag[k-2]) && (k+1 > half || v > s.mag[k+1]) && (k+2 > half || v > s.mag[k+2]) {
			s.peaks = append(s.peaks, k)
		}
	}
}

// reach is the last bin but one of peak i's own, up to the least between it and
// the next
func (s *stretcher) reach(i int) int {
	if i+1 == len(s.peaks) {
		return s.n/2 + 1
	}
	hi := s.peaks[i] + 1
	for k := hi; k < s.peaks[i+1]; k++ {
		if s.mag[k] < s.mag[hi] {
			hi = k
		}
	}
	return hi
}

// hiss tells noise from tone in the sound about frame at, where a window and those
// a hop and two before it hold no strike's attack: a tone's peak turns on in the
// last hop as it did in the one before, noise's does not. A bin's share is its
// peak's and that of the seven to either side, by their level.
func (s *stretcher) hiss(at int) {
	if d := at - s.heard; d < s.hop/4 && d > -s.hop/4 {
		return
	}
	s.heard = at
	n, half := s.n, s.n/2
	s.spectrum(float64(at - 2*s.hop))
	s.r2, s.i2 = append(s.r2[:0], s.re...), append(s.i2[:0], s.im...)
	s.spectrum(float64(at - s.hop))
	s.pr, s.pi = append(s.pr[:0], s.re...), append(s.pi[:0], s.im...)
	s.spectrum(float64(at))
	s.peak()
	off, level := make([]float64, len(s.peaks)+1), make([]float64, len(s.peaks)+1)
	for i, p := range s.peaks {
		one := func(k int) (d, m float64) {
			x0, x1, x2 := complex(s.re[k], s.im[k]), complex(s.pr[k], s.pi[k]), complex(s.r2[k], s.i2[k])
			m0, m1, m2 := cmplx.Abs(x0), cmplx.Abs(x1), cmplx.Abs(x2)
			if m1 == 0 || m2 == 0 {
				return m0, m0
			}
			told := x1 * x1 * cmplx.Conj(x2) / complex(m1*m2, 0)
			return cmplx.Abs(x0-told) * m0 / (m0 + m1), m0
		}
		d, m := one(p)
		if p > 0 && p < half {
			e, l := one(n - p)
			d, m = d+e, m+l
		}
		off[i+1], level[i+1] = off[i]+d, level[i]+m
	}
	s.noisy = grown(s.noisy, half+1)
	clear(s.noisy)
	const about, tone, noise = 7, 0.18, 0.32
	lo := 0
	for i := range s.peaks {
		a, b := max(i-about, 0), min(i+about+1, len(s.peaks))
		hi := s.reach(i)
		if l := level[b] - level[a]; l > 0 {
			share := min(max(((off[b]-off[a])/l-tone)/(noise-tone), 0), 1)
			for k := lo; k < hi; k++ {
				s.noisy[k] = share
			}
		}
		lo = hi
	}
}

// chance is the next of a stream of numbers from -1 to 1
func (s *stretcher) chance() float64 {
	s.draws = s.draws*6364136223846793005 + 1442695040888963407
	return float64(int32(s.draws>>32)) / (1 << 31)
}

// turn lays the next window: the spectrum where the sound now stands, each peak
// with the bins about it turned on from the last window laid by what the sound
// itself turns there in a hop, both ears alike, so neither's place moves. Noise is
// turned by chance, or it would ring as tones for as long as it is drawn out.
func (s *stretcher) turn() {
	n, half := s.n, s.n/2
	at := int(math.Round(s.middle(s.next)))
	s.hiss(max(min(max(at, s.seg.clean+n), s.seg.after-strikeLead-half), s.seg.clean))
	s.spectrum(float64(at - s.hop))
	s.pr, s.pi = append(s.pr[:0], s.re...), append(s.pi[:0], s.im...)
	s.spectrum(float64(at))
	s.peak()
	yr, yi := s.was[0], s.was[1]
	lo := 0
	for i, p := range s.peaks {
		hi := s.reach(i)
		var cr, ci float64
		for k := max(p-1, 0); k <= min(p+1, half); k++ {
			j := (n - k) % n
			cr += yr[k]*s.pr[k] + yi[k]*s.pi[k] + yr[j]*s.pr[j] + yi[j]*s.pi[j]
			ci += yi[k]*s.pr[k] - yr[k]*s.pi[k] - yi[j]*s.pr[j] + yr[j]*s.pi[j]
		}
		if m := math.Hypot(cr, ci); m > 0 {
			cr, ci = cr/m, ci/m
		} else {
			cr, ci = 1, 0
		}
		if share := s.noisy[p]; share > 0 && s.next > s.seg.mid {
			sin, cos := math.Sincos(math.Pi * share * s.chance())
			up := 1 + share*(noiseLift-1)
			cr, ci = (cr*cos-ci*sin)*up, (cr*sin+ci*cos)*up
		}
		for k := lo; k < hi; k++ {
			if k == 0 || k == half { // of no phase but a sign's, or one ear would be heard in the other
				s.re[k], s.im[k] = s.re[k]*cr, s.im[k]*cr
				continue
			}
			j := n - k
			s.re[k], s.im[k] = s.re[k]*cr-s.im[k]*ci, s.re[k]*ci+s.im[k]*cr
			s.re[j], s.im[j] = s.re[j]*cr+s.im[j]*ci, s.im[j]*cr-s.re[j]*ci
		}
		lo = hi
	}
	copy(yr, s.re)
	copy(yi, s.im)
	// back by the forward transform with the parts exchanged
	fft(s.im, s.re)
	from := s.next - half
	if drop := from - s.sum0; drop > 0 { // no window to come reaches these
		for ear := range s.sum {
			kept := copy(s.sum[ear], s.sum[ear][min(drop, len(s.sum[ear])):])
			clear(s.sum[ear][kept:])
		}
		s.sum0 = from
	}
	for i, w := range s.window() {
		if k := from + i - s.sum0; k >= 0 {
			g := w / (1.5 * float64(n))
			s.sum[0][k] += s.re[i] * g
			s.sum[1][k] += s.im[i] * g
		}
	}
	s.next += s.hop
}

// noiseLift is what windows turned by chance lose where they are added up: four of
// them add in power where a tone's add in level
const noiseLift = 1.434

func grown(x []float64, n int) []float64 {
	if cap(x) < n {
		return make([]float64, n)
	}
	return x[:n]
}

// The strikes are told by the rise of a short window's spectrum, a block of the
// sound at a time: its bins in decibels over the block's loudest, each against the
// loudest of its neighbors two hops before, so a glide or a vibrato is no rise.
const (
	strikeWindow = 512
	strikeHop    = 128
	strikeBlock  = 1 << 14 // a third of a second, found at once
	strikeRound  = 1 << 13 // what a block hears of the sound either side of it
	strikeFloor  = 60.0    // dB under the loudest a bin is heard down to
	strikeRise   = 1.2     // dB the bins rise by on the mean, over the median about it: steady noise 0.7, a soft hat under a snare's tail 2
	strikeAhead  = 44100   // how far ahead a strike is looked for
)

// strikes finds where the sound is struck, each block once
type strikes struct {
	read   func(at int, left, right []float64)
	blocks map[int][]int
}

// block is the strikes from frame b*strikeBlock up to the next block's
func (f *strikes) block(b int) []int {
	if at, ok := f.blocks[b]; ok {
		return at
	}
	if len(f.blocks) > 256 {
		clear(f.blocks)
	}
	if f.blocks == nil {
		f.blocks = map[int][]int{}
	}
	from := b * strikeBlock
	at := findStrikes(f.read, from-strikeRound, strikeBlock+2*strikeRound)
	at = slices.DeleteFunc(at, func(t int) bool { return t < from || t >= from+strikeBlock || t < 0 })
	f.blocks[b] = at
	return at
}

// after is the first strike after frame at that stands apart from it, noStrike
// where the next second holds none
func (f *strikes) after(at int) int {
	at = max(at, -1)
	for b := floorDiv(at, strikeBlock); b*strikeBlock < at+strikeAhead; b++ {
		for _, t := range f.block(b) {
			if t > at && (at < 0 || t-at >= strikeGap || !f.is(at)) {
				return t
			}
		}
	}
	return noStrike
}

// before is the last strike at or before frame at that no closer one before it
// plays along, -1 where the second before holds none
func (f *strikes) before(at int) int {
	first := -1
	for b := max(floorDiv(at-strikeAhead, strikeBlock), 0); b <= floorDiv(at, strikeBlock); b++ {
		for _, t := range f.block(b) {
			if t <= at && (first < 0 || t-first >= strikeGap) {
				first = t
			}
		}
	}
	return first
}

// is reports whether frame at is a strike
func (f *strikes) is(at int) bool {
	return at >= 0 && slices.Contains(f.block(at/strikeBlock), at)
}

// end is the last strike played along with the one at
func (f *strikes) end(at int) int {
	last := at
	for b := at / strikeBlock; b*strikeBlock < at+strikeGap; b++ {
		for _, t := range f.block(b) {
			if t > at && t-at < strikeGap {
				last = t
			}
		}
	}
	return last
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

// findStrikes is where n frames from from are struck
func findStrikes(read func(at int, left, right []float64), from, n int) []int {
	const half = strikeWindow / 2
	left, right := make([]float64, n+strikeWindow), make([]float64, n+strikeWindow)
	read(from-half, left, right)
	frames := n / strikeHop
	level := make([][half]float64, frames)
	re, im := make([]float64, strikeWindow), make([]float64, strikeWindow)
	top := 0.0
	for i := range level {
		for j := range re {
			w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(j)/strikeWindow)
			re[j], im[j] = left[i*strikeHop+j]*w, right[i*strikeHop+j]*w
		}
		fft(re, im)
		for k := 1; k < half; k++ {
			j := strikeWindow - k
			v := re[k]*re[k] + im[k]*im[k] + re[j]*re[j] + im[j]*im[j]
			level[i][k] = v
			top = max(top, v)
		}
	}
	if top < 1e-9 {
		return nil
	}
	for i := range level {
		for k := range level[i] {
			level[i][k] = max(10*math.Log10(level[i][k]/top+1e-12), -strikeFloor)
		}
	}
	rise := make([]float64, frames)
	for i := 2; i < frames; i++ {
		was, now := &level[i-2], &level[i]
		sum := 0.0
		for k := 1; k < half-1; k++ {
			if d := now[k] - max(was[k-1], was[k], was[k+1]); d > 0 {
				sum += d
			}
		}
		rise[i] = sum / (half - 2)
	}
	var out []int
	const about, apart = 40, 5 // hops either side: the median's and a peak's own
	near := make([]float64, 0, 2*about+1)
	for i := 2; i < frames; i++ {
		if rise[i] < slices.Max(rise[max(i-apart, 0):min(i+apart+1, frames)]) {
			continue
		}
		near = append(near[:0], rise[max(i-about, 0):min(i+about+1, frames)]...)
		slices.SortFunc(near, cmp.Compare[float64])
		if rise[i] < near[len(near)/2]+strikeRise {
			continue
		}
		at := from + struckAt(left, right, i*strikeHop+half) - half
		if len(out) == 0 || at > out[len(out)-1] {
			out = append(out, at)
		}
	}
	return out
}

// struckAt is the frame a strike found about frame i begins at: from where the
// steps between samples are the largest back to where they were no larger than
// before it
func struckAt(left, right []float64, i int) int {
	const cell, fine = 32, 8
	from, to := max(i-strikeWindow, 1), min(i+strikeWindow/2, len(left))
	steps := func(a, n int) (sum float64) {
		for j := a; j < a+n; j++ {
			l, r := left[j]-left[j-1], right[j]-right[j-1]
			sum += l*l + r*r
		}
		return sum
	}
	var e []float64
	most := 0
	for a := from; a+cell <= to; a += cell {
		if e = append(e, steps(a, cell)); e[len(e)-1] > e[most] {
			most = len(e) - 1
		}
	}
	if len(e) < 9 {
		return i
	}
	before := slices.Clone(e[:max(most*3/4, 4)])
	slices.Sort(before)
	was := before[len(before)/2]
	still := max(2.5*was, was+(e[most]-was)/400)
	k := most
	for k > 0 && e[k-1] > still {
		k--
	}
	at := from + k*cell
	for n := 0; n < cell/fine && steps(at, fine) < still/2; n++ {
		at += fine
	}
	return at
}
