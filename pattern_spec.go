package audio

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// PatternSpecFile is the root of a music TOML document, the authoring face of
// Pattern/Track/Step. Pattern is the render form, its Instr an InstrumentType the
// mixer goroutine reads per event; PatternDef names its Instr and tags every field,
// so the key space survives enum reordering. Conversion is lossless both ways except
// for PatternID, which is process-local and assigned at registration.
type PatternSpecFile struct {
	Pattern []*PatternDef `toml:"pattern"`
	Song    []*SongDef    `toml:"song,omitempty"`
}

// PatternDef is one authored pattern. Role, Groups and Tiers place it in the drawn
// arrangement; see Pattern.
type PatternDef struct {
	Name   string     `toml:"name"`
	Desc   string     `toml:"desc,omitempty"`
	Steps  int        `toml:"steps"`
	Meter  string     `toml:"meter,omitempty"`  // its bars' time signature, 4/4 when absent
	Role   string     `toml:"role,omitempty"`   // rhythm, melody, fill or bass
	Groups []string   `toml:"groups,omitempty"` // none joins every group
	Tiers  []string   `toml:"tiers,omitempty"`  // intensity names it is drawn at
	Motif  string     `toml:"motif,omitempty"`  // the idea this pattern is a weight of
	Track  []TrackDef `toml:"track"`
}

// TrackDef is one instrument lane.
type TrackDef struct {
	Instr       string    `toml:"instr"`
	Desc        string    `toml:"desc,omitempty"`
	FollowChord bool      `toml:"follow_chord,omitempty"`
	Humanize    float64   `toml:"humanize,omitempty"` // 0 = quantized
	Event       []StepDef `toml:"event"`
}

// StepDef is one trigger. Pos and Vel are always emitted: position 0 is the
// downbeat and must round-trip, and an omitted velocity reads as silence.
type StepDef struct {
	Pos  int     `toml:"pos"`
	Vel  float64 `toml:"vel"`
	Deg  int     `toml:"deg,omitempty"`  // scale degree, tonal only
	Oct  int     `toml:"oct,omitempty"`  // octave offset, tonal only
	Acc  int     `toml:"acc,omitempty"`  // semitones off the degree, tonal only
	Dur  int     `toml:"dur,omitempty"`  // steps; 0 = 1
	Prob float64 `toml:"prob,omitempty"` // 0 or 1 = always
	// semitones the pitch reaches by the step's end, and the share of its length
	// before the glide begins: 0 the whole, 0.75 a scoop at its end; tonal only
	Bend   float64 `toml:"bend,omitempty"`
	BendAt float64 `toml:"bend_at,omitempty"`
	Late   float64 `toml:"late,omitempty"`   // the share of a step the onset sounds after pos
	Length float64 `toml:"length,omitempty"` // seconds a drum's hit sounds; 0 = its whole sound
}

// Signature is the pattern's meter, 4/4 when unnamed or unread
func (d *PatternDef) Signature() Meter {
	m, _ := ParseMeter(d.Meter)
	return m
}

