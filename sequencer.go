package audio

import (
	"math/rand/v2"
	"slices"
	"sync/atomic"
)

type patternTransition struct {
	pattern          PatternID
	targetBar        int64
	crossfadeSamples int
	reveal           bool // per-bar track build-up on arrival
}

// slotPlayers is how many patterns one slot sounds at once: the live one and the
// tails of those it replaced, so a transition arriving mid-fade cuts nothing
const slotPlayers = 3

// slotState owns one layer's players. The live player takes the step triggers; a
// retiring one stops triggering and rings out under a falling gain.
type slotState struct {
	players [slotPlayers]*PatternPlayer
	ids     [slotPlayers]PatternID
	gain    [slotPlayers]float64 // a retiring player's level; unused while live
	step    [slotPlayers]float64 // a retiring player's fall per sample
	live    int
	pending *patternTransition

	revealN     int       // >0: per-bar progressive track reveal on incoming pattern
	fillSavedID PatternID // slot 2: restored after auto-fill bar
	inFill      bool
	drawn       bool // the tier's pool chose this slot's pattern, so a phrase may vary it

	muted bool    // the slot plays on in time, silent
	quiet float64 // how far the mute has faded the slot, 1 silent

	maskID PatternID // the pattern mask is held for, set on it whenever it begins here
	mask   uint32
}

func (ss *slotState) player() *PatternPlayer { return ss.players[ss.live] }
func (ss *slotState) activeID() PatternID    { return ss.ids[ss.live] }

// fading reports a retiring player still ringing out
func (ss *slotState) fading() bool {
	for i := range ss.players {
		if i != ss.live && ss.gain[i] > 0 {
			return true
		}
	}
	return false
}

// sample mixes the live player at full level over the retiring ones' tails. The
// outgoing pattern stops triggering when the transition starts, so a fade-in would
// only have swallowed the incoming downbeat.
func (ss *slotState) sample() float64 {
	out := ss.players[ss.live].Sample()
	for i := range ss.players {
		if i == ss.live || ss.gain[i] <= 0 {
			continue
		}
		out += ss.players[i].Sample() * ss.gain[i]
		if ss.gain[i] -= ss.step[i]; ss.gain[i] <= 0 {
			ss.gain[i] = 0
			ss.players[i].Reset()
		}
	}
	return out
}

// level is the slot's gain under its mute, which fades in and out over
// MinCrossfadeSamples so a mute declicks as a pattern swap does
func (ss *slotState) level() float64 {
	switch {
	case ss.muted && ss.quiet < 1:
		ss.quiet = min(ss.quiet+1/float64(MinCrossfadeSamples), 1)
	case !ss.muted && ss.quiet > 0:
		ss.quiet = max(ss.quiet-1/float64(MinCrossfadeSamples), 0)
	}
	return 1 - ss.quiet
}

// begin makes id the live pattern and reports whether it replaced one. A silent
// slot, or a change with no fade (a song's bar line), starts id on the live
// player under the notes it still rings; otherwise the live one retires over fade
// samples. When every player is still ringing the quietest is taken, the one cut
// this design accepts.
func (ss *slotState) begin(id PatternID, fade int) bool {
	if sounding := ss.players[ss.live].patternData != nil; !sounding || fade <= 0 {
		ss.load(ss.live, id)
		return sounding
	}
	nxt, low := -1, 2.0
	for i := range ss.players {
		if i != ss.live && ss.gain[i] < low {
			nxt, low = i, ss.gain[i]
		}
	}
	if low > 0 {
		ss.players[nxt].Reset()
	}
	ss.gain[ss.live] = 1
	ss.step[ss.live] = 1 / float64(max(fade, MinCrossfadeSamples))
	ss.load(nxt, id)
	ss.gain[nxt] = 0
	ss.live = nxt
	return true
}

// load starts player i on id, under the mask held for id
func (ss *slotState) load(i int, id PatternID) {
	ss.players[i].SetPattern(id)
	ss.ids[i] = id
	if id == ss.maskID {
		ss.players[i].SetMask(ss.mask)
	}
}

