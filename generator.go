package audio

import (
	"math"

	"github.com/lixenwraith/vmath"
)

// Waveform types
const (
	waveSine = iota
	waveSquare
	waveSaw
	waveNoise
)

// A sine read between the table's bins (vmath.SinLerp) misses math.Sin by
// sinMiss at most. What follows it can raise its miss, a modulator's by its index
// and a vibrato's by the turns it sways the phase: a sine whose miss could pass
// sinReach, a quarter of 1e-4 of its peak, reads math.Sin instead
const sinMiss, sinReach = 5e-6, 2.5e-5

// tabled reports whether a sine whose miss grows k-fold reads the table
func tabled(k float64) bool { return sinMiss*k <= sinReach }

// floatBuffer is mono float64 samples at unity gain.
//
// Alias, not a defined type: exported entry points (RenderVariants,
// RenderPreview, WriteWAV) hand buffers to callers outside the package, and a
// defined type would be unnameable there. Nothing in the package relies on
// buffers being distinguishable from a bare []float64.
type floatBuffer = []float64

// applyEnvelope applies attack/release envelope in place
func applyEnvelope(buf floatBuffer, attackSec, releaseSec float64) {
	total := len(buf)
	attackSamples := int(attackSec * float64(AudioSampleRate))
	releaseSamples := int(releaseSec * float64(AudioSampleRate))

	releaseStart := max(total-releaseSamples, attackSamples)

	for i := range total {
		vol := 1.0
		if i < attackSamples && attackSamples > 0 {
			vol = float64(i) / float64(attackSamples)
		} else if i >= releaseStart && releaseSamples > 0 {
			vol = float64(total-i) / float64(releaseSamples)
		}
		buf[i] *= vol
	}
}

// fallReset is the samples a carried fall runs before it is worked out afresh:
// its rounding grows by two ulps a product at most, under 3e-13 over so many
const fallReset = 1024

// fall is e^(-j/tau) for j = 0, 1, 2, ...: carried from one sample to the next as
// a product by step, and worked out afresh from math.Exp every fallReset samples
// so that its rounding cannot add up
type fall struct{ tau, step float64 }

func newFall(tau float64) fall { return fall{tau, math.Exp(-1 / tau)} }

// at is the fall at j, given e, the fall at j-1 times step
func (f fall) at(j int, e float64) float64 {
	if j%fallReset == 0 {
		return math.Exp(-float64(j) / f.tau)
	}
	return e
}

// turnLanes is how many samples apart a carried sine reads itself, so as many
// are worked out side by side, none waiting for the one before it, and turnReset
// the samples it runs before it is worked out afresh from math.Sin
const turnLanes, turnReset = 8, 4096

// turn fills buf with sin(2π·inc·i), a sine of inc turns a sample, i from 0: each
// sample is carried from the two turnLanes and twice turnLanes before it, as
// sin(a+b) = 2·cos(b)·sin(a) - sin(a-b), within 1e-8 of math.Sin at any frequency
func turn(buf floatBuffer, inc float64) {
	k := 2 * math.Cos(2*math.Pi*inc*turnLanes)
	for at := 0; at < len(buf); at += turnReset {
		b := buf[at:min(at+turnReset, len(buf))]
		for i := range min(2*turnLanes, len(b)) {
			_, f := math.Modf(float64(at+i) * inc)
			b[i] = math.Sin(2 * math.Pi * f)
		}
		if len(b) <= 2*turnLanes {
			continue
		}
		far := b[:len(b)-2*turnLanes]
		near, out := b[turnLanes:][:len(far)], b[2*turnLanes:][:len(far)]
		for i, v := range far {
			out[i] = k*near[i] - v
		}
	}
}

// applyDecayEnvelope applies a linear attack, then a fall of decayRate samples
// to 1/e
func applyDecayEnvelope(buf floatBuffer, attackSec float64, decayRate float64) {
	attack := int(attackSec * float64(AudioSampleRate))
	for i := range min(attack, len(buf)) {
		buf[i] *= float64(i) / float64(attack)
	}
	if attack >= len(buf) {
		return
	}
	// a block's falls once, each block's own start worked out afresh over them, so
	// no sample waits for the one before it
	var falls [fallReset]float64
	f, e, rest := newFall(decayRate), 0.0, buf[attack:]
	for j := range min(fallReset, len(rest)) {
		e = f.at(j, e)
		falls[j] = e
		e *= f.step
	}
	for at := 0; at < len(rest); at += fallReset {
		b := rest[at:min(at+fallReset, len(rest))]
		g := math.Exp(-float64(at) / f.tau)
		for i, v := range falls[:len(b)] {
			b[i] *= g * v
		}
	}
}