// Pattern converts an authored def to the render form, validating on the way.
// The result is safe to hand to the mixer goroutine.
func (d *PatternDef) Pattern() (*Pattern, error) {
	if d == nil {
		return nil, errors.New("pattern: nil definition")
	}
	if d.Name == "" {
		return nil, errors.New("pattern: empty name")
	}
	p := &Pattern{Name: d.Name, Desc: d.Desc, Steps: d.Steps, Groups: slices.Clone(d.Groups), Motif: d.Motif}
	m, err := ParseMeter(d.Meter)
	if err != nil {
		return nil, fmt.Errorf("pattern %q: %w", d.Name, err)
	}
	p.Meter = m
	role := slices.Index(roleNames[:], d.Role)
	if role < 0 {
		return nil, fmt.Errorf("pattern %q: unknown role %q", d.Name, d.Role)
	}
	p.Role = Role(role)
	for _, n := range d.Tiers {
		t := slices.IndexFunc(intensities(), func(i Intensity) bool { return i.String() == n })
		if t < 0 {
			return nil, fmt.Errorf("pattern %q: unknown tier %q", d.Name, n)
		}
		p.Tiers |= 1 << t
	}
	for i := range d.Track {
		td := &d.Track[i]
		instr, ok := InstrumentByName(td.Instr)
		if !ok {
			return nil, fmt.Errorf("pattern %q: track %d: unknown instrument %q", d.Name, i, td.Instr)
		}
		tr := Track{
			Instr:       instr,
			Desc:        td.Desc,
			FollowChord: td.FollowChord,
			Humanize:    td.Humanize,
		}
		if n := len(td.Event); n > 0 {
			tr.Events = make([]Step, n)
			for j := range td.Event {
				e := &td.Event[j]
				tr.Events[j] = Step{Pos: e.Pos, Vel: e.Vel, Deg: e.Deg, Oct: e.Oct, Acc: e.Acc, Dur: e.Dur, Prob: e.Prob, Bend: e.Bend, BendAt: e.BendAt, Late: e.Late, Length: e.Length}
			}
		}
		p.Tracks = append(p.Tracks, tr)
	}
	if err := ValidatePattern(p); err != nil {
		return nil, err
	}
	return p, nil
}

// Def converts the render form back for marshaling or editing. ID is not
// represented: it is assigned at registration.
func (p *Pattern) Def() *PatternDef {
	if p == nil {
		return nil
	}
	d := &PatternDef{Name: p.Name, Desc: p.Desc, Steps: p.Steps, Meter: p.Meter.Doc(), Role: p.Role.String(), Groups: slices.Clone(p.Groups), Motif: p.Motif}
	for _, t := range intensities() {
		if p.Tiers&(1<<t) != 0 {
			d.Tiers = append(d.Tiers, t.String())
		}
	}
	for i := range p.Tracks {
		tr := &p.Tracks[i]
		td := TrackDef{
			Instr:       InstrumentName(tr.Instr),
			Desc:        tr.Desc,
			FollowChord: tr.FollowChord,
			Humanize:    tr.Humanize,
		}
		if n := len(tr.Events); n > 0 {
			td.Event = make([]StepDef, n)
			for j := range tr.Events {
				e := &tr.Events[j]
				td.Event[j] = StepDef{Pos: e.Pos, Vel: e.Vel, Deg: e.Deg, Oct: e.Oct, Acc: e.Acc, Dur: e.Dur, Prob: e.Prob, Bend: e.Bend, BendAt: e.BendAt, Late: e.Late, Length: e.Length}
			}
		}
		d.Track = append(d.Track, td)
	}
	return d
}