func (ss *slotState) reset() {
	for i := range ss.players {
		ss.players[i].Reset()
		ss.ids[i] = PatternSilence
		ss.gain[i], ss.step[i] = 0, 0
	}
	ss.live = 0
	ss.pending = nil
	ss.revealN = 0
	ss.inFill = false
	ss.drawn = false
}

// Fixed PCG stream selectors; the seed varies per run. Draws and steps roll on
// separate streams so a bar of timing skew between two runs of one seed moves no
// later draw: the arrangement holds even where the notes under it differ.
const (
	seqStream  = 0x9e3779b97f4a7c15 // 2^64 over the golden ratio, as vmath.Golden64
	stepStream = seqStream ^ 0x5bd1e995
)

// drawnSlots are the slots a tier draws; slot 2 is the fill's
var drawnSlots = [...]int{0, 1, 3}

const slotBass = 3

// Sequencer maintains tempo, harmony, and N crossfading pattern layers
// Mixer-goroutine confined: no synchronization
type Sequencer struct {
	bpm            int
	pendingBPM     int   // applied at next beat boundary; 0 = none
	meter          Meter // the bar the transport counts
	pendingMeter   Meter // applied at the next bar line while meterPending
	meterPending   bool
	samplesPerStep int
	span           uint64 // the step in 1/2^32 of a sample (stepSpan)
	carry          uint32 // the fraction of a sample the steps before this one left it
	swing          float64
	volume         float64
	startGain      float64
	startInc       float64

	barStep   int // the step within the bar, 0 on its line
	samplePos int64
	barCount  int64
	meterBar  int64 // the bar the meter began on, which the patterns count their steps from
	swapBar   int64 // bar a drawn slot last changed on

	harmony *harmony
	slots   [MusicSlots]slotState
	gains   [MusicSlots]float64
	rng     *rand.Rand // draws: pools, groups, fills
	stepRng *rand.Rand // steps: chance, humanization, the generated lead
	plays   map[PatternID]uint32
	visits  map[int]uint32 // moves into each group this run
	gen     *melodyGen
	// pos is the transport readout: bar<<32 | the patterns' step. Written once
	// per step by Generate on the mixer goroutine. Relaxed on purpose — a reader
	// that catches it mid-store is one 16th note stale, below the refresh rate
	// of anything that would ask.
	pos      atomic.Uint64
	meterPub atomic.Uint32 // the meter the transport counts, Num<<8 | Den
	slotPat  [MusicSlots]atomic.Int32
	autoFill bool

	// The drawn arrangement, set at engine Start; the group the tier draws from and the
	// phrases it has held, with its index published for telemetry
	arr          arrangement
	group        int
	lastGroup    int // the group before this one
	groupPhrases int
	groupPub     atomic.Int32
	tier         Intensity

	running bool
}

func NewSequencer(bpm int, k *kit) *Sequencer {
	s := &Sequencer{
		harmony:  newHarmony(),
		gains:    [MusicSlots]float64{0.62, 0.46, 0.46, 0.5},
		gen:      newMelodyGen(), // pattern registered at engine Start before the mixer exists
		volume:   1.0,
		autoFill: true,
	}
	s.Reseed(1)
	for i := range s.slots {
		for j := range s.slots[i].players {
			s.slots[i].players[j] = NewPatternPlayer(k)
		}
	}
	s.setGroup(-1)
	s.SetBPM(bpm, false)
	s.SetMeter(Meter{}, false)
	return s
}

// Reseed re-keys the musical rngs and forgets what has played
// Determinism scope: same seed + same command schedule (bar-aligned) = same music;
// wall-clock command arrival relative to bars is not replayed
func (s *Sequencer) Reseed(seed int64) {
	s.rng = rand.New(rand.NewPCG(uint64(seed), seqStream))
	s.stepRng = rand.New(rand.NewPCG(uint64(seed), stepStream))
	s.plays = make(map[PatternID]uint32)
	s.visits = make(map[int]uint32)
}

