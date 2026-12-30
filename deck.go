package audio

import (
	"math"
	"slices"
	"sync"
	"time"
)

// Clip is samples laid on a deck's track from frame At of the timeline on, at Gain:
// two ears', or one channel's heard in both where Right is nil. A deck reads them
// for as long as it holds them and never writes them, and nobody else may.
type Clip struct {
	At          int
	Left, Right []float32
	Gain        float32
}

// DeckTrack is one channel of a sound, its clips in the order they begin, at Level
type DeckTrack struct {
	Clips []Clip
	Level float64
}

// DeckSound is one of the sounds that share a deck's timeline, a recording or the
// notes heard in it: its tracks added up, at Level. Slowed are takes of the whole
// made ahead, played at their own speed in place of the deck's slowing.
type DeckSound struct {
	Tracks []DeckTrack
	Level  float64
	Slowed []SlowedTake
}

// SlowedTake is a sound as it plays at Speed, Clip laid on the slowed timeline
type SlowedTake struct {
	Speed float64
	Clip  Clip
}

// DeckState is how a deck stands: Frame is what sounds now, as near as the engine
// knows it, and Loop the frames it plays round, equal where it plays on.
type DeckState struct {
	Playing bool
	Frame   int
	Length  int
	Speed   float64
	Loop    [2]int
}

// MinDeckSpeed is the slowest a deck plays; the fastest is as recorded
const MinDeckSpeed = 0.125

// MinDeckLoop is the shortest stretch a deck plays round, in frames: 10 ms
const MinDeckLoop = AudioSampleRate / 100

// deckFade is the frames a deck crosses over in wherever what it plays changes at
// once: a start, a stop, a seek, a loop's turn and another speed
const deckFade = MinCrossfadeSamples

// Deck plays the sounds of one timeline under one clock, to the frame: which of
// them are heard and how loud changes as they play, and so do the frame, the speed
// and the loop. The engine has one (AudioEngine.Deck), on the sfx's volume and
// mute, that ducks nothing. Any goroutine may call it.
type Deck struct {
	mu     sync.Mutex
	set    *deckSet
	length int
	level  float64
	speed  float64
	loop   [2]int
	on     bool
	at     float64 // the frame the next one out plays, or a stopped deck starts on
	floor  float64 // the frame asked for, which a start's fade comes before
	heads  []*deckHead
	mix    [2][]float64
	band   bandPass
	// told is where the period rendered last stood on the timeline, a mark as it
	// began and at each turn, with its frames and when it was rendered
	told    []deckMark
	toldLen int
	toldAt  time.Time
	now     func() time.Time
}

// deckMark is where the clock stands from a frame out on, never said to be before
// floor
type deckMark struct {
	out       int
	at, floor float64
}

// deckSet is the sounds a deck was given, with the levels they have come to
type deckSet struct {
	sounds  []DeckSound
	longest [][]int      // each track's longest clip
	tracks  [][]deckGain // each track's level
	levels  []deckGain
}

// deckGain is a level on its way: was as the chunk in hand begins, now as it ends
type deckGain struct{ was, now, want float64 }

// step moves the levels to where they come over the next n frames
func (s *deckSet) step(n int) {
	most := float64(n) / deckFade
	move := func(g *deckGain) { g.was, g.now = g.now, g.now+min(max(g.want-g.now, -most), most) }
	for i := range s.levels {
		move(&s.levels[i])
		for j := range s.tracks[i] {
			move(&s.tracks[i][j])
		}
	}
}

// deckHead reads a set from a frame on at one speed, fading in or out
type deckHead struct {
	set  *deckSet
	at   int // the frame out, counted at speed from the timeline's start
	per  float64
	slow []*stretcher // a sound's, nil until it is heard
	gain float64
	fade float64 // the gain's move a frame
}

func newDeck() *Deck { return &Deck{speed: 1, level: 1, now: time.Now} }