// ValidatePattern rejects anything that could panic, stall, or produce a runaway
// voice on the mixer goroutine. It runs on the render form, so it covers both TOML
// loading and in-memory construction by an editor. An empty Name is permitted, as
// RegisterPattern allows anonymous patterns; PatternDef.Pattern requires one,
// because a TOML pattern with no name cannot be overridden or referenced.
func ValidatePattern(p *Pattern) error {
	if p == nil {
		return errors.New("pattern: nil")
	}
	e := func(f string, a ...any) error {
		return fmt.Errorf("pattern %q: "+f, append([]any{p.Name}, a...)...)
	}
	if len(p.Name) > MaxPatternNameLen || strings.ContainsAny(p.Name, "\x00\n\r\t") {
		return e("invalid name")
	}
	if p.Steps <= 0 || p.Steps > MaxPatternLen {
		return e("steps %d outside [1,%d]", p.Steps, MaxPatternLen)
	}
	if err := p.Meter.check(); err != nil {
		return e("%v", err)
	}
	if len(p.Tracks) > MaxPatternTracks {
		return e("%d tracks, want at most %d", len(p.Tracks), MaxPatternTracks)
	}
	if p.Role >= roleCount || p.Tiers >= 1<<IntensityCount {
		return e("role %d or tiers %#x out of range", p.Role, p.Tiers)
	}
	if len(p.Motif) > MaxPatternNameLen || strings.ContainsAny(p.Motif, "\x00\n\r\t") {
		return e("invalid motif %q", p.Motif)
	}
	for _, g := range p.Groups {
		if g == "" || len(g) > MaxPatternNameLen || strings.ContainsAny(g, "\x00\n\r\t") {
			return e("invalid group %q", g)
		}
	}
	var late [MaxPatternLen]int // the late onsets at each step, every track's
	for i := range p.Tracks {
		tr := &p.Tracks[i]
		if !instrumentKnown(tr.Instr) {
			return e("track %d: instrument %d out of range", i, tr.Instr)
		}
		// TriggerStep computes rng.IntN(int(Humanize*HumanizeMaxDelaySamples)+1).
		// A negative Humanize makes that argument non-positive, which panics —
		// on the mixer goroutine, from data that came off disk.
		if !finite(tr.Humanize) || tr.Humanize < 0 || tr.Humanize > 1 {
			return e("track %d: humanize %v outside [0,1]", i, tr.Humanize)
		}
		if len(tr.Events) > MaxPatternEvents {
			return e("track %d: %d events, want at most %d", i, len(tr.Events), MaxPatternEvents)
		}
		for j := range tr.Events {
			ev := &tr.Events[j]
			if ev.Pos < 0 || ev.Pos >= p.Steps {
				return e("track %d event %d: pos %d outside [0,%d)", i, j, ev.Pos, p.Steps)
			}
			if !finite(ev.Vel) || ev.Vel < 0 || ev.Vel > 1 {
				return e("track %d event %d: vel %v outside [0,1]", i, j, ev.Vel)
			}
			if !finite(ev.Prob) || ev.Prob < 0 || ev.Prob > 1 {
				return e("track %d event %d: prob %v outside [0,1]", i, j, ev.Prob)
			}
			if ev.Dur < 0 || ev.Dur > MaxPatternLen {
				return e("track %d event %d: dur %d outside [0,%d]", i, j, ev.Dur, MaxPatternLen)
			}
			if err := StepPitchBounds(ev.Deg, ev.Oct, ev.Acc); err != nil {
				return e("track %d event %d: %v", i, j, err)
			}
			if !finite(ev.Bend) || math.Abs(ev.Bend) > MaxStepBend || !finite(ev.BendAt) || ev.BendAt < 0 || ev.BendAt >= 1 {
				return e("track %d event %d: bend %v outside ±%d or bend_at %v outside [0,1)", i, j, ev.Bend, MaxStepBend, ev.BendAt)
			}
			if !finite(ev.Late) || ev.Late < 0 || ev.Late >= 1 {
				return e("track %d event %d: late %v outside [0,1)", i, j, ev.Late)
			}
			if !finite(ev.Length) || ev.Length < 0 || ev.Length > MaxSoundDuration {
				return e("track %d event %d: length %v outside [0,%v]", i, j, ev.Length, MaxSoundDuration)
			}
			if ev.Late > 0 {
				late[ev.Pos]++
			}
		}
	}
	// a late onset waits in its player's ring of MaxPendingTrigs, which fires
	// on the grid what would overflow it: a step holds no more than it keeps
	for pos, n := range late {
		if n > MaxPendingTrigs {
			return e("step %d: %d late onsets, want at most %d", pos, n, MaxPendingTrigs)
		}
	}
	return nil
}

// StepPitchBounds holds a step's degree, octave and accidental to the ranges a
// pattern allows
func StepPitchBounds(deg, oct, acc int) error {
	switch {
	case deg < -MaxStepDegree || deg > MaxStepDegree:
		return fmt.Errorf("deg %d outside [%d,%d]", deg, -MaxStepDegree, MaxStepDegree)
	case oct < MinStepOctave || oct > MaxStepOctave:
		return fmt.Errorf("oct %d outside [%d,%d]", oct, MinStepOctave, MaxStepOctave)
	case acc < -MaxStepAccidental || acc > MaxStepAccidental:
		return fmt.Errorf("acc %d outside [%d,%d]", acc, -MaxStepAccidental, MaxStepAccidental)
	}
	return nil
}

// intensities lists the tiers in order, the names a pattern's tiers key uses
func intensities() []Intensity {
	out := make([]Intensity, IntensityCount)
	for i := range out {
		out[i] = Intensity(i)
	}
	return out
}