func (s *Sequencer) SetBPM(bpm int, quantize bool) {
	if bpm < MinBPM {
		bpm = MinBPM
	} else if bpm > MaxBPM {
		bpm = MaxBPM
	}
	// beat-quantized: a tempo change never splits a beat, and a slewed ramp moves
	// in steps of a beat rather than lurching once a bar
	if quantize && s.running {
		s.pendingBPM = bpm
		return
	}
	s.setTempo(bpm)
}

func (s *Sequencer) setTempo(bpm int) {
	s.bpm, s.samplesPerStep, s.span = bpm, SamplesPerStep(bpm), stepSpan(bpm)
}

func (s *Sequencer) applyPendingBPM() {
	if s.pendingBPM > 0 {
		s.setTempo(s.pendingBPM)
		s.pendingBPM = 0
	}
}

// SetMeter sets the bar the transport counts, at the next bar line when
// quantized: the patterns count their steps from there, so a pattern of whole
// bars starts each on a line. m must pass its check.
func (s *Sequencer) SetMeter(m Meter, quantize bool) {
	if quantize && s.running {
		s.pendingMeter, s.meterPending = m, true
		return
	}
	s.meter, s.meterBar = m, s.barCount
	s.meterPub.Store(uint32(m.norm().Num)<<8 | uint32(m.norm().Den))
}

func (s *Sequencer) applyPendingMeter() {
	if s.meterPending {
		s.meterPending = false
		s.SetMeter(s.pendingMeter, false)
	}
}

// step is the patterns' step: the steps since the meter began
func (s *Sequencer) step() int {
	return int(s.barCount-s.meterBar)*s.meter.Steps() + s.barStep
}

func (s *Sequencer) SetSwing(a float64) {
	if a < 0 {
		a = 0
	} else if a > MaxSwing {
		a = MaxSwing
	}
	s.swing = a
}

func (s *Sequencer) SetVolume(v float64) {
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	s.volume = v
}

// Generate fills buffer with mixed layer output (additive)
func (s *Sequencer) Generate(buf []float64) {
	if !s.running {
		return
	}
	for i := range buf {
		// live span read — pending BPM applies mid-buffer at beats
		end := uint64(s.carry) + s.span
		effectiveStepLen := int64(end >> 32)
		if s.swing > 0 {
			so := int64(float64(s.samplesPerStep) * s.swing)
			if s.barStep%2 == 0 {
				effectiveStepLen += so
			} else {
				effectiveStepLen -= so
			}
		}

		if s.samplePos >= effectiveStepLen {
			s.samplePos, s.carry = 0, uint32(end)
			if s.barStep++; s.barStep >= s.meter.Steps() {
				s.barStep = 0
				s.barCount++
				s.applyPendingMeter()
			}
			if s.barStep%s.meter.Beat() == 0 {
				s.applyPendingBPM()
			}
			if s.barStep == 0 {
				s.harmony.advanceBar()
				// Reveals advance before transitions arm new ones, which then hold
				// their first bar as armed
				s.updateReveal()
				s.applyPendingTransitions()
				s.updateVariation()
				s.planPhrase()
				s.updateFill()
				s.updateMelodyGen()
			}
			s.triggerStep(s.step())
			s.publish()
		}

		var mix float64
		for si := range s.slots {
			mix += s.slots[si].sample() * s.gains[si] * s.slots[si].level()
		}
		if s.startGain < 1 {
			s.startGain += s.startInc
			if s.startGain > 1 {
				s.startGain = 1
			}
		}
		buf[i] += mix * s.volume * s.startGain
		s.samplePos++
	}
}

func (s *Sequencer) triggerStep(step int) {
	for si := range s.slots {
		s.slots[si].player().TriggerStep(step, s.samplesPerStep, s.harmony, s.stepRng)
	}
}

// startTransition puts id in the slot; returns false when the slot was silent. A
// drawn slot's change dates the rest a variation keeps.
func (s *Sequencer) startTransition(slot int, id PatternID, fade int) bool {
	if slot != 2 {
		s.swapBar = s.barCount
	}
	return s.slots[slot].begin(id, fade)
}

