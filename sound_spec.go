package audio

import "slices"

// SoundSpecFile is the root of a sound TOML document: the sounds, and the voices
// the tonal instruments play. The loaders return one with its includes flattened.
type SoundSpecFile struct {
	Include []string    `toml:"include,omitempty"`
	Sound   []*SoundDef `toml:"sound,omitempty"`
	Voice   []*VoiceDef `toml:"voice,omitempty"`
}

// SoundDef is one renderable sound, registered by Name: a later definition
// replaces an earlier one whole, in place, keeping its SoundID. In a spec,
// times are seconds, frequencies Hz and gains linear; a field at zero is unset
// and takes the neutral default its comment names; and what has an order is an
// array, never a map, so Marshal, which sorts keys, writes the same sound.
type SoundDef struct {
	Name string `toml:"name"`

	// Desc is an annotation every writer keeps: a save keeps the comment above
	// an entry and loses one inside it, and Marshal keeps none.
	Desc string `toml:"desc,omitempty"`
	// Duration is the master buffer length. 0 derives it from the layers as
	// max(offset+length), which then requires every layer to set length.
	Duration float64 `toml:"duration,omitempty"`
	// Norm is the peak-normalization target; 0 = 0.9. Ignored when Raw.
	Norm float64 `toml:"norm,omitempty"`
	// Raw skips peak normalization; levels become the spec's responsibility.
	Raw bool `toml:"raw,omitempty"`
	// FixedLength pins every time value against SoundShape.Length and the
	// length variant walk. Pitch still varies.
	FixedLength bool `toml:"fixed_length,omitempty"`
	// Loop renders one take at the spec's own pitch and length that repeats
	// without a seam, its tail folded into its head over LoopSeam: what a drone
	// holds. A rate that fits the duration a whole number of times comes round whole.
	Loop bool `toml:"loop,omitempty"`

	// Variants is the pre-rendered take count; 0 = SoundVariants.
	Variants int `toml:"variants,omitempty"`
	// PitchWalk / LengthWalk are peak-to-peak deviation across the variant
	// set; 0 = SoundPitchWalk / SoundLengthWalk.
	PitchWalk  float64 `toml:"pitch_walk,omitempty"`
	LengthWalk float64 `toml:"length_walk,omitempty"`
	// Velocities, ascending in (0,1], render a drum's variants once a velocity:
	// a hit plays the layer nearest its own. Empty renders full velocity alone.
	Velocities []float64 `toml:"velocities,omitempty"`

	Chain []Proc  `toml:"chain,omitempty"` // master chain, pre-normalization
	Bus   []Bus   `toml:"bus,omitempty"`
	Layer []Layer `toml:"layer"`
}

// Layer is one source through one processor chain, mixed into a bus.
type Layer struct {
	Name   string  `toml:"name,omitempty"`   // target for a later ref source
	Bus    string  `toml:"bus,omitempty"`    // "" = master
	Gain   float64 `toml:"gain,omitempty"`   // 0 = 1.0
	Offset float64 `toml:"offset,omitempty"` // seconds into the target buffer
	Length float64 `toml:"length,omitempty"` // 0 = duration - offset
	// VelGain scales the gain by velocity to this power; Stroke by 1+stroke·u,
	// u in [-1,1] where a variant's stroke lands
	VelGain float64 `toml:"vel_gain,omitempty"`
	Stroke  float64 `toml:"stroke,omitempty"`
	Source  Source  `toml:"source"`
	Chain   []Proc  `toml:"chain,omitempty"`
}

// Bus is an intermediate sum with its own chain. Buses form a tree rooted at
// master; To names the parent. Required only when a nonlinear processor must
// see a partial sum.
type Bus struct {
	Name   string  `toml:"name"`
	To     string  `toml:"to,omitempty"` // "" = master
	Gain   float64 `toml:"gain,omitempty"`
	Offset float64 `toml:"offset,omitempty"`
	Chain  []Proc  `toml:"chain,omitempty"`
}

// Source is the tagged union of signal generators. Fields are shared across
// kinds where they mean the same thing; unrelated fields are rejected at load.
// Its frequencies always follow the pitch variance, a Proc's only under
// track_pitch.
type Source struct {
	Kind string `toml:"kind"` // osc sweep fm noise impulse burst ref silence
	Wave string `toml:"wave,omitempty"`

	Freq    float64 `toml:"freq,omitempty"`
	FreqEnd float64 `toml:"freq_end,omitempty"` // sweep; 0 = Freq
	Curve   string  `toml:"curve,omitempty"`    // lin (default) | exp
	CurveK  float64 `toml:"curve_k,omitempty"`  // exp decay rate; 0 = 8

	VelTrack float64 `toml:"vel_track,omitempty"` // osc, sweep: the start frequency scales by velocity to this power

	Ratio      float64 `toml:"ratio,omitempty"`    // fm: modulator = Freq*Ratio
	ModFreq    float64 `toml:"mod_freq,omitempty"` // fm: absolute, overrides Ratio
	Index      float64 `toml:"index,omitempty"`
	IndexEnd   float64 `toml:"index_end,omitempty"`   // read only with IndexCurve
	IndexCurve string  `toml:"index_curve,omitempty"` // "" = constant index

	Density float64 `toml:"density,omitempty"` // impulse: P(spike) per sample

	Burst   *Burst `toml:"burst,omitempty"`
	Vibrato *LFO   `toml:"vibrato,omitempty"`

	Ref string `toml:"ref,omitempty"` // ref: name of an earlier layer
}