// applyAM applies amplitude modulation. phase offsets the modulator in
// cycles: 0.5 inverts the sine, which is what locks the ring tremolo in
// quadrature with its Doppler vibrato. lerp reads the sine from the table.
func applyAM(buf floatBuffer, modFreq, depth, phase float64, lerp bool) {
	inc := modFreq / float64(AudioSampleRate)
	p := 0.0
	for i := range buf {
		var s float64
		if a := 2 * math.Pi * (p + phase); lerp {
			s = vmath.SinLerp(a)
		} else {
			s = math.Sin(a)
		}
		buf[i] *= 1.0 - depth*0.5*(1.0+s)
		if p += inc; p >= 1.0 {
			p -= 1.0
		}
	}
}

// applyRingMod multiplies buffer by a sine oscillator (ring modulation)
// Creates sum and difference frequencies for metallic/bell tones; lerp reads
// the sine from the table
func applyRingMod(buf floatBuffer, modFreq, phase float64, lerp bool) {
	phaseInc := modFreq / float64(AudioSampleRate)

	for i := range buf {
		if a := 2 * math.Pi * phase; lerp {
			buf[i] *= vmath.SinLerp(a)
		} else {
			buf[i] *= math.Sin(a)
		}
		phase += phaseInc
		if phase >= 1.0 {
			phase -= 1.0
		}
	}
}

// filterBiquadLP applies 2nd-order Butterworth low-pass filter
// cutoffHz: cutoff frequency in Hz, q: resonance (0.707 = Butterworth flat)
func filterBiquadLP(buf floatBuffer, cutoffHz, q float64) {
	if len(buf) < 2 {
		return
	}
	omega := 2.0 * math.Pi * cutoffHz / float64(AudioSampleRate)
	sinOmega := math.Sin(omega)
	cosOmega := math.Cos(omega)
	alpha := sinOmega / (2.0 * q)

	b0 := (1.0 - cosOmega) / 2.0
	b1 := 1.0 - cosOmega
	b2 := (1.0 - cosOmega) / 2.0
	a0 := 1.0 + alpha
	a1 := -2.0 * cosOmega
	a2 := 1.0 - alpha

	// Normalize
	b0 /= a0
	b1 /= a0
	b2 /= a0
	a1 /= a0
	a2 /= a0

	x1, x2 := 0.0, 0.0
	y1, y2 := 0.0, 0.0

	for i := range buf {
		x0 := buf[i]
		y0 := b0*x0 + b1*x1 + b2*x2 - a1*y1 - a2*y2
		buf[i] = y0

		x2, x1 = x1, x0
		y2, y1 = y1, y0
	}
}

// filterBiquadHP applies 2nd-order Butterworth high-pass filter
func filterBiquadHP(buf floatBuffer, cutoffHz, q float64) {
	if len(buf) < 2 {
		return
	}
	omega := 2.0 * math.Pi * cutoffHz / float64(AudioSampleRate)
	sinOmega := math.Sin(omega)
	cosOmega := math.Cos(omega)
	alpha := sinOmega / (2.0 * q)

	b0 := (1.0 + cosOmega) / 2.0
	b1 := -(1.0 + cosOmega)
	b2 := (1.0 + cosOmega) / 2.0
	a0 := 1.0 + alpha
	a1 := -2.0 * cosOmega
	a2 := 1.0 - alpha

	b0 /= a0
	b1 /= a0
	b2 /= a0
	a1 /= a0
	a2 /= a0

	x1, x2 := 0.0, 0.0
	y1, y2 := 0.0, 0.0

	for i := range buf {
		x0 := buf[i]
		y0 := b0*x0 + b1*x1 + b2*x2 - a1*y1 - a2*y2
		buf[i] = y0

		x2, x1 = x1, x0
		y2, y1 = y1, y0
	}
}

// filterBiquadBP applies 2nd-order band-pass filter
func filterBiquadBP(buf floatBuffer, centerHz, q float64) {
	if len(buf) < 2 {
		return
	}
	omega := 2.0 * math.Pi * centerHz / float64(AudioSampleRate)
	sinOmega := math.Sin(omega)
	cosOmega := math.Cos(omega)
	alpha := sinOmega / (2.0 * q)

	b0 := alpha
	b1 := 0.0
	b2 := -alpha
	a0 := 1.0 + alpha
	a1 := -2.0 * cosOmega
	a2 := 1.0 - alpha

	b0 /= a0
	b1 /= a0
	b2 /= a0
	a1 /= a0
	a2 /= a0

	x1, x2 := 0.0, 0.0
	y1, y2 := 0.0, 0.0

	for i := range buf {
		x0 := buf[i]
		y0 := b0*x0 + b1*x1 + b2*x2 - a1*y1 - a2*y2
		buf[i] = y0

		x2, x1 = x1, x0
		y2, y1 = y1, y0
	}
}