func (s *Sequencer) applyPendingTransitions() {
	for si := range s.slots {
		ss := &s.slots[si]
		p := ss.pending
		if p == nil || (p.targetBar >= 0 && p.targetBar > s.barCount) {
			continue
		}
		ss.pending = nil
		s.beginTransition(si, p.pattern, p.crossfadeSamples, p.reveal)
	}
}

// beginTransition swaps a slot now. The outgoing pattern's reveal runs until here,
// so a quantized request never leaves it frozen part-built for the rest of its bar.
// Reveal is requested explicitly; inferring it from the crossfade made build-ups
// tempo-dependent.
func (s *Sequencer) beginTransition(slot int, id PatternID, fade int, reveal bool) {
	ss := &s.slots[slot]
	ss.revealN = 0
	heard := ss.player().heard()
	if s.startTransition(slot, id, fade) && reveal {
		s.armReveal(ss, id, heard)
	}
}

func (s *Sequencer) updateReveal() {
	for si := range s.slots {
		ss := &s.slots[si]
		if ss.revealN == 0 {
			continue
		}
		pat := GetPattern(ss.activeID())
		if pat == nil {
			ss.revealN = 0
			continue
		}
		ss.revealN++
		if ss.revealN >= len(pat.Tracks) {
			ss.revealN = 0
			ss.player().SetMask(^uint32(0))
		} else {
			ss.player().SetMask((1 << uint(ss.revealN)) - 1)
		}
	}
}

// updateFill runs the slot-2 auto-fill: fill bar on the last bar of each phrase,
// previous pattern restored on the downbeat; skipped while auto-fill is off
// (SetAutoFill) or slot 2 has a change pending or a reveal running. The fill comes
// from the group and tier drawing, or the first group before any has.
func (s *Sequencer) updateFill() {
	if !s.autoFill {
		return
	}
	ss := &s.slots[2]
	if ss.pending != nil || ss.revealN > 0 {
		return
	}
	switch s.barCount % FillEveryBars {
	case FillEveryBars - 1:
		fills := s.arr.pool(max(s.group, 0), s.tier, RoleFill)
		if !ss.inFill && len(fills) > 0 {
			ss.fillSavedID = ss.activeID()
			ss.inFill = true
			s.startTransition(2, s.draw(fills, PatternSilence, true), s.beatFade())
		}
	case 0:
		if ss.inFill {
			ss.inFill = false
			s.startTransition(2, ss.fillSavedID, s.beatFade())
		}
	}
}

// updateVariation moves a held tier on at each phrase downbeat, once the drawn slots
// have rested VariationGapBars since anything changed them. After GroupPhrases in one
// group, every drawn slot moves together to another group covering the tier, behind
// the fill that closed the phrase; otherwise one drawn slot, melody, rhythm and bass
// in turn, swaps to another member of its pool, leaving one mid-transition alone.
func (s *Sequencer) updateVariation() {
	if s.barCount%PhraseBars != 0 || s.group < 0 {
		return
	}
	s.groupPhrases++
	if s.barCount-s.swapBar < VariationGapBars {
		return
	}
	if s.groupPhrases >= GroupPhrases {
		if g := s.otherGroup(s.tier); g >= 0 {
			s.setGroup(g)
			for _, slot := range drawnSlots {
				if s.slots[slot].drawn {
					s.setPattern(slot, s.draw(s.arr.pool(g, s.tier, Role(slot+1)), PatternSilence, true), s.beatFade(), false, false)
				}
			}
			return
		}
	}
	slot := drawnSlots[int(s.barCount/PhraseBars)%len(drawnSlots)]
	ss := &s.slots[slot]
	pool := s.arr.pool(s.group, s.tier, Role(slot+1))
	if !ss.drawn || len(pool) < 2 || ss.pending != nil || ss.fading() || ss.revealN > 0 {
		return
	}
	others := make([]PatternID, 0, len(pool)-1)
	for _, id := range pool {
		if id != ss.activeID() {
			others = append(others, id)
		}
	}
	s.startTransition(slot, s.draw(others, ss.activeID(), false), s.beatFade())
}