// Burst is a train of enveloped noise bursts.
type Burst struct {
	Count     int     `toml:"count,omitempty"`
	Len       float64 `toml:"len,omitempty"`
	Gap       float64 `toml:"gap,omitempty"`
	Tau       float64 `toml:"tau,omitempty"`        // per-burst decay; 0 = flat
	Decay     float64 `toml:"decay,omitempty"`      // amplitude drop per burst
	Jitter    float64 `toml:"jitter,omitempty"`     // gap randomization 0..1
	AmpJitter float64 `toml:"amp_jitter,omitempty"` // amplitude randomization 0..1
}

// LFO drives vibrato. Phase is in cycles: 0.25 makes the sine a cosine.
type LFO struct {
	Rate  float64 `toml:"rate,omitempty"`
	Depth float64 `toml:"depth,omitempty"`
	Phase float64 `toml:"phase,omitempty"`
}

// Proc is the tagged union of in-place buffer processors.
type Proc struct {
	Kind string `toml:"kind"` // lp hp bp sweepbp ar decay am ringmod shape clip gain eq

	Freq       float64 `toml:"freq,omitempty"`
	FreqEnd    float64 `toml:"freq_end,omitempty"` // sweepbp
	Q          float64 `toml:"q,omitempty"`        // 0 = 0.707
	TrackPitch bool    `toml:"track_pitch,omitempty"`

	Attack  float64 `toml:"attack,omitempty"`
	Release float64 `toml:"release,omitempty"`
	Tau     float64 `toml:"tau,omitempty"` // decay time constant

	Rate  float64 `toml:"rate,omitempty"`
	Depth float64 `toml:"depth,omitempty"`
	Phase float64 `toml:"phase,omitempty"`

	Drive  float64 `toml:"drive,omitempty"`
	Amount float64 `toml:"amount,omitempty"` // gain; 0 = 1.0

	// VelTrack scales a filter's frequency, a decay's tau or a shaper's drive by
	// velocity to this power; Stroke scales it by 1+stroke·u, as Layer.Stroke
	VelTrack float64 `toml:"vel_track,omitempty"`
	Stroke   float64 `toml:"stroke,omitempty"`

	// Bands is an eq's curve, a gain at each band's centre, ascending: smooth
	// between the centres on a log axis and flat past the outer ones
	Bands []Band `toml:"bands,omitempty"`
}

// Band is one point of an eq's curve, its gain in dB at its centre in Hz
type Band struct {
	Freq float64 `toml:"freq"`
	DB   float64 `toml:"db"`
}

// Spec bounds. A spec is untrusted input from disk: these cap load-time
// structure and total render cost so Start cannot be stalled or OOMed.
const (
	MaxSoundDuration = 10.0
	MaxSoundLayers   = 32
	MaxSoundBuses    = 8
	MaxSoundChain    = 16
	MaxEQBands       = 32
	MaxEQDB          = 48 // an eq band's gain either way
	MaxSoundVariants = 8
	MaxSoundVelocity = 4 // velocity layers
	MaxSoundNameLen  = 64
	MaxSoundIncludes = 32
	MaxIncludeDepth  = 8

	// maxRenderOps bounds sum(samples * (1+len(chain))) across every sound and
	// variant. ~67M sample-ops, roughly 4x the built-in set.
	maxRenderOps = 1 << 26
)

func (d *SoundDef) totalSeconds() float64 {
	if d.Duration > 0 {
		return d.Duration
	}
	var m float64
	for i := range d.Layer {
		if e := d.Layer[i].Offset + d.Layer[i].Length; e > m {
			m = e
		}
	}
	return m
}

func gainOf(g float64) float64 {
	if g == 0 {
		return 1.0
	}
	return g
}

func normOf(n float64) float64 {
	if n <= 0 {
		return 0.9
	}
	return n
}

// Clone deep-copies a spec so an editor can mutate, audition, and discard
// without touching the registered entry. Slices and the optional sub-tables are
// copied; nothing is shared.
func (d *SoundDef) Clone() *SoundDef {
	if d == nil {
		return nil
	}
	c := *d
	c.Velocities = slices.Clone(d.Velocities)
	c.Chain = cloneChain(d.Chain)
	c.Bus = slices.Clone(d.Bus)
	for i := range c.Bus {
		c.Bus[i].Chain = cloneChain(d.Bus[i].Chain)
	}
	c.Layer = slices.Clone(d.Layer)
	for i := range c.Layer {
		c.Layer[i].Chain = cloneChain(d.Layer[i].Chain)
		if b := d.Layer[i].Source.Burst; b != nil {
			v := *b
			c.Layer[i].Source.Burst = &v
		}
		if l := d.Layer[i].Source.Vibrato; l != nil {
			v := *l
			c.Layer[i].Source.Vibrato = &v
		}
	}
	return &c
}

func cloneChain(c []Proc) []Proc {
	c = slices.Clone(c)
	for i := range c {
		c[i].Bands = slices.Clone(c[i].Bands)
	}
	return c
}