// applyWaveshaper applies soft clipping distortion for harmonic enrichment
// drive: 1.0 = subtle, 5.0+ = heavy distortion
func applyWaveshaper(buf floatBuffer, drive float64) {
	for i := range buf {
		buf[i] = math.Tanh(buf[i] * drive)
	}
}

// applyOverdrive clips signals harder than waveshaper for aggressive harmonics
func applyOverdrive(buf floatBuffer, drive float64) {
	for i := range buf {
		val := buf[i] * drive
		// Hard clip with soft knee
		if val > 1.0 {
			val = 1.0
		} else if val < -1.0 {
			val = -1.0
		} else {
			// Polynomial shaping for warmth: x - x^3/3
			val = val - (val*val*val)/3.0
		}
		buf[i] = val
	}
}

// normalizePeak scales buffer so max absolute value equals target
func normalizePeak(buf floatBuffer, target float64) {
	var peak float64
	for _, v := range buf {
		if abs := math.Abs(v); abs > peak {
			peak = abs
		}
	}
	if peak < 0.0001 {
		return
	}
	scale := target / peak
	for i := range buf {
		buf[i] *= scale
	}
}

// sweepBiquadBP glides a band-pass center start→end Hz across the buffer
// Coefficients recomputed per 64-sample block; filter state carries across
// blocks, keeping the steps click-free. Render-time only
func sweepBiquadBP(buf floatBuffer, startHz, endHz, q float64) {
	const blk = 64
	n := len(buf)
	if n == 0 {
		return
	}
	var x1, x2, y1, y2 float64
	for off := 0; off < n; off += blk {
		end := min(off+blk, n)
		f := startHz + (endHz-startHz)*float64(off)/float64(n)
		omega := 2 * math.Pi * f / float64(AudioSampleRate)
		sn, cs := math.Sin(omega), math.Cos(omega)
		alpha := sn / (2 * q)
		a0 := 1 + alpha
		b0 := alpha / a0
		b2 := -alpha / a0
		a1 := -2 * cs / a0
		a2 := (1 - alpha) / a0
		for i := off; i < end; i++ {
			x0 := buf[i]
			y0 := b0*x0 + b2*x2 - a1*y1 - a2*y2
			buf[i] = y0
			x2, x1 = x1, x0
			y2, y1 = y1, y0
		}
	}
}

// eqReach is how many samples of an eq's ring either side of a sample are kept:
// past it the steepest curve, -24 and +30 dB in turn, rings under -80 dB re peak
const eqReach = 8192

// equalize filters buf through bands' curve with no phase, in one transform of
// the whole buffer padded by its length or eqReach, the shorter, so the ring
// either side of a sample falls in the padding and not on the sound: a one-shot's
// filter, the curve exact at every bin rather than an FIR's smoothed one
func equalize(buf floatBuffer, bands []Band) {
	n := 2
	for n < len(buf)+min(len(buf), eqReach) {
		n <<= 1
	}
	re, im := make([]float64, n), make([]float64, n)
	copy(re, buf)
	fft(re, im)
	for k := 0; k <= n/2; k++ {
		g := math.Pow(10, eqGain(bands, float64(k)*AudioSampleRate/float64(n))/20)
		re[k], im[k] = re[k]*g, -im[k]*g // conjugated: the forward transform inverts it
		if k > 0 && k < n/2 {
			re[n-k], im[n-k] = re[n-k]*g, -im[n-k]*g
		}
	}
	fft(re, im)
	for i := range buf {
		buf[i] = re[i] / float64(n)
	}
}

// eqGain is the curve's dB at f: a smoothstep on the log axis between the two
// centers either side, so it is flat at each center and overshoots none
func eqGain(bands []Band, f float64) float64 {
	if f <= bands[0].Freq {
		return bands[0].DB
	}
	for i := 1; i < len(bands); i++ {
		if a, b := bands[i-1], bands[i]; f < b.Freq {
			u := math.Log(f/a.Freq) / math.Log(b.Freq/a.Freq)
			return a.DB + (b.DB-a.DB)*u*u*(3-2*u)
		}
	}
	return bands[len(bands)-1].DB
}