// Load gives the deck its sounds and the frames the timeline runs, in place of
// those it had. The clock goes on where it stands: what plays crosses over to the
// new sounds at the same frame.
func (d *Deck) Load(length int, sounds ...DeckSound) {
	set := &deckSet{sounds: sounds, levels: make([]deckGain, len(sounds))}
	for i, s := range sounds {
		set.levels[i] = deckGain{s.Level, s.Level, s.Level}
		tracks, longest := make([]deckGain, len(s.Tracks)), make([]int, len(s.Tracks))
		for j, t := range s.Tracks {
			tracks[j] = deckGain{t.Level, t.Level, t.Level}
			for _, c := range t.Clips {
				longest[j] = max(longest[j], len(c.Left))
			}
		}
		set.tracks, set.longest = append(set.tracks, tracks), append(set.longest, longest)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	at := d.frame()
	if d.set != nil { // whose levels stay where they are while it fades
		for i := range d.set.levels {
			d.set.levels[i].want = d.set.levels[i].now
		}
		d.set.step(0)
	}
	d.set, d.length = set, max(length, 0)
	d.loop[0], d.loop[1] = min(d.loop[0], d.length), min(d.loop[1], d.length)
	if d.loop[1]-d.loop[0] < MinDeckLoop {
		d.loop = [2]int{}
	}
	d.seek(at)
}

// Play starts the deck from where it stands, from the timeline's start where it
// stands at its end. It reports whether there is anything to play.
func (d *Deck) Play() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.set == nil || d.length == 0 {
		return false
	}
	if d.on {
		return true
	}
	if int(d.at) >= d.length {
		d.at = 0
	}
	d.on = true
	d.seek(d.at)
	return true
}

// Pause stops the deck on what sounds, where Play goes on
func (d *Deck) Pause() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.on {
		at := d.frame()
		d.on = false
		d.seek(at)
	}
}

// Seek puts the clock on a frame, playing on from there where the deck plays
func (d *Deck) Seek(frame int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seek(float64(min(max(frame, 0), d.length)))
}

// SetSpeed plays the timeline at a share of its speed from where it stands, every
// pitch kept: 1 is as recorded and MinDeckSpeed the least
func (d *Deck) SetSpeed(speed float64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !(speed >= MinDeckSpeed) {
		speed = MinDeckSpeed
	}
	if speed = min(speed, 1); speed != d.speed {
		at := d.frame()
		d.speed = speed
		d.seek(at)
	}
}

// SetLoop has the deck go back to from each time it comes to to, the sound at from
// whole; a stretch under MinDeckLoop is no loop. A clock past to plays on.
func (d *Deck) SetLoop(from, to int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	from, to = max(from, 0), min(to, d.length)
	if to-from < MinDeckLoop {
		from, to = 0, 0
	}
	d.loop = [2]int{from, to}
}

// SetVolume is the level the whole deck plays at
func (d *Deck) SetVolume(level float64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.level = max(level, 0)
}

// SetBand has the deck heard from low to high in hertz alone, each edge falling 24
// dB an octave; an edge of 0 is open, and both are the whole of it
func (d *Deck) SetBand(low, high float64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.band.set(low, high)
}

// SetLevel is the level a sound plays at, 0 for one not heard, which costs nothing
func (d *Deck) SetLevel(sound int, level float64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.set != nil && sound >= 0 && sound < len(d.set.levels) {
		d.set.levels[sound].want = max(level, 0)
	}
}

// SetTrackLevel is the level a track of a sound plays at
func (d *Deck) SetTrackLevel(sound, track int, level float64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.set != nil && sound >= 0 && sound < len(d.set.tracks) && track >= 0 && track < len(d.set.tracks[sound]) {
		d.set.tracks[sound][track].want = max(level, 0)
		for _, h := range d.heads { // what is struck in the sound is no longer the same
			if h.set == d.set && h.slow[sound] != nil {
				clear(h.slow[sound].find.blocks)
			}
		}
	}
}

// State is how the deck stands now. The frame is the one handed to the speakers'
// buffer at this moment, so a device that holds more of a buffer sounds behind it.
func (d *Deck) State() DeckState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return DeckState{Playing: d.on, Frame: min(int(d.frame()), d.length), Length: d.length, Speed: d.speed, Loop: d.loop}
}

// frame is the frame that sounds: of the period rendered last as much as has
// passed since, and the clock's own where none was since it was set
func (d *Deck) frame() float64 {
	if !d.on || len(d.told) == 0 {
		return max(d.at, d.floor)
	}
	n := min(max(int(d.now().Sub(d.toldAt).Seconds()*AudioSampleRate), 0), d.toldLen)
	m := d.told[0]
	for _, k := range d.told {
		if k.out <= n {
			m = k
		}
	}
	return max(m.at+float64(n-m.out)*d.speed, m.floor)
}

