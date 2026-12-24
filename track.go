package audio

import (
	"math/bits"
	"math/rand/v2"
)

// pendingTrig is a humanization-delayed event awaiting its fire sample
type pendingTrig struct {
	wait int
	note VoiceParams
}

// PatternPlayer plays one Pattern layer; mixer-goroutine confined.
// Crossfading between patterns is owned by the sequencer's slot A/B pair;
// a player has no fade-in of its own, so SetPattern leaves voice tails ringing.
type PatternPlayer struct {
	patternData *Pattern
	mask        uint32
	serial      uint64 // monotonic trigger counter for voice age

	// 2-voice round-robin per drum — retrigger rings out on the sibling
	drums  [InstrumentCount][2]*DrumVoice
	drumRR [InstrumentCount]uint8

	tonal         [MaxPolyphony]*TonalVoice
	stealStrategy VoiceStealStrategy

	// what sounds, in the pools' order (gather): the drums by their pairs, whose
	// two add up first
	hits  []*[2]*DrumVoice
	notes []*TonalVoice

	// fixed-size micro-timing scheduler; allocation-free
	pend  [MaxPendingTrigs]pendingTrig
	pendN int
	kit   *kit // the instruments the player sounds through, and which of them sound
}

func NewPatternPlayer(k *kit) *PatternPlayer {
	p := &PatternPlayer{mask: ^uint32(0), stealStrategy: StealLowest, kit: k,
		hits: make([]*[2]*DrumVoice, 0, DrumCount), notes: make([]*TonalVoice, 0, MaxPolyphony)}
	for i := range DrumCount {
		p.drums[i][0] = NewDrumVoice(k, i)
		p.drums[i][1] = NewDrumVoice(k, i)
	}
	for i := range p.tonal {
		p.tonal[i] = NewTonalVoice(k)
	}
	return p
}

// TriggerStep fires all events at the step position, applying humanization
func (p *PatternPlayer) TriggerStep(step, samplesPerStep int, h *harmony, rng *rand.Rand) {
	pat := p.patternData
	if pat == nil || pat.Steps <= 0 {
		return
	}
	local := step % pat.Steps

	for ti := range pat.Tracks {
		if p.mask&(1<<uint(ti)) == 0 {
			continue
		}
		tr := &pat.Tracks[ti]
		if !p.kit.sounds(tr.Instr) {
			continue
		}
		for _, ev := range tr.Events {
			if ev.Pos != local {
				continue
			}
			if ev.Prob > 0 && ev.Prob < 1 && rng.Float64() > ev.Prob {
				continue
			}

			vel := ev.Vel
			delay := 0
			if tr.Humanize > 0 {
				vel += (rng.Float64()*2 - 1) * HumanizeVelJitter * tr.Humanize
				vel = min(max(vel, 0.05), 1.0)
				if tr.Instr != InstrKick { // kick anchors the grid: no lag
					delay = rng.IntN(int(tr.Humanize*HumanizeMaxDelaySamples) + 1)
				}
			}
			if ev.Late > 0 {
				// a wait of w fires on the w-th sample from this one: 1 is now
				delay = max(delay, 1) + LateSamples(ev.Late, samplesPerStep)
			}

			note := VoiceParams{Velocity: vel, Duration: hitSamples(ev.Length), Instrument: tr.Instr}
			if !tr.Instr.IsDrum() {
				// the start pitch through the harmony, the glide on top of it
				note.Note = h.resolve(ev.Deg, ev.Oct, ev.Acc, tr.FollowChord)
				note.Duration = max(ev.Dur, 1) * samplesPerStep
				note.Bend, note.BendAt = ev.Bend, ev.BendAt
			}
			if delay > 0 {
				p.schedule(note, delay)
			} else {
				p.fire(note)
			}
		}
	}
}

func (p *PatternPlayer) schedule(note VoiceParams, wait int) {
	if p.pendN >= len(p.pend) {
		p.fire(note) // ring full: fire on-grid rather than drop
		return
	}
	p.pend[p.pendN] = pendingTrig{wait: wait, note: note}
	p.pendN++
}

func (p *PatternPlayer) fire(note VoiceParams) {
	if note.Instrument.IsDrum() {
		p.triggerDrum(note)
		return
	}
	p.trigger(note)
}