// planPhrase runs on a phrase's last bar. When its downbeat will move the melody to
// another motif, or every slot to another group, the melody rests through this bar:
// it fades out under the fill and the new idea enters alone on the one. A downbeat
// the variation gap holds still moves nothing, so the melody plays on into it. The
// planned draw lands as a pending change, which the downbeat's variation leaves alone.
func (s *Sequencer) planPhrase() {
	if s.barCount%PhraseBars != PhraseBars-1 || s.group < 0 {
		return
	}
	ss := &s.slots[1]
	if !ss.drawn || ss.pending != nil {
		return
	}
	next := s.barCount + 1
	if next-s.swapBar < VariationGapBars {
		return
	}
	switch {
	case s.groupPhrases+1 >= GroupPhrases && s.coversOther(s.tier):
	case drawnSlots[int(next/PhraseBars)%len(drawnSlots)] == 1:
		pool := s.arr.pool(s.group, s.tier, RoleMelody)
		if len(pool) < 2 {
			return
		}
		others := make([]PatternID, 0, len(pool)-1)
		for _, id := range pool {
			if id != ss.activeID() {
				others = append(others, id)
			}
		}
		id := s.draw(others, ss.activeID(), false)
		if motifOf(id) == motifOf(ss.activeID()) {
			return
		}
		ss.pending = &patternTransition{pattern: id, targetBar: next, crossfadeSamples: s.beatFade()}
	default:
		return
	}
	ss.begin(PatternSilence, s.samplesPerStep*s.meter.Steps())
}

// coversOther reports whether another group covers the tier, which is what a group
// move needs, without drawing one
func (s *Sequencer) coversOther(t Intensity) bool {
	for g := range s.arr.groups {
		if g != s.group && s.arr.covers(g, t) {
			return true
		}
	}
	return false
}

// beatFade lets the outgoing pattern's tails ring out over one beat, as a player
// would let a held chord go; the incoming one is at full level from its first hit
func (s *Sequencer) beatFade() int { return s.samplesPerStep * StepsPerBeat }

// otherGroup draws the group that covers the tier and this run has moved into
// least, the rng choosing among equals: never the current one, and the one before
// it only after the others as little visited, so every group plays before one
// returns; -1 if none
func (s *Sequencer) otherGroup(t Intensity) int {
	var others []int
	for g := range s.arr.groups {
		if g != s.group && s.arr.covers(g, t) {
			others = append(others, g)
		}
	}
	if len(others) == 0 {
		return -1
	}
	return least(s.rng, others, func(g int) uint32 {
		if g == s.lastGroup {
			return s.visits[g]<<1 | 1
		}
		return s.visits[g] << 1
	})
}

// setGroup moves the draws into group g; none (-1) forgets the one before as well
func (s *Sequencer) setGroup(g int) {
	s.lastGroup, s.group, s.groupPhrases = s.group, g, 0
	if g < 0 {
		s.lastGroup = -1
	} else {
		s.visits[g]++
	}
	s.groupPub.Store(int32(g))
}

// updateMelodyGen regenerates the generative lead once per bar while active
// Unquantized starts play nothing until the next bar seeds the lead
func (s *Sequencer) updateMelodyGen() {
	if s.slots[1].activeID() == PatternMelodyGen {
		s.gen.regenerate(int(s.barCount%PhraseBars), s.stepRng)
	}
}

// SetPattern places a pattern explicitly, which phrase variation then leaves alone
func (s *Sequencer) SetPattern(slot int, p PatternID, crossfadeSamples int, quantize bool) {
	if slot >= 0 && slot < MusicSlots {
		s.slots[slot].drawn = false
	}
	s.setPattern(slot, p, crossfadeSamples, quantize, false)
}