// seek puts the clock on a frame: what sounded fades out, and playing, a new head
// fades in over what comes just before the frame, which is then heard whole
func (d *Deck) seek(at float64) {
	for _, h := range d.heads {
		h.fade = min(h.fade, -1.0/deckFade)
	}
	d.told = d.told[:0]
	d.at, d.floor = at, at
	if d.on {
		d.at -= deckFade * d.speed
		d.start(deckFade)
	}
}

// start adds a head where the clock stands, faded in over fade frames
func (d *Deck) start(fade int) {
	if d.set == nil {
		return
	}
	d.heads = append(d.heads, &deckHead{set: d.set, at: int(math.Round(d.at / d.speed)), per: d.speed,
		slow: make([]*stretcher, len(d.set.sounds)), fade: 1 / float64(fade)})
}

// render writes the deck's next frames in both ears at volume and reports whether
// it plays; the mixer calls it once a period
func (d *Deck) render(left, right []float64, volume float64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	clear(left)
	clear(right)
	d.told, d.toldLen, d.toldAt = d.told[:0], len(left), d.now()
	if !d.on && len(d.heads) == 0 {
		return false
	}
	for out := 0; out < len(left); {
		n := min(len(left)-out, deckFade)
		if d.on {
			n = min(n, d.toTurn(out))
		}
		if d.set != nil {
			d.set.step(n)
		}
		d.heads = slices.DeleteFunc(d.heads, func(h *deckHead) bool {
			d.add(h, left[out:out+n], right[out:out+n], volume*d.level)
			return h.gain == 0 && h.fade < 0
		})
		if d.on {
			d.at += float64(n) * d.speed
		}
		out += n
	}
	d.band.filter(left, right)
	return true
}

// toTurn is the frames out until the loop turns or the timeline ends, each begun a
// fade ahead so that it ends on the frame; with none to go it is done here, out
// frames into the period
func (d *Deck) toTurn(out int) int {
	if len(d.told) == 0 {
		d.told = append(d.told, deckMark{out, d.at, d.floor})
	}
	turn := func(at int, fade float64) int { return int(math.Ceil((float64(at)-d.at)/d.speed - fade)) }
	if a, b := d.loop[0], d.loop[1]; b > a && d.at < float64(b) {
		fade := min(deckFade, math.Floor(float64(b-a)/d.speed/2))
		if n := turn(b, fade); n > 0 {
			return n
		}
		over := float64(b) - d.at // what the head before still plays of the loop
		for _, h := range d.heads {
			h.fade = min(h.fade, -1/fade)
		}
		d.at, d.floor = float64(a)-over, float64(a)
		d.start(int(fade))
		d.told = append(d.told, deckMark{out, d.at, d.floor})
		return max(turn(b, fade), 1)
	}
	if n := turn(d.length, deckFade); n > 0 {
		return n
	}
	for _, h := range d.heads {
		h.fade = min(h.fade, -1.0/deckFade)
	}
	d.on, d.at, d.floor = false, float64(d.length), 0
	return math.MaxInt
}

// add mixes a head's next frames in
func (d *Deck) add(h *deckHead, left, right []float64, volume float64) {
	n := len(left)
	for len(d.mix[0]) < n {
		d.mix = [2][]float64{make([]float64, n), make([]float64, n)}
	}
	for i := range h.set.sounds {
		l := &h.set.levels[i]
		if l.was == 0 && l.now == 0 {
			h.slow[i] = nil // it begins anew where the clock stands when heard again
			continue
		}
		x, y := d.mix[0][:n], d.mix[1][:n]
		h.read(i, x, y)
		up, by := l.was, (l.now-l.was)/float64(n)
		gain := h.gain
		for k := range x {
			gain = min(max(gain+h.fade, 0), 1)
			// a fade in and the fade out beside it add up to one
			g := volume * up * (0.5 - 0.5*math.Cos(math.Pi*gain))
			left[k] += x[k] * g
			right[k] += y[k] * g
			up += by
		}
	}
	h.gain = min(max(h.gain+h.fade*float64(n), 0), 1)
	h.at += n
}