// gather lists what sounds, as a voice starts and once one has ended, so that a
// sample asks no idle voice; in the pools' order, so it adds up to the same bits
func (p *PatternPlayer) gather() {
	p.hits, p.notes = p.hits[:0], p.notes[:0]
	for i := range DrumCount {
		if d := &p.drums[i]; d[0].Active() || d[1].Active() {
			p.hits = append(p.hits, d)
		}
	}
	for _, v := range p.tonal {
		if v.Active() {
			p.notes = append(p.notes, v)
		}
	}
}

func (p *PatternPlayer) triggerDrum(note VoiceParams) {
	instr := note.Instrument
	idx := p.drumRR[instr] & 1
	// Prefer an idle sibling so the ringing hit completes (declick)
	if p.drums[instr][idx].Active() && !p.drums[instr][idx^1].Active() {
		idx ^= 1
	}
	p.drums[instr][idx].Trigger(note)
	p.drumRR[instr] = (idx + 1) & 1
	p.gather()
}

// TriggerNoteMIDI triggers a tonal note directly, as an external request does
func (p *PatternPlayer) TriggerNoteMIDI(midi int, vel float64, durSamples int, instr InstrumentType) {
	p.trigger(VoiceParams{Note: midi, Velocity: vel, Duration: durSamples, Instrument: instr})
}

func (p *PatternPlayer) trigger(note VoiceParams) {
	v := p.allocateVoice(note.Note)
	if v == nil {
		return
	}
	v.Trigger(note)
	p.serial++
	v.serial = p.serial // age stamp, survives Trigger
	p.gather()
}

func (p *PatternPlayer) allocateVoice(note int) *TonalVoice {
	for _, v := range p.tonal {
		if !v.Active() {
			return v
		}
	}
	switch p.stealStrategy {
	case StealSameNote:
		for _, v := range p.tonal {
			if v.Note() == note {
				return v
			}
		}
		return nil

	case StealQuietest:
		var victim *TonalVoice
		lowest := 2.0
		for _, v := range p.tonal {
			w := v.EnvLevel() * v.velocity
			if v.releasing {
				w *= 0.25 // tails are the cheapest to lose
			}
			if w < lowest {
				lowest, victim = w, v
			}
		}
		return victim

	case StealLowest:
		// NOTE: oldest or lowest envelope level?
		var victim *TonalVoice
		oldest := ^uint64(0)
		for _, v := range p.tonal {
			if v.releasing && v.serial < oldest {
				oldest, victim = v.serial, v
			}
		}
		if victim != nil {
			return victim
		}
		for _, v := range p.tonal {
			if v.serial < oldest {
				oldest, victim = v.serial, v
			}
		}
		return victim

	default:
		return nil
	}
}

// Sample advances the micro-timing scheduler and returns the mixed layer output
func (p *PatternPlayer) Sample() float64 {
	for i := 0; i < p.pendN; {
		p.pend[i].wait--
		if p.pend[i].wait <= 0 {
			t := p.pend[i]
			p.pendN--
			p.pend[i] = p.pend[p.pendN]
			p.fire(t.note)
			continue
		}
		i++
	}

	var sum float64
	ended := false
	for _, d := range p.hits {
		sum += d[0].Sample() + d[1].Sample()
		ended = ended || !d[0].Active() && !d[1].Active()
	}
	for _, v := range p.notes {
		sum += v.Sample()
		ended = ended || !v.Active()
	}
	if ended {
		p.gather()
	}
	return sum
}

// SetPattern swaps pattern data; gain handling lives in the sequencer slot
func (p *PatternPlayer) SetPattern(id PatternID) {
	p.patternData = GetPattern(id)
	p.mask = ^uint32(0)
	p.pendN = 0
}

func (p *PatternPlayer) SetMask(mask uint32) { p.mask = mask }

// heard counts the tracks this player sounds; a reveal mask is a prefix
func (p *PatternPlayer) heard() int {
	if p.patternData == nil {
		return 0
	}
	return min(len(p.patternData.Tracks), bits.OnesCount32(p.mask))
}

func (p *PatternPlayer) Reset() {
	p.patternData = nil
	p.mask = ^uint32(0)
	p.pendN = 0
	for i := range DrumCount {
		p.drums[i][0].Reset()
		p.drums[i][1].Reset()
	}
	for _, v := range p.tonal {
		v.Reset()
	}
	p.gather()
}

// refresh re-resolves the pattern pointer after a registry replacement, leaving
// mask and pending triggers alone — unlike SetPattern, which resets both and
// would clobber an in-flight reveal.
func (p *PatternPlayer) refresh(id PatternID) { p.patternData = GetPattern(id) }