// setPattern schedules or applies a slot transition; reveal requests the
// per-bar track build-up on the incoming pattern
func (s *Sequencer) setPattern(slot int, p PatternID, fade int, quantize, reveal bool) {
	if slot < 0 || slot >= MusicSlots {
		return
	}
	ss := &s.slots[slot]
	if !quantize {
		ss.pending = nil
		s.beginTransition(slot, p, fade, reveal)
		s.publish()
		return
	}
	ss.pending = &patternTransition{
		pattern: p, targetBar: s.nextBoundary(slot), crossfadeSamples: fade, reveal: reveal,
	}
}

// nextBoundary is the bar a quantized change lands on: the next bar, or for the
// melody the next downbeat of its pattern's cycle, so a theme is heard through
func (s *Sequencer) nextBoundary(slot int) int64 {
	cycle := int64(1)
	if slot == 1 {
		if pat := GetPattern(s.slots[slot].activeID()); pat != nil {
			cycle = int64(max(pat.Steps/s.meter.Steps(), 1))
		}
	}
	return s.meterBar + ((s.barCount-s.meterBar)/cycle+1)*cycle
}

// armReveal masks the incoming pattern to as many tracks as the outgoing one was
// sounding, at least one, and updateReveal admits one more per bar: a build-up only
// ever adds to what played before it. A silent-source start has nothing to build from.
func (s *Sequencer) armReveal(ss *slotState, id PatternID, heard int) {
	pat := GetPattern(id)
	if pat == nil {
		return
	}
	if n := max(heard, 1); n < len(pat.Tracks) {
		ss.revealN = n
		ss.player().SetMask(1<<n - 1)
	}
}

// SetMask sounds only the tracks mask sets of pattern id in a slot: at once when the
// slot plays it, ending its reveal, and whenever it begins there, until the next mask
func (s *Sequencer) SetMask(slot int, id PatternID, mask uint32) {
	if slot < 0 || slot >= MusicSlots {
		return
	}
	ss := &s.slots[slot]
	ss.maskID, ss.mask = id, mask
	if ss.activeID() == id {
		ss.revealN = 0
		ss.player().SetMask(mask)
	}
}

func (s *Sequencer) SetSlotMuted(slot int, muted bool) {
	if slot >= 0 && slot < MusicSlots {
		s.slots[slot].muted = muted
	}
}

func (s *Sequencer) SetHarmonyCfg(root int, scale ScaleID, prog []int) {
	s.harmony.set(root, scale, prog)
}

// TriggerNote routes external MIDI note requests to the melody slot pool
func (s *Sequencer) TriggerNote(note int, velocity float64, durationSamples int, instr InstrumentType) {
	s.slots[1].player().TriggerNoteMIDI(note, velocity, durationSamples, instr)
}

func (s *Sequencer) Start() {
	if !s.running {
		s.running = true
		s.triggerStep(0)
		s.publish()
		// master fade-in — patterns enter at full internal gain (no
		// equal-power-from-silence attenuation), the bus rides up under them
		s.startGain = 0
		s.startInc = 1.0 / (MusicStartFadeIn.Seconds() * float64(AudioSampleRate))
	}
}

func (s *Sequencer) Stop()           { s.running = false }
func (s *Sequencer) IsRunning() bool { return s.running }

func (s *Sequencer) Reset() {
	s.running = false
	s.barStep, s.samplePos, s.carry, s.barCount, s.meterBar, s.swapBar = 0, 0, 0, 0, 0, 0
	s.pendingBPM, s.meterPending = 0, false
	s.harmony.reset()
	s.tier = IntensityCalm
	for si := range s.slots {
		s.slots[si].reset()
	}
	s.setGroup(-1)
	s.publish()
}