// read is a sound's next frames at the head's speed: as recorded, from a take made
// ahead at that speed, or slowed
func (h *deckHead) read(i int, left, right []float64) {
	s := &h.set.sounds[i]
	if h.per == 1 {
		h.set.read(i, h.at, left, right, true)
		return
	}
	if k := slices.IndexFunc(s.Slowed, func(t SlowedTake) bool { return t.Speed == h.per }); k >= 0 {
		clear(left)
		clear(right)
		s.Slowed[k].Clip.add(h.at, left, right, 1, 0)
		return
	}
	if h.slow[i] == nil {
		h.slow[i] = newStretcher(func(at int, l, r []float64) { h.set.read(i, at, l, r, false) }, float64(h.at)*h.per, h.per)
	}
	h.slow[i].fill(left, right)
}

// read is a sound's frames from at on, its tracks added up, each at its level as it
// moves over the chunk, or as it stands
func (s *deckSet) read(i, at int, left, right []float64, moving bool) {
	clear(left)
	clear(right)
	for j, t := range s.sounds[i].Tracks {
		g := s.tracks[i][j]
		if !moving {
			g.was = g.now
		}
		if g.was == 0 && g.now == 0 {
			continue
		}
		first, _ := slices.BinarySearchFunc(t.Clips, at-s.longest[i][j], func(c Clip, a int) int { return c.At - a })
		for _, c := range t.Clips[first:] {
			if c.At >= at+len(left) {
				break
			}
			c.add(at, left, right, g.was, (g.now-g.was)/float64(len(left)))
		}
	}
}

// add adds what a clip has of the frames from at on, at a gain that moves by step
func (c *Clip) add(at int, left, right []float64, gain, step float64) {
	from := max(c.At-at, 0)
	to := min(c.At+len(c.Left)-at, len(left))
	if from >= to {
		return
	}
	x := c.Left[at+from-c.At:][:to-from]
	y := x
	if c.Right != nil {
		y = c.Right[at+from-c.At:][:to-from]
	}
	gain *= float64(c.Gain)
	step *= float64(c.Gain)
	gain += step * float64(from)
	l, r := left[from:to], right[from:to]
	for k, v := range x {
		l[k] += float64(v) * gain
		r[k] += float64(y[k]) * gain
		gain += step
	}
}

// bandPass is a high-pass and a low-pass of two sections each, crossed to and from
// what it filters as it is set and lifted
type bandPass struct {
	sec       [4][5]float64 // b0, b1, b2, a1 and a2, the first two the high-pass's
	s         [4][2][2]float64
	wet, want float64
}

func (b *bandPass) set(low, high float64) {
	b.want = 0
	for i, hz := range [4]float64{low, low, high, high} {
		b.sec[i] = [5]float64{1}
		if !(hz > 0 && hz < AudioSampleRate/2) {
			continue
		}
		b.want = 1
		// Butterworth of the fourth order: its two pairs of poles by their Q
		q := [2]float64{0.541196, 1.306563}[i%2]
		sin, cos := math.Sincos(2 * math.Pi * hz / AudioSampleRate)
		alpha, side := sin/(2*q), 1.0
		if i < 2 {
			side = -1
		}
		k := (1 - side*cos) / 2 / (1 + alpha)
		b.sec[i] = [5]float64{k, 2 * side * k, k, -2 * cos / (1 + alpha), (1 - alpha) / (1 + alpha)}
	}
	if b.wet == 0 {
		b.s = [4][2][2]float64{}
	}
}

func (b *bandPass) filter(ears ...[]float64) {
	if b.wet == 0 && b.want == 0 {
		return
	}
	wet := b.wet
	for ear, x := range ears {
		wet = b.wet
		for i, v := range x {
			y := v
			for k := range b.sec {
				c, s := &b.sec[k], &b.s[k][ear]
				o := c[0]*y + s[0]
				s[0], s[1] = c[1]*y-c[3]*o+s[1], c[2]*y-c[4]*o
				y = o
			}
			wet += min(max(b.want-wet, -1.0/deckFade), 1.0/deckFade)
			x[i] = v + (y-v)*wet
		}
	}
	b.wet = wet
}