// SetIntensity draws the tier's rhythm, melody and bass from the current group's
// pools, moving to another group only when this one does not cover the tier. A slot
// already sounding its draw keeps playing, rather than restarting under a crossfade
// and a reveal that would strip it back to one track; the bass keeps playing
// whenever the tier's pool still holds it, since it is what the group is.
func (s *Sequencer) SetIntensity(t Intensity, crossfadeSamples int, quantize, reveal bool) {
	if t < 0 || t >= IntensityCount {
		return
	}
	s.tier = t
	if !s.arr.covers(s.group, t) {
		if g := s.otherGroup(t); g >= 0 {
			s.setGroup(g)
		}
	}
	for _, slot := range drawnSlots {
		ss := &s.slots[slot]
		ss.drawn = true
		pool := s.arr.pool(s.group, t, Role(slot+1))
		id := ss.activeID()
		if slot != slotBass || !slices.Contains(pool, id) {
			id = s.draw(pool, id, true)
		}
		if id != ss.activeID() {
			s.setPattern(slot, id, crossfadeSamples, quantize, reveal)
		} else {
			ss.pending = nil
		}
	}
}

// draw picks from a pool by what has played least this run, the rng choosing among
// equals: first the theme, a motif's members here or a pattern that names none,
// then that theme's member, so a held tier works through its ideas before one
// repeats however many patterns each has. Among members that share like's motif
// when same, or do not when not, while any do. One candidate costs no rng.
func (s *Sequencer) draw(pool []PatternID, like PatternID, same bool) PatternID {
	if m := motifOf(like); m != "" {
		kin := make([]PatternID, 0, len(pool))
		for _, id := range pool {
			if (motifOf(id) == m) == same {
				kin = append(kin, id)
			}
		}
		if len(kin) > 0 {
			pool = kin
		}
	}
	if len(pool) == 0 {
		return PatternSilence
	}
	theme := func(a, b PatternID) bool {
		m := motifOf(a)
		return a == b || m != "" && m == motifOf(b)
	}
	heads := make([]PatternID, 0, len(pool))
	for i, id := range pool {
		if !slices.ContainsFunc(pool[:i], func(o PatternID) bool { return theme(id, o) }) {
			heads = append(heads, id)
		}
	}
	head := least(s.rng, heads, func(id PatternID) (n uint32) {
		for _, o := range pool {
			if theme(id, o) {
				n += s.plays[o]
			}
		}
		return n
	})
	members := make([]PatternID, 0, len(pool))
	for _, id := range pool {
		if theme(head, id) {
			members = append(members, id)
		}
	}
	id := least(s.rng, members, func(id PatternID) uint32 { return s.plays[id] })
	s.plays[id]++
	return id
}

// least is the one of xs with the smallest count, the rng choosing among equals
func least[T any](rng *rand.Rand, xs []T, count func(T) uint32) T {
	low, n := ^uint32(0), 0
	for _, x := range xs {
		switch c := count(x); {
		case c < low:
			low, n = c, 1
		case c == low:
			n++
		}
	}
	k := 0
	if n > 1 {
		k = rng.IntN(n)
	}
	for _, x := range xs {
		if count(x) == low {
			if k == 0 {
				return x
			}
			k--
		}
	}
	return xs[0]
}

func motifOf(id PatternID) string {
	if p := GetPattern(id); p != nil {
		return p.Motif
	}
	return ""
}

// ReloadPattern re-resolves any player holding id after the registry replaced
// the pattern. Mixer-goroutine confined.
func (s *Sequencer) ReloadPattern(id PatternID) {
	for si := range s.slots {
		ss := &s.slots[si]
		for i := range ss.players {
			if ss.ids[i] == id && ss.players[i].patternData != nil {
				ss.players[i].refresh(id)
			}
		}
	}
	// melodyGen writes into the registered Pattern's lead track in place, so a
	// replacement leaves it holding the superseded struct.
	if id == PatternMelodyGen && s.gen != nil {
		s.gen.pat = GetPattern(id)
	}
}

// publish exports the playhead and the per-slot sounding pattern. Separate
// atomics: a reader can pair a step from before a transition with a pattern from
// after it. That is skew in a readout, not a property anything depends on.
func (s *Sequencer) publish() {
	s.pos.Store(uint64(s.barCount)<<32 | uint64(s.step())&0x7fffffff)
	for si := range s.slots {
		s.slotPat[si].Store(int32(s.slots[si].activeID()))
	}
}
