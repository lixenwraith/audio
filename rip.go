package audio

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"sort"
	"sync/atomic"

	"github.com/lixenwraith/toml"
)

// RipParams tunes the analysis a Rip makes of a recording. DefaultRipParams is
// the hand-set starting point; a search over material the engine renders, whose
// patterns are known, refines them (RenderMusic, ExpectedRip, CompareRips), and
// a [rip] table in a TOML document carries the result (LoadRipParams).
type RipParams struct {
	TempoPrior float64 `toml:"tempo_prior"` // the BPM the tempo prior centers on
	TempoWidth float64 `toml:"tempo_width"` // the prior's width, in octaves
	Tightness  float64 `toml:"tightness"`   // how hard beat tracking holds to the period

	OnsetFloor float64 `toml:"onset_floor"` // a hit rises this far above its band's local median
	OnsetMin   float64 `toml:"onset_min"`   // and this far, as a share of the band's loudest, at least
	OnsetGap   float64 `toml:"onset_gap"`   // seconds between two hits of one drum
	KickShare  float64 `toml:"kick_share"`  // the share of a hit's percussive rise under 100 Hz that makes it a kick; the harness's alone
	SnareShare float64 `toml:"snare_share"` // the share between 200 Hz and 4 kHz a snare has at least; the harness's alone
	SnareNoise float64 `toml:"snare_noise"` // and the share above 5 kHz its wires give it at least; the harness's alone
	HatShare   float64 `toml:"hat_share"`   // the share above 5 kHz that makes a hit a hihat; the harness's alone
	Struck     float64 `toml:"struck"`      // how sure a front end that hears what is struck of no pitch must be of a strike
	Tom        float64 `toml:"tom"`         // how sure a front end that hears a kit's pieces must be of a tom
	Cymbal     float64 `toml:"cymbal"`      // and of a cymbal

	Harmonics     int     `toml:"harmonics"`      // partials summed into a pitch's salience; the harness's alone
	HarmonicDecay float64 `toml:"harmonic_decay"` // the weight ratio between successive partials; the harness's alone
	Voicing       float64 `toml:"voicing"`        // the salience, against the recording's loud frames, under which a frame carries no note
	Jump          float64 `toml:"jump"`           // the pitch track's cost per semitone moved
	Switch        float64 `toml:"switch"`         // its cost of a note starting or ending
	Retrigger     float64 `toml:"retrigger"`      // the fraction of a note's peak salience it dips under before a rise is a new note
	MinNote       float64 `toml:"min_note"`       // seconds a note lasts at least, but a piano's or a singer's where MinPiano or MinSung says another
	SecondVoice   float64 `toml:"second_voice"`   // the strength, against the melody's, a second voice in its register is kept from; 0 hears one; the harness's alone
	Compress      float64 `toml:"compress"`       // the power the harmonic spectrum is raised to before the salience, under one to flatten the partials saturation piles on a note; one leaves it; the harness's alone
	Cross         float64 `toml:"cross"`          // what the first melody line pays a frame to be the quieter of the two; the lead changes hands over a longer rest or crossing; the harness's alone
	Strike        float64 `toml:"strike"`         // how sure a front end that hears each pitch struck must be before the strike starts a note
	StrikeHold    float64 `toml:"strike_hold"`    // the share of the register's reference a struck pitch's salience reaches within MinNote, or the strike is no note
	StrikeGap     float64 `toml:"strike_gap"`     // seconds after a note starts within which its pitch struck again is the same note
	StrikeLow     float64 `toml:"strike_low"`     // how sure a strike under the melody's register must be, as every attack rings a body's or a room's low mode
	StrikeAgain   float64 `toml:"strike_again"`   // how sure a strike of a pitch still sounding must be to end its note and start another
	Release       float64 `toml:"release"`        // how sure a front end that hears each pitch let go must be before the release ends its note

	TempoComb float64 `toml:"tempo_comb"`  // what the onsets' repetition at twice a lag adds to the lag's own, where the tempo is read from them
	BeatComb2 float64 `toml:"beat_comb_2"` // what the beat head's repetition at twice a lag adds to the lag's own, where the tempo is read from it
	BeatComb3 float64 `toml:"beat_comb_3"` // at three times the lag
	BeatComb4 float64 `toml:"beat_comb_4"` // and at four: half the beat's lag, whose odd multiples fall between the beats, then scores under the beat's
	BeatCut2  float64 `toml:"beat_cut_2"`  // how far from its level between a beat's halves toward its level on the beats the head must stand on them for each to be a beat
	BeatCut3  float64 `toml:"beat_cut_3"`  // and on its thirds, a compound meter's eighths

	BarLine   float64 `toml:"bar_line"`   // the weight of a bar line's cues beside the onsets on its bar's steps
	BarBeat   float64 `toml:"bar_beat"`   // the weight, among those cues, of the line's pulse standing out as a beat
	BarAccent float64 `toml:"bar_accent"` // and of the bass striking on the line more than on the bar's other steps
	BarHead   float64 `toml:"bar_head"`   // the weight of the downbeat head standing at a bar's lines over its mean beat
	BarMove   float64 `toml:"bar_move"`   // what a bar a pulse longer or shorter than its meter's costs

	MeterMargin  float64 `toml:"meter_margin"`  // how far a reading's bars must score over 4/4's for its meter to be read
	MeterHead    float64 `toml:"meter_head"`    // how far the downbeat head must stand at a longer bar's lines over a shorter's, in its mean beat's level, for the longer to be read
	RepeatMargin float64 `toml:"repeat_margin"` // how much less unlike itself the recording must sound a bar of a reading on for it to be read within the margin
	NearMargin   float64 `toml:"near_margin"`   // or the share its bars must lie nearer their nearest other bar by
	NearRepeat   float64 `toml:"near_repeat"`   // while sounding this much less unlike itself

	JointMove   float64 `toml:"joint_move"`   // what the joint path pays a beat for its tempo moving, per unit of the log of the tempos' ratio
	JointBeat   float64 `toml:"joint_beat"`   // the beat head's posterior over which a beat of the joint path counts for it, under which against it
	JointLine   float64 `toml:"joint_line"`   // the downbeat head's, at a bar line of the path
	JointMargin float64 `toml:"joint_margin"` // how far another meter's path must score over 4/4's, in the heads' log-odds, for its meter to be read
	GridMargin  float64 `toml:"grid_margin"`  // how much more the heads must agree with the joint path's grid than with the tracked path's for the rip to take it; -2 takes it wherever it gives one, and ripGridAlone, the default, runs the tracked path alone

	KeyBars float64 `toml:"key_bars"` // what a key whose scale's tones fit best gains for the share of the music's bars whose chord is its tonic chord
	KeyBar  float64 `toml:"key_bar"`  // the share of a bar's music a bar must hold to be one of the music's bars

	// HighestKey is the highest MIDI key a note is written at, an instrument's
	// top where a kind's set names one; 0 writes every key. It is no gene: a
	// search never moves it
	HighestKey int `toml:"highest_key,omitempty" json:",omitempty"`
	// MinPiano and MinSung are the seconds a piano's and a singer's note lasts at
	// least, where the front end says who plays each pitch; zero holds it to
	// MinNote, as every other player's
	MinPiano float64 `toml:"min_piano,omitempty" json:",omitempty"`
	MinSung  float64 `toml:"min_sung,omitempty" json:",omitempty"`
	// Clap is how sure a front end that hears a clap must be of one; zero writes none
	Clap float64 `toml:"clap,omitempty" json:",omitempty"`
}

// ripDrumsPerMinute is the least a drum strikes to be part of the music, ripLineNote
// and ripLineStrength how long and strong a bass note stands without a strike,
// ripOwnPitch the least dB a low note's own pitch stands over its next partials,
// under which it is a higher note's shadow, ripSteadyRise the least dB it rises over
// its pitch's steady level, ripDynamics the most dB a passage's level moves a velocity
const (
	ripDrumsPerMinute = 4
	ripLineNote       = 0.15
	ripLineStrength   = 0.8
	ripOwnPitch       = -10
	ripSteadyRise     = 6
	ripDynamics       = 12
)

func DefaultRipParams() RipParams {
	return RipParams{
		TempoPrior: 120, TempoWidth: 1, Tightness: 50,
		OnsetFloor: 2.0, OnsetMin: 0.1, OnsetGap: 0.06, KickShare: 0.06, SnareShare: 0.45, SnareNoise: 0.1, HatShare: 0.3, Struck: 8.0 / 9, Tom: 8.0 / 9, Cymbal: 8.0 / 9,
		Harmonics: 6, HarmonicDecay: 0.8, Voicing: 0.3, Jump: 0.06, Switch: 0.35, Retrigger: 0.4, MinNote: 0.06,
		SecondVoice: 0.5, Compress: 1, Cross: 0.003, Strike: 0.8, StrikeLow: 0.9, StrikeHold: 0.9, StrikeGap: 0.12, StrikeAgain: 0.95, Release: 0.8,
		TempoComb: 0.5, BeatComb2: 0.8, BeatComb3: 0.5, BeatComb4: 0.6, BeatCut2: 0.7, BeatCut3: 0.33,
		BarLine: 1, BarBeat: 1, BarAccent: 0.5, BarHead: 1, BarMove: 2,
		MeterMargin: 0.35, MeterHead: 1, RepeatMargin: 0.03, NearMargin: 0.07, NearRepeat: 0.015,
		JointMove: 100, JointBeat: 0.3, JointLine: 0.3, JointMargin: 3, GridMargin: ripGridAlone,
		KeyBars: 1, KeyBar: 0.5,
	}
}

// ripGene is one parameter as a search sees it: its range, and where it lives
type ripGene struct {
	name     string
	min, max float64
	at       func(*RipParams) *float64
}

// ripGenes is the parameters in gene order with the range each is sane in; an
// integer's has no at, its field in ripCounts, and is rounded when read back.
var ripGenes = []ripGene{
	{"tempo_prior", 90, 150, func(p *RipParams) *float64 { return &p.TempoPrior }},
	{"tempo_width", 0.5, 2, func(p *RipParams) *float64 { return &p.TempoWidth }},
	{"tightness", 20, 400, func(p *RipParams) *float64 { return &p.Tightness }},
	{"onset_floor", 1.2, 4, func(p *RipParams) *float64 { return &p.OnsetFloor }},
	{"onset_min", 0.02, 0.9, func(p *RipParams) *float64 { return &p.OnsetMin }},
	{"onset_gap", 0.03, 0.12, func(p *RipParams) *float64 { return &p.OnsetGap }},
	{"kick_share", 0.02, 0.3, func(p *RipParams) *float64 { return &p.KickShare }},
	{"snare_share", 0.3, 0.7, func(p *RipParams) *float64 { return &p.SnareShare }},
	{"snare_noise", 0.02, 0.3, func(p *RipParams) *float64 { return &p.SnareNoise }},
	{"hat_share", 0.15, 0.6, func(p *RipParams) *float64 { return &p.HatShare }},
	{"struck", 0.2, 0.999, func(p *RipParams) *float64 { return &p.Struck }},
	{"tom", 0.2, 0.999, func(p *RipParams) *float64 { return &p.Tom }},
	{"cymbal", 0.2, 0.999, func(p *RipParams) *float64 { return &p.Cymbal }},
	{"clap", 0, 0.999, func(p *RipParams) *float64 { return &p.Clap }},
	{"harmonics", 3, 8, nil},
	{"harmonic_decay", 0.5, 0.95, func(p *RipParams) *float64 { return &p.HarmonicDecay }},
	{"voicing", 0.1, 0.6, func(p *RipParams) *float64 { return &p.Voicing }},
	{"jump", 0.01, 0.2, func(p *RipParams) *float64 { return &p.Jump }},
	{"switch", 0.1, 0.8, func(p *RipParams) *float64 { return &p.Switch }},
	{"retrigger", 0.2, 0.7, func(p *RipParams) *float64 { return &p.Retrigger }},
	{"min_note", 0.03, 0.15, func(p *RipParams) *float64 { return &p.MinNote }},
	{"min_piano", 0, 0.15, func(p *RipParams) *float64 { return &p.MinPiano }},
	{"min_sung", 0, 0.2, func(p *RipParams) *float64 { return &p.MinSung }},
	{"second_voice", 0, 0.9, func(p *RipParams) *float64 { return &p.SecondVoice }},
	{"compress", 0.3, 1, func(p *RipParams) *float64 { return &p.Compress }},
	{"cross", 0, 0.02, func(p *RipParams) *float64 { return &p.Cross }},
	{"strike", 0.2, 0.99, func(p *RipParams) *float64 { return &p.Strike }},
	{"strike_hold", 0.3, 1, func(p *RipParams) *float64 { return &p.StrikeHold }},
	{"strike_gap", 0.03, 0.3, func(p *RipParams) *float64 { return &p.StrikeGap }},
	{"strike_low", 0.2, 0.99, func(p *RipParams) *float64 { return &p.StrikeLow }},
	{"strike_again", 0.5, 0.99, func(p *RipParams) *float64 { return &p.StrikeAgain }},
	{"release", 0.2, 0.99, func(p *RipParams) *float64 { return &p.Release }},
	{"tempo_comb", 0, 1, func(p *RipParams) *float64 { return &p.TempoComb }},
	{"beat_comb_2", 0, 1, func(p *RipParams) *float64 { return &p.BeatComb2 }},
	{"beat_comb_3", 0, 1, func(p *RipParams) *float64 { return &p.BeatComb3 }},
	{"beat_comb_4", 0, 1, func(p *RipParams) *float64 { return &p.BeatComb4 }},
	{"beat_cut_2", 0, 1, func(p *RipParams) *float64 { return &p.BeatCut2 }},
	{"beat_cut_3", 0, 1, func(p *RipParams) *float64 { return &p.BeatCut3 }},
	{"bar_line", 0, 3, func(p *RipParams) *float64 { return &p.BarLine }},
	{"bar_beat", 0, 3, func(p *RipParams) *float64 { return &p.BarBeat }},
	{"bar_accent", 0, 2, func(p *RipParams) *float64 { return &p.BarAccent }},
	{"bar_head", 0, 3, func(p *RipParams) *float64 { return &p.BarHead }},
	{"bar_move", 0.5, 4, func(p *RipParams) *float64 { return &p.BarMove }},
	{"meter_margin", 0, 1, func(p *RipParams) *float64 { return &p.MeterMargin }},
	{"meter_head", 0, 3, func(p *RipParams) *float64 { return &p.MeterHead }},
	{"repeat_margin", 0, 0.2, func(p *RipParams) *float64 { return &p.RepeatMargin }},
	{"near_margin", 0, 0.3, func(p *RipParams) *float64 { return &p.NearMargin }},
	{"near_repeat", 0, 0.1, func(p *RipParams) *float64 { return &p.NearRepeat }},
	{"joint_move", 0, 400, func(p *RipParams) *float64 { return &p.JointMove }},
	{"joint_beat", 0.02, 0.9, func(p *RipParams) *float64 { return &p.JointBeat }},
	{"joint_line", 0.02, 0.9, func(p *RipParams) *float64 { return &p.JointLine }},
	{"joint_margin", 0, 10, func(p *RipParams) *float64 { return &p.JointMargin }},
	{"grid_margin", -2, ripGridAlone, func(p *RipParams) *float64 { return &p.GridMargin }},
	{"key_bars", 0, 3, func(p *RipParams) *float64 { return &p.KeyBars }},
	{"key_bar", 0.1, 1, func(p *RipParams) *float64 { return &p.KeyBar }},
}

// ripCounts are the integer parameters' fields by their genes' names
var ripCounts = map[string]func(*RipParams) *int{
	"harmonics": func(p *RipParams) *int { return &p.Harmonics },
}

func (g *ripGene) get(p *RipParams) float64 {
	if g.at == nil {
		return float64(*ripCounts[g.name](p))
	}
	return *g.at(p)
}

func (g *ripGene) set(p *RipParams, v float64) {
	if g.at == nil {
		*ripCounts[g.name](p) = int(math.Round(v))
		return
	}
	*g.at(p) = v
}

// RipGeneRanges is the range of each gene of Genes, in its order, for a search
// to stay inside.
func RipGeneRanges() [][2]float64 {
	out := make([][2]float64, len(ripGenes))
	for i, g := range ripGenes {
		out[i] = [2]float64{g.min, g.max}
	}
	return out
}

// Genes is the parameters as a vector a search moves, in RipGeneRanges' order.
func (p RipParams) Genes() []float64 {
	out := make([]float64, len(ripGenes))
	for i := range ripGenes {
		out[i] = ripGenes[i].get(&p)
	}
	return out
}

// RipParamsFromGenes is Genes' inverse, each gene held to its range.
func RipParamsFromGenes(genes []float64) RipParams {
	p := DefaultRipParams()
	for i := range ripGenes {
		if i < len(genes) {
			ripGenes[i].set(&p, min(max(genes[i], ripGenes[i].min), ripGenes[i].max))
		}
	}
	return p
}

// ValidateRipParams refuses a parameter outside what a document may hold, by its
// key.
func ValidateRipParams(p RipParams) error {
	for i := range ripGenes {
		g := &ripGenes[i]
		if v := g.get(&p); !finite(v) || v < g.min || v > g.max {
			return fmt.Errorf("rip: %s %v outside [%v,%v]", g.name, v, g.min, g.max)
		}
	}
	if k := p.HighestKey; k != 0 && !RipPiano.Holds(k) {
		return fmt.Errorf("rip: highest_key %d outside [%d,%d], or 0 for none", k, RipPiano.Min, RipPiano.Max-1)
	}
	return nil
}

// writes is whether a rip under p writes a note at midi: one over its highest
// key, where it names one, is out of the instrument's range
func (p RipParams) writes(midi int) bool { return p.HighestKey == 0 || midi <= p.HighestKey }

// ripFile is the root of a rip parameters document.
type ripFile struct {
	Rip RipParams `toml:"rip"`
}

// LoadRipParams reads a [rip] table, every key present and in range; a key the
// document omits keeps its default.
func LoadRipParams(data []byte) (RipParams, error) {
	raw, err := toml.NewParser(data).Parse()
	if err != nil {
		return RipParams{}, fmt.Errorf("rip params: %w", err)
	}
	if err := checkKeys("", raw, reflect.TypeOf(ripFile{})); err != nil {
		return RipParams{}, fmt.Errorf("rip params: %w", err)
	}
	f := ripFile{Rip: DefaultRipParams()}
	if err := toml.Decode(raw, &f); err != nil {
		return RipParams{}, fmt.Errorf("rip params: %w", err)
	}
	if err := ValidateRipParams(f.Rip); err != nil {
		return RipParams{}, err
	}
	return f.Rip, nil
}

// MarshalRipParams writes the parameters as a document LoadRipParams reads.
func MarshalRipParams(p RipParams) ([]byte, error) {
	return toml.Marshal(ripFile{Rip: p})
}

// Rip is what the analysis heard in a recording: its tempo and meter, where its
// bars fall, its key, the chord root each bar leans on, and per bar the drum hits
// and each line's notes, a line a player heard and the bass, as steps of the
// engine's grid. Patterns writes it as patterns the sequencer plays.
type Rip struct {
	BPM         int
	Meter       Meter   // its bars', whose beats Beats are
	Tuning      float64 // cents the recording sits off A440; its pitches were read on it
	Root        int     // MIDI, in the bass octave as the engine's harmony root is
	Scale       ScaleID
	Progression []int     // chord root degree per bar, as SetHarmony takes it
	Downbeat    float64   // seconds into the recording the first full bar starts
	Beats       []float64 // seconds of each beat of the meter, the first bar's downbeat through the last bar's end
	Path        RipPath   // what decoded the bars
	Bars        []RipBar
	Params      RipParams
	// Range is the pitches its notes lie in: those its front end tells apart, or
	// those a score's are kept in; zero where nothing bounds them
	Range RipRange
	// Lines are the lines over the bass, the melody first (RipLine), and
	// BassVoice the voice the bass line's notes were heard played with: each
	// line's notes' own (RipNote.Voice), their mean, where the front end tells
	// them, else its voice head's over the register's notes; nil with neither.
	// stapes fits every line's from it.
	Lines     []RipLine
	BassVoice *VoiceDef
	// Notes is the transcript before the grid: every note heard, in time
	Notes []RipNote
	// Drums is the drums' before the grid: every hit heard, in time, each at the
	// second it was heard; nil for a score, and in a stream's bars
	Drums []RipHit
	// Struck is every strike of no pitch heard, in time, where the front end hears
	// them (RipFrames.Struck), on a drum's line or on none: no bar holds one, and a
	// stream's bars carry none; nil where it does not, and for a score
	Struck []RipHit
	// Tone is how each drum sounds in the recording, what Kit matches the
	// registered drums to; unread for a score
	Tone [InstrClap]RipTone
	// Strikes is every strike judged, in time, when the Ripper asked for them
	// and its front end hears strikes; a stream's bars carry none
	// (RipStream.Strikes)
	Strikes []RipStrike
	// Stages is what each stage of the decoders made, dropped or moved of its
	// notes and hits, in the order they ran, when the Ripper asked for them,
	// empty where they did nothing and nil where it did not ask; a stream's bars
	// carry none
	Stages []RipChange
}

// RipStrike is a strike the accounting judged: a note the decoder reported, or
// a strike surer than a half that started none, the strongest of its pitch
// within StrikeGap. With no judge loaded its odds and verdict are the installed
// scores', which weigh only some of the strikes the decoder dropped.
type RipStrike struct {
	Frame    int  // where it starts, in frames of RipFrameSec, as RipStream.Frames counts them
	MIDI     int  // its pitch, a followed note's the one it is reported at
	Reported bool // the decoder reported it as a note
	// Held marks a reported note the fit cannot see as its own that lasts a
	// second: it stays on the heads' word, whatever its odds
	Held bool
	Kept bool    // it is a note of the rip
	Odds float64 // that it is a note; 0 where the installed scores never weighed it
	// Row is the row a judge reads of it (RipRowVersion), when the Ripper asked;
	// a followed note's is read in the cell it was struck in
	Row []float32
}

// RipNote is one note as heard, in seconds of the recording, before it was
// quantized: the sample a voice is fitted to.
type RipNote struct {
	Start, End float64
	MIDI       int
	Vel        float64
	Bass       bool // on the bass line: a bass's, where the front end says who plays, else under E3
	Second     bool // on a line over the bass other than the melody
	Line       int  // its line over the bass, in Rip.Lines; unread on the bass line
	// Bright is a melody-register note's fundamental's share of its first six
	// partials, 1 for a pure tone; RipUnmeasured for a bass note, a note given
	// as text, and one whose fundamental a concurrent note covered throughout
	Bright float64
	// Bend and BendAt are its glide, as a pattern step's: the semitones it
	// reaches by its end from the share of its length before it moves
	Bend, BendAt float64
	// Program is the General MIDI program a score's note plays on, as its file
	// set it on the note's channel; -1 where the file set none, and for a note
	// heard or given as text
	Program int
	// Further marks a score's note of a part past its three lines, of none: in
	// the melody register's match as one line, or the bass's under E3
	Further bool
	// Part names the part a truth files a note under, as a corpus label's
	// track; "" for a note heard, and where a truth names none
	Part string
	// Voice is what the front end heard playing it; nil where it tells no note's
	// voice, for a note none of whose frames it told, and for one not heard
	Voice *RipVoice
}

// RipVoice is what a front end heard playing a note, its pitch's say over the
// frames it sounds weighed by its salience, and over the cells it moved through
type RipVoice struct {
	Family string    // of RipFamilies, where its share passes the front end's measure (RipFrames.Sure); "" where no name is sure
	Wave   string    // of VoiceWaves
	Genes  []float64 // VoiceFromGenes plays them
}

// RipUnmeasured is a RipNote's Bright where none was measured, never a share
const RipUnmeasured = -1.0

// RipHit is a drum's hit in seconds of a recording, or a strike of no drum's line
type RipHit struct {
	Start  float64
	Drum   InstrumentType // its drum; -1 for none
	Vel    float64
	Key    int     // the General MIDI key it is struck on, a file's (ReadMIDI); 0 none, written as its line's first
	Length float64 // seconds it sounds, as a step's Length; 0 its whole sound
}

// Hits are the drums' hits in seconds, each where it was heard (Drums), or with
// none kept each bar's steps placed on its beats
func (r *Rip) Hits() []RipHit {
	if r.Drums != nil {
		return slices.Clone(r.Drums)
	}
	var out []RipHit
	for b, bar := range r.Bars {
		for d, steps := range bar.Drums {
			for _, s := range steps {
				if at, ok := r.stepAt(b, s.Pos); ok {
					out = append(out, RipHit{Start: at, Drum: InstrumentType(d), Vel: s.Vel, Length: s.Length})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b RipHit) int { return cmpFloat(a.Start, b.Start) })
	return out
}

// stepAt is the second step pos of bar b falls on, between its beats, and the
// recording's start where that lies before it: what is heard at the start keeps
// its nearest step (ripGrid.at), which a pickup bar can lay a frame or two
// before it, and a step on the start between two beats sums a hair either side
func (r *Rip) stepAt(b, pos int) (float64, bool) {
	per, sub := r.Meter.Beats(), r.Meter.Beat()
	i := per*b + pos/sub
	if i+1 >= len(r.Beats) {
		return 0, false
	}
	span := (r.Beats[i+1] - r.Beats[i]) / float64(sub)
	return max(r.Beats[i]+span*float64(pos%sub), 0), true
}

// RipBar is one bar: each drum's hits in instrument order (the kick, snare and
// hihat, and a clap, a tom and a cymbal where a front end names them), and the
// notes of each line over the bass, as Rip.Lines orders them, and of the bass,
// whose degrees are relative to the Rip's key. A stream's earlier bars can hold
// fewer lines than its rip names, the rest silent there.
type RipBar struct {
	Drums [DrumCount][]Step
	Lines [][]Step
	Bass  []Step
}

// part is the bar's steps on line l over the bass, the bass's at -1
func (b *RipBar) part(l int) *[]Step {
	if l < 0 {
		return &b.Bass
	}
	return &b.Lines[l]
}

// RipLine is a line of a rip over its bass: its name, the family the front end
// said plays its notes, or melody and under where it says none, as a score's
// lines are named; and the voice its notes were heard played with, nil for none
type RipLine struct {
	Name  string
	Voice *VoiceDef
}

// The analysis rate and transform, 93 ms frames of 10.8 Hz bins every 11.6 ms,
// the bands the drums are told apart by, the pitches the analysis's salience
// spans, which a front end that names none has too, and the log-mel bands a
// sound's timbre and spectrum are read in: the frame grid every front end keeps.
const (
	RipRate     = 22050
	RipN        = 2048
	RipHop      = 256
	RipFrameSec = float64(RipHop) / RipRate
	RipMelBands = 229
	ripKernel   = 17 // frames and bins a median spans in the harmonic-percussive split
	// ripOnsetLead is the frames an event reads early under the centered window;
	// the beat tracker shares it, and a pinned grid takes it on so a note on the
	// beat lands on its step rather than the one before
	ripOnsetLead = 2
	ripSubHz     = 100.0 // a kick's body is under it; a snare's is not
	ripKickHz    = 200.0
	ripSnareHz   = 4000.0
	ripHatHz     = 5000.0
	RipMinMIDI   = 28 // E1
	RipBassTop   = 52 // the bass register's rows end under E3, where the long window stops
	RipBassReach = 57 // the bass line is decoded up to A3, over the melody's lowest rows; settle gives a note both hear to the line it continues
	RipMelodyLow = 53 // the melody from F3 up
	RipMaxMIDI   = 97 // C7 exclusive
	RipPitches   = RipMaxMIDI - RipMinMIDI
	ripMaxSec    = 20 * 60
	// a note's Bright reads its first partials under a window twice the rip's,
	// each the peak within a share of k times its frequency
	ripBrightN        = 2 * RipN
	ripBrightPartials = 6
	ripBrightSpread   = 0.03
)

// RipRange is the pitches a front end tells apart, MIDI Min up to Max exclusive
type RipRange struct{ Min, Max int }

// RipPiano is the piano's keys, A0 to C8, the range the rip's models are built for
var RipPiano = RipRange{21, 109}

func (r RipRange) Len() int { return r.Max - r.Min }

func (r RipRange) Holds(midi int) bool { return midi >= r.Min && midi < r.Max }

// RipFamilies names the instrument families a frame model's family head scores,
// in its order: what plays a frame's highest sounding note, unknown for a sound of
// none of the others. A note is named one of the others or none: unknown is the
// absence of a name.
var RipFamilies = [...]string{"piano", "guitar", "voice", "bass", "strings", "winds", "synth", "drums", "unknown"}

// RipPieces are the kit's pieces a front end may say are struck beside the drums'
// three lines, by the drum a rip writes each as: a tom, the hihat and a cymbal,
// a ride, as nineteen in twenty are, where nothing says which (RipCymbals)
var RipPieces = [...]InstrumentType{InstrTom, InstrHihat, InstrRide}

// RipCymbals are the cymbals a front end may tell apart beside the piece's own
// head, by the drum each is: a crash, a ride and the ride's bell
var RipCymbals = [...]InstrumentType{InstrCrash, InstrRide, InstrRideBell}

// RipVoiceCells is how many of a frame's pitches a front end tells the voice of,
// its most salient
const RipVoiceCells = 12

// RipVoiceSize is the values a pitch's voice is told in: a share for each of
// RipFamilies but unknown, one for each of VoiceWaves, and each gene
var RipVoiceSize = len(RipFamilies) - 1 + len(VoiceWaves) + VoiceGeneCount

// RipFrames is a recording as the rip's decoders read it, a value per frame every
// Hop seconds: onset strength, each drum's (kick, snare, hihat), the salience of
// each pitch of its Range (the bass's by its first partials, the melody's with the
// bass canceled) and each register's chroma, as the analysis or the rip's models
// (ripmodels) fill it; the models may also say what plays, the beats and bar lines.
type RipFrames struct {
	Hop                float64
	Tuning             float64 // cents the recording's pitches sit off A440, as the front end heard them
	Flux               []float64
	Onset              [InstrClap][]float64
	Salience           []float32 // frames × pitches, each pitch of Pitches from its first
	Chroma, BassChroma [][12]float64
	Wave               []float32 // frames × len(VoiceWaves), or nil
	Voice              []float32 // frames × VoiceGeneCount, or nil
	Strike             []float32 // frames × pitches, how surely each pitch is struck there, or nil
	Release            []float32 // frames × pitches, how surely each pitch is let go there, or nil
	Velocity           []float32 // frames × pitches, how hard a pitch struck there was struck, or nil
	Cents              []float32 // frames × pitches, the cents each pitch's sound sits from its cell's center, or nil
	CentsError         []float32 // frames × pitches, the error in cents the front end states for each, nil as Cents is
	Family             []float32 // frames × len(RipFamilies), how surely each family plays there, summing to 1, or nil
	// VoiceAt is each frame's RipVoiceCells most salient pitches, from the range's first,
	// and Voices what plays each, RipVoiceSize values of 255 a whole; or nil
	VoiceAt, Voices []uint8
	// Range is the pitches the planes of a value a pitch hold; zero is the
	// analysis's, E1 to C7 (Pitches)
	Range RipRange
	// Sure is the share a family must pass over a note's frames to name it, as
	// the front end measured it; zero where it measured none, and no note is named
	Sure float64
	// Beat and Downbeat are how surely a beat of the meter (Rip.Beats) and a bar
	// line fall on each frame, a posterior a front end that hears them states; nil
	// from the analysis and from a model without the heads
	Beat, Downbeat []float64
	// Struck is how surely something of no pitch is struck at each frame, a drum's
	// or no drum's, and StruckVel how hard; nil as Beat is
	Struck, StruckVel []float64
	// Pieces is how surely each of RipPieces is struck at each frame; nil as Beat is
	Pieces [len(RipPieces)][]float64
	// Cymbals is how surely each of RipCymbals is struck at each frame; nil as Beat is
	Cymbals [len(RipCymbals)][]float64
	// Clap is how surely a clap is struck at each frame; nil as Beat is
	Clap []float64
	// Spectrum is the recording's mel bands at each frame, frames × RipMelBands,
	// each band's energy as MelStream gives it: a stream's whose Ripper asks, else nil
	Spectrum []float32
	// bands are the analysis's onset bands per frame, under 200 Hz, to 4 kHz and
	// over 5 kHz, the onset strength read from them against each one's loudest;
	// nil from a model
	bands [3][]float64
	// loud is each drum's loudest onset strength over the recording heard so
	// far, past these frames' own, refs each register's reference loudness
	// (registers) and fluxRef the flux's level (fluxLevel): what a live rip's
	// frames are read against; past is the notes it froze before them, beside
	// which who plays theirs is read (players)
	loud    [InstrClap]float64
	refs    map[[2]int]float64
	fluxRef float64
	past    []ripNote
}

func (f *RipFrames) frames() int { return len(f.Flux) }

// Pitches is the range of the per-pitch planes: the front end's, or the
// analysis's where it names none
func (f *RipFrames) Pitches() RipRange {
	if f.Range == (RipRange{}) {
		return RipRange{RipMinMIDI, RipMaxMIDI}
	}
	return f.Range
}

// cell is where pitch midi's value at frame t lies in a per-pitch plane
func (f *RipFrames) cell(t, midi int) int {
	r := f.Pitches()
	return t*r.Len() + midi - r.Min
}

// fields hands visit each of f's per-frame fields, a pointer to its slice, and
// how many values a frame holds in it: every field a front end fills, so frames
// are appended, dropped and cut field by field alike
func (f *RipFrames) fields(visit func(field any, per int)) {
	visit(&f.Flux, 1)
	for d := range f.Onset {
		visit(&f.Onset[d], 1)
	}
	for _, h := range [...]*[]float32{&f.Salience, &f.Strike, &f.Release, &f.Velocity, &f.Cents, &f.CentsError} {
		visit(h, f.Pitches().Len())
	}
	visit(&f.Chroma, 1)
	visit(&f.BassChroma, 1)
	visit(&f.Wave, len(VoiceWaves))
	visit(&f.Voice, VoiceGeneCount)
	visit(&f.Family, len(RipFamilies))
	visit(&f.VoiceAt, RipVoiceCells)
	visit(&f.Voices, RipVoiceCells*RipVoiceSize)
	visit(&f.Beat, 1)
	visit(&f.Downbeat, 1)
	visit(&f.Struck, 1)
	visit(&f.StruckVel, 1)
	for k := range f.Pieces {
		visit(&f.Pieces[k], 1)
	}
	for k := range f.Cymbals {
		visit(&f.Cymbals[k], 1)
	}
	visit(&f.Clap, 1)
	visit(&f.Spectrum, RipMelBands)
	for b := range f.bands {
		visit(&f.bands[b], 1)
	}
}

// extend appends g's frames to f's, and takes its hop, tuning, measure and
// range where it holds frames: an ear's step that gave none says nothing of them
func (f *RipFrames) extend(g *RipFrames) {
	if g == nil {
		return
	}
	if g.frames() > 0 {
		f.Hop, f.Tuning, f.Sure, f.Range = g.Hop, g.Tuning, g.Sure, g.Range
	}
	from := make([]any, 0, 32) // every field's, at one allocation
	g.fields(func(field any, _ int) { from = append(from, field) })
	i := 0
	f.fields(func(field any, _ int) {
		switch s := field.(type) {
		case *[]float64:
			*s = append(*s, *from[i].(*[]float64)...)
		case *[]float32:
			*s = append(*s, *from[i].(*[]float32)...)
		case *[]uint8:
			*s = append(*s, *from[i].(*[]uint8)...)
		case *[][12]float64:
			*s = append(*s, *from[i].(*[][12]float64)...)
		}
		i++
	})
}

// cut keeps f's frames a to b, of each field the frames it holds; what is cut
// away stays out of reach of an append to the frames kept
func (f *RipFrames) cut(a, b int) {
	f.fields(func(field any, per int) {
		switch s := field.(type) {
		case *[]float64:
			*s = cutFrames(*s, a, b, per)
		case *[]float32:
			*s = cutFrames(*s, a, b, per)
		case *[]uint8:
			*s = cutFrames(*s, a, b, per)
		case *[][12]float64:
			*s = cutFrames(*s, a, b, per)
		}
	})
}

func cutFrames[T any](s []T, a, b, per int) []T {
	if s == nil {
		return nil
	}
	hi := min(b*per, len(s))
	return s[min(a*per, hi):hi:hi]
}

// RipFrontEnd hears a recording into frames
type RipFrontEnd interface {
	Hear(x []float64, rate int, p RipParams) (*RipFrames, error)
}

// RipEar hears a recording as it plays: Hear takes its next samples at RipRate
// and returns the frames they finish, in order from the last given, and Close
// the frames the end of the recording finishes. A RipStream listens through one.
type RipEar interface {
	Hear(x []float64) (*RipFrames, error)
	Close() (*RipFrames, error)
}

// RipLiveFrontEnd is a front end that can also hear a recording as it plays;
// an ear asked for the spectrum gives each frame's (RipFrames.Spectrum)
type RipLiveFrontEnd interface {
	RipFrontEnd
	Ear(p RipParams, spectrum bool) (RipEar, error)
}

// Ripper rips with a front end of its choosing; with none it rips nothing, every
// entry refusing it.
type Ripper struct {
	// Grid is the tempo and downbeat to read the recording on, nil to decode them
	Grid     *RipGrid
	Params   RipParams
	FrontEnd RipFrontEnd
	// Lead is which line over the bass is the melody: by default the singer's
	// where one is heard, else the one of the most notes, of a register's two the busier
	Lead LeadRule
	// Meter pins the bars' meter, the bar line still decoded; nil decodes it,
	// or reads 4/4 under a Grid pinned with its downbeat
	Meter *Meter
	// Spectrum has a stream's frames keep the spectrum they were read from
	// (RipFrames.Spectrum), for a view of the rip at work
	Spectrum bool
	// Judge rules which strikes of a front end that hears them are notes, in the
	// installed scores' place, when it is not nil: one fitted on that front end's
	// notes weights (LoadRipJudge)
	Judge *RipJudge
	// Strikes has the rip list every strike judged (Rip.Strikes,
	// RipStream.Strikes), and Rows each one's row with it
	Strikes, Rows bool
	// Stages has the rip keep what each stage made, dropped or moved
	// (Rip.Stages), offline: what it decodes is the same either way
	Stages bool
}

// RipGrid pins the grid a recording is read on, as a render's is known, so a
// rip of a render grades the render and not the decoders: a tempo and a
// downbeat, or the tempo alone when Downbeat is negative, the bar line decoded;
// or Beats, the beats themselves in seconds from the first bar's downbeat
// through the last bar's end, for a render whose tempo moves bar by bar.
type RipGrid struct {
	BPM      int
	Downbeat float64 // seconds; negative to decode the bar line at the tempo
	Beats    []float64
}

// pinned is the grid a RipGrid describes in meter m: its beats a tempo apart
// through the recording, from before the downbeat to its end, the last beat
// allowed half a beat past the end so a render of whole bars keeps its last
func (f *RipFrames) pinned(gr *RipGrid, m Meter) ripGrid {
	var beats []int
	before := 0
	if gr.Beats != nil {
		for _, s := range gr.Beats {
			beats = append(beats, max(int(math.Round(s/f.Hop))-ripOnsetLead, 0))
		}
		beats = beats[:len(beats)-(len(beats)-1)%m.Beats()] // whole bars
		g := ripGrid{m: m}
		for i := 0; i < len(beats); i += m.Beats() {
			g.lines = append(g.lines, beats[i])
		}
		return g
	}
	beat := 60 / float64(max(gr.BPM, 1)) / f.Hop * float64(m.Beat()) / StepsPerBeat
	start := max(gr.Downbeat, 0) / f.Hop
	before = int(start / beat)
	for i := -before; ; i++ {
		fr := int(math.Round(start+float64(i)*beat)) - ripOnsetLead
		if float64(fr) > float64(f.frames())+beat/2 {
			break
		}
		beats = append(beats, max(fr, 0))
	}
	g := ripGrid{m: m}
	for i := before; i < len(beats); i += m.Beats() {
		g.lines = append(g.lines, beats[i])
	}
	return g
}

// pinnedMeter is the meter pinned, 4/4 when none is
func (rp Ripper) pinnedMeter() Meter {
	if rp.Meter != nil {
		return *rp.Meter
	}
	return Meter{}
}

// errNoFrontEnd is what every entry of a Ripper with no front end returns
var errNoFrontEnd = errors.New("rip: no front end to hear the recording with")

// WAV reads a WAV stream and rips it.
func (rp Ripper) WAV(r io.Reader) (*Rip, error) {
	if rp.FrontEnd == nil {
		return nil, errNoFrontEnd
	}
	x, rate, err := ReadWAV(r)
	if err != nil {
		return nil, err
	}
	return rp.Samples(x, rate)
}

// Samples rips a mono recording at rate: tempo and bars first, then the key, the
// drums on a sixteenth grid between the beats, and the melody and bass as pitch
// tracks cut into notes on that grid. A note off the key lands on its nearest
// degree with the semitones left as an accidental. A front end that names
// voices leaves the registers' voices on the rip.
func (rp Ripper) Samples(x []float64, rate int) (*Rip, error) {
	if rp.FrontEnd == nil {
		return nil, errNoFrontEnd
	}
	if rate <= 0 || len(x) < 4*rate {
		return nil, errors.New("rip: the recording is shorter than four seconds")
	}
	if len(x) > ripMaxSec*rate {
		x = x[:ripMaxSec*rate]
	}
	p := rp.params()
	raw := x
	x = resample(x, rate, RipRate) // once, for the front end and the notes' partials
	f, err := rp.Hear(x, RipRate)
	if err != nil {
		return nil, err
	}
	if f.frames() < 2 {
		return nil, errors.New("rip: the front end heard nothing")
	}
	var tr *ripTrace
	if rp.Stages {
		tr = &ripTrace{hop: f.Hop}
	}
	ev := rp.events(f, x, p, tr)
	from := musicStart(x)
	if from > 0 {
		ev.from(from)
	}
	g, bpm, track, err := rp.grid(f, ev, p, true)
	if err != nil {
		return nil, err
	}
	ev.root, ev.scale = f.key(g, p)
	ev.pieces = f.pieceHits(ev.hits, from, p)
	ev.hearCymbals(x, f.Hop, f.Tuning)
	// the pitch paths start late against the onsets the beats were set by: the
	// notes' median lag comes out before they are quantized
	r := g.lay(f, x, ev, bpm, g.shift(slices.Concat(ev.melody, ev.bass)), [InstrClap]float64{}, p)
	r.voiced(ev.bass, ev.melody, f.Voices != nil)
	r.Tone = drumTones(x, raw, rate, hitStarts(x, ev.seconds(f.Hop)))
	r.Strikes, r.Stages, r.Struck, r.Path = ev.strikes, tr.list(), f.struck(ev.hits, from, p), track.path
	return r, nil
}

// voiced gives the lines the voices their notes were heard played with, a line's
// its own notes' of either register where told says what plays them, else the
// melody register's
func (r *Rip) voiced(bass, melody []ripNote, told bool) {
	on := func(l int) []ripNote { // the bass's at -1
		return slices.DeleteFunc(slices.Concat(melody, bass), func(n ripNote) bool { return n.line != l })
	}
	for l := range r.Lines {
		notes := melody
		if told {
			notes = on(l)
		}
		r.Lines[l].Voice = voiceOf(notes)
	}
	r.BassVoice = voiceOf(on(-1))
}

// ripEvents are what the decoders hear before the bars: each drum's hits, the
// key, the chroma's until the bars name it (the bar lines' cue reads its root),
// the bass and melody notes, and the strikes judged when the Ripper asks
type ripEvents struct {
	hits         [InstrClap][]ripHit
	root         int
	scale        ScaleID
	bass, melody []ripNote
	lines        []string // the lines over the bass by name, each note's on them by ripNote.line, -1 the bass
	strikes      []RipStrike
	pieces       ripPieces
	trace        *ripTrace // what the stages did, nil where no rip asked
}

// from drops the events before frame t, where the music starts (heardFrom)
func (ev *ripEvents) from(t int) {
	var before []ripNote
	if tr := ev.trace; tr != nil {
		before = slices.Concat(ev.bass, ev.melody)
		for d, hs := range ev.hits {
			for _, h := range hs {
				if h.frame < t-2 {
					tr.hit(StageMusicStart, RipDropped, WhyNone, InstrumentType(d), h.frame, 0)
				}
			}
		}
	}
	ev.hits, ev.bass, ev.melody = heardFrom(t, ev.hits, ev.bass, ev.melody)
	ev.strikes = slices.DeleteFunc(ev.strikes, func(s RipStrike) bool { return s.Frame < t-2 })
	if ev.trace != nil {
		ev.trace.between(StageMusicStart, before, slices.Concat(ev.bass, ev.melody))
	}
}

// events reads the hits, the key and the lines off the frames, x their samples
// at RipRate: the registers' notes settled between them, their dynamics, held
// to the recording, each told its voice, and dealt to their lines by who plays
// them (players); tr keeps what each stage did, nil nothing
func (rp Ripper) events(f *RipFrames, x []float64, p RipParams, tr *ripTrace) ripEvents {
	ev := ripEvents{hits: f.drumHits(p), trace: tr}
	for d, hs := range ev.hits {
		for _, h := range hs {
			tr.hit(StagePicks, RipMade, WhyNone, InstrumentType(d), h.frame, 0)
		}
	}
	ev.root, ev.scale = f.tonality()
	ev.bass, ev.melody = f.lines(x, p, tr)
	var before []ripNote
	if tr != nil {
		before = slices.Concat(ev.bass, ev.melody)
	}
	ev.bass, ev.melody = settle(ev.bass, ev.melody)
	if tr != nil {
		tr.between(StageSettle, before, slices.Concat(ev.bass, ev.melody))
		before = slices.Concat(ev.bass, ev.melody)
	}
	if f.Velocity != nil {
		dynamics(x, f.Hop, ev.melody, ev.bass)
	}
	ev.bass, ev.melody, ev.strikes = f.account(x, p, accAsk{judge: rp.Judge, strikes: rp.Strikes, rows: rp.Rows}, ev.bass, ev.melody)
	if tr != nil {
		tr.between(StageAccounting, before, slices.Concat(ev.bass, ev.melody))
	}
	f.tell(ev.bass)
	f.tell(ev.melody)
	ev.bass, ev.melody, ev.lines = players(ev.bass, ev.melody, f.past, f.Hop, rp.Lead)
	return ev
}

// tell gives each note what the front end said plays it (ripNote.said): its
// pitch's row of Voices on the frames it sounds and is among the pitches told,
// each weighed by its salience there, over every cell a note that moved sounded
// in. A note told on no frame keeps none.
func (f *RipFrames) tell(notes []ripNote) {
	if f.Voices == nil {
		return
	}
	for i := range notes {
		n := &notes[i]
		cells := n.cells
		if cells == nil {
			cells = []ripVisit{{midi: n.midi, start: n.start, end: n.end}}
		}
		said, total := make([]float64, RipVoiceSize), 0.0
		for _, v := range cells {
			cell := v.midi - f.Pitches().Min
			for t := max(v.start, 0); t < min(v.end, f.frames()); t++ {
				k := slices.Index(f.VoiceAt[t*RipVoiceCells:][:RipVoiceCells], uint8(cell))
				if k < 0 {
					continue
				}
				w := float64(f.Salience[f.cell(t, v.midi)])
				for j, b := range f.Voices[(t*RipVoiceCells+k)*RipVoiceSize:][:RipVoiceSize] {
					said[j] += w * float64(b) / 255
				}
				total += w
			}
		}
		if total == 0 {
			continue
		}
		for j := range said {
			said[j] /= total
		}
		n.said = said
	}
}

// voice is what a note was said to be played by as its RipNote carries it: the
// family of the highest share where that passes f.Sure, the wave of the highest
// share and the genes; nil for a note told none. A share kept in bytes lies up
// to half a byte over the head's, so it passes the measure where the least the
// head's could be does, and names no note the unrounded share would not.
func (f *RipFrames) voice(said []float64) *RipVoice {
	if said == nil {
		return nil
	}
	names, waves := len(RipFamilies)-1, len(VoiceWaves)
	top := func(v []float64) int { return slices.Index(v, slices.Max(v)) }
	v := &RipVoice{Wave: VoiceWaves[top(said[names:names+waves])], Genes: slices.Clone(said[names+waves:])}
	if k := top(said[:names]); f.Sure > 0 && said[k]-0.5/255 > f.Sure {
		v.Family = RipFamilies[k]
	}
	return v
}

// seconds is each drum's hits in seconds
func (ev ripEvents) seconds(hop float64) (at [InstrClap][]float64) {
	for d := range ev.hits {
		for _, h := range ev.hits[d] {
			at[d] = append(at[d], float64(h.frame)*hop)
		}
	}
	return at
}

// ripTrack is how a grid was decoded: the tracked beat's tempo and period in
// frames, the pulses a beat, the pulses tracked, the reading its bars are of,
// whether the beats were heard and the path; zero for a grid pinned
type ripTrack struct {
	bpm    float64
	period float64
	k      int
	pulses []int
	rd     ripReading
	heard  bool
	path   RipPath
}

// ripGridAlone is the grid margin at which the joint path is not run: a rip
// under no set reads the tracked path's grid alone, the heads' agreement with a
// grid lying between 0 and 2
const ripGridAlone = 2

// RipPath is what decoded a rip's grid: the Ripper's Grid; the onsets and the
// cues where no head is heard or the heads give no reading; or over the heads
// the beats tracked and the bars read over them, or the joint path
type RipPath int

const (
	PathPinned RipPath = iota
	PathCues
	PathTracked
	PathJoint
)

func (p RipPath) String() string { return [...]string{"pinned", "cues", "tracked", "joint"}[p] }

// grid is the bars the Ripper pins, or decodes from the frames and events, and
// their tempo; decoded over the whole recording, they reach what it ends on.
// Over the heads it is the tracked path's grid, or under a GridMargin below
// ripGridAlone the joint path's where the heads agree with it by GridMargin
// more than with that one, or either alone.
func (rp Ripper) grid(f *RipFrames, ev ripEvents, p RipParams, whole bool) (ripGrid, float64, ripTrack, error) {
	var bpm float64
	var g ripGrid
	var tr ripTrack
	if rp.Grid != nil && (rp.Grid.Downbeat >= 0 || rp.Grid.Beats != nil) {
		bpm = float64(rp.Grid.BPM)
		g = f.pinned(rp.Grid, rp.pinnedMeter())
		if gb := rp.Grid.Beats; len(gb) > 1 && bpm == 0 { // the mean of the beats given
			bpm = 60 / ((gb[len(gb)-1] - gb[0]) / float64(len(gb)-1)) * float64(g.m.Beat()) / StepsPerBeat
		}
	} else {
		bpm, tr = rp.track(f, p)
		need := (BeatsPerBar + 1) * tr.k
		if tr.heard { // heard beats' spans cut in k: the last beat starts none
			need = BeatsPerBar*tr.k + 1
		}
		if tr.heard == f.heard() && len(tr.pulses) >= need {
			var err error
			if g, bpm, tr.rd, err = f.meter(tr.pulses, tr.k, bpm, ev.hits, ev.root%12, ev.bass, ev.melody, rp.Meter, rp.Grid != nil, p); err != nil {
				return g, 0, tr, err
			}
		}
		if g.bars() > 0 {
			g = ev.reach(f, g, tr, whole)
		}
		if tr.heard && p.GridMargin < ripGridAlone {
			meters := ripJointMeters[:]
			if rp.Meter != nil {
				if err := rp.Meter.check(); err != nil {
					return g, 0, tr, fmt.Errorf("rip: %w", err)
				}
				meters = []Meter{*rp.Meter}
			}
			if gj, bj, tj := f.jointGrid(p, meters, rp.given(), -1, 0); gj.bars() > 0 {
				if gj = ev.reach(f, gj, tj, whole); g.bars() < 1 || f.heads(gj)-f.heads(g) > p.GridMargin {
					g, bpm, tr = gj, bj, tj
				}
			}
		}
		if g.bars() < 1 && f.heard() { // the heads give no reading: the cues', as before them
			return rp.grid(f.plain(), ev, p, whole)
		}
	}
	if g.bars() < 1 {
		return g, 0, tr, errors.New("rip: no full bar found")
	}
	return g, bpm, tr, nil
}

// reach lays bars before g's first, while something heard or a beat the head
// marks lies before it (pickup), and when whole after its last (closing)
func (ev ripEvents) reach(f *RipFrames, g ripGrid, tr ripTrack, whole bool) ripGrid {
	beats := f.markedBeats(tr.beats())
	g = g.pickup(slices.Concat(ev.heard(0), beats))
	if whole { // the notes as lay places them, their median lag out
		g = g.closing(ev.heard(g.shift(slices.Concat(ev.melody, ev.bass))), beats, f.frames())
	}
	return g
}

// heads is how far the heads agree with grid g: the beat head's mean at its
// beats, at its highest within a frame, and the downbeat head's at its lines
// (lineHead), over the beats on the frames the heads have heard
func (f *RipFrames) heads(g ripGrid) float64 {
	var on, lines float64
	var beats, at int
	for i := 0; i <= g.m.Beats()*g.bars(); i++ {
		b := g.beat(i)
		v, heard := f.lineHead(b)
		if b < 0 || !heard {
			continue
		}
		on, beats = on+peak(f.Beat, float64(b)), beats+1
		if i%g.m.Beats() == 0 {
			lines, at = lines+v, at+1
		}
	}
	return on/float64(max(beats, 1)) + lines/float64(max(at, 1))
}

// given is the quarter the Ripper's Grid gives the tempo at, in the sequencer's
// range, 0 for none
func (rp Ripper) given() float64 {
	if rp.Grid == nil {
		return 0
	}
	return float64(min(max(rp.Grid.BPM, MinBPM), MaxBPM))
}

// track is the beat over the frames, at the tempo the Ripper's Grid gives or
// the frames' own, the beat head's where one is heard, or the onsets' where the
// head marks none: its tempo, period, pulses a beat and the pulses tracked
func (rp Ripper) track(f *RipFrames, p RipParams) (bpm float64, tr ripTrack) {
	if rp.Grid != nil { // the tempo given, the beats tracked at it and the bar line decoded
		bpm = rp.given()
		tr.period = 60 / bpm / f.Hop
	} else {
		bpm, tr.period = f.tempo(p)
	}
	beats := f.beats(tr.period, p, -1)
	tr.path = PathCues
	if tr.heard = f.heard(); tr.heard {
		if on, _ := f.claims(beats); on <= 0.5 { // its beats rank over the frames between no more than chance
			return rp.track(f.plain(), p)
		}
		tr.path = PathTracked
	}
	tr.bpm, tr.k = bpm, f.tatum(tr.period, beats)
	tr.pulses = f.pulses(tr.period, tr.k, p, -1)
	return bpm, tr
}

// heard is whether the frames carry a beat and a downbeat head, a posterior at
// every frame, which the tempo, the beats and the bar lines are then read from
func (f *RipFrames) heard() bool {
	posterior := func(head []float64) bool {
		return len(head) == f.frames() && !slices.ContainsFunc(head, func(v float64) bool { return !(v >= 0 && v <= 1) })
	}
	return f.Beat != nil && posterior(f.Beat) && posterior(f.Downbeat)
}

// pulses are the k pulses a beat the bars are read over, from frame from when it
// is not negative: tracked on the onsets at a k-th of the period, or, where the
// beat is heard, the tracked beats' spans cut in k
func (f *RipFrames) pulses(period float64, k int, p RipParams, from int) []int {
	if f.heard() {
		return split(f.beats(period, p, from), k)
	}
	return f.beats(period/float64(k), p, from)
}

// plain is the frames without the heads, as the cues read them
func (f *RipFrames) plain() *RipFrames {
	g := *f
	g.Beat, g.Downbeat = nil, nil
	return &g
}

// above is how often a value of marked exceeds one of rest, a tie counting half:
// how surely a head ranks the frames a reading claims over those it leaves, the
// same however loud the head, and a half where it does no better than chance
func above(marked, rest []float64) float64 {
	if len(marked) == 0 || len(rest) == 0 {
		return 0.5
	}
	r := slices.Sorted(slices.Values(rest))
	var wins float64
	for _, v := range marked {
		under := sort.SearchFloat64s(r, v)
		wins += float64(under) + float64(sort.Search(len(r), func(i int) bool { return r[i] > v })-under)/2
	}
	return wins / float64(len(marked)*len(rest))
}

// ripProbes are where the beat head is read in each span between two tracked
// beats, as shares of it: the beat, its quarters, thirds and half
var ripProbes = [...]float64{0, 1. / 4, 1. / 3, 1. / 2, 2. / 3, 3. / 4}

// claims is how surely the beat head marks the beats over the probes of their
// spans (above), and the beats with their halves: whether it marks anything,
// and at a tempo given whether its beat is that quarter or its eighth.
func (f *RipFrames) claims(beats []int) (on, halves float64) {
	var at [][len(ripProbes)]float64
	for i := 0; i+1 < len(beats); i++ {
		var v [len(ripProbes)]float64
		for j, x := range ripProbes {
			v[j] = peak(f.Beat, float64(beats[i])+x*float64(beats[i+1]-beats[i]))
		}
		at = append(at, v)
	}
	claim := func(set ...int) float64 {
		var marked, rest []float64
		for _, v := range at {
			for j, x := range v {
				if slices.Contains(set, j) {
					marked = append(marked, x)
				} else {
					rest = append(rest, x)
				}
			}
		}
		return above(marked, rest)
	}
	return claim(0), claim(0, 3)
}

// lay lays the events on the grid as a rip at tempo bpm: its meter and key, each
// bar's chord, beats and drums, the notes on their steps shift frames early, as
// the pitch paths start late against the onsets the beats sit on, and the
// transcript of every note heard but those over p's highest key, which every
// stage and each note's brightness heard; loud is each drum's loudest hit
func (g ripGrid) lay(f *RipFrames, x []float64, ev ripEvents, bpm float64, shift int, loud [InstrClap]float64, p RipParams) *Rip {
	r := &Rip{BPM: int(math.Round(bpm)), Meter: g.m, Tuning: f.Tuning, Range: f.Pitches(), Root: ev.root, Scale: ev.scale, Downbeat: float64(g.lines[0]) * f.Hop, Bars: make([]RipBar, g.bars()), Params: p}
	for _, name := range ev.lines {
		r.Lines = append(r.Lines, RipLine{Name: name})
	}
	for b := range r.Bars {
		r.Bars[b].Lines = make([][]Step, len(r.Lines))
	}
	r.Progression = progression(f.barChroma(g), r.Root, r.Scale)
	r.Beats = make([]float64, g.m.Beats()*g.bars()+1)
	for i := range r.Beats {
		r.Beats[i] = float64(g.beat(i)) * f.Hop
	}
	loud = lineLoud(ev.hits, loud) // each whole line's loudest: a hit another piece takes leaves it as loud as on it
	hits := ev.hits
	for d, taken := range ev.pieces.taken { // the hits another piece takes leave their line
		if taken == nil {
			continue
		}
		hits[d] = nil
		for i, h := range ev.hits[d] {
			if !taken[i] {
				hits[d] = append(hits[d], h)
				continue
			}
			ev.trace.hit(StageBars, RipDropped, [...]RipWhy{InstrKick: WhyClap, InstrSnare: WhyClap, InstrHihat: WhyCymbal}[d], InstrumentType(d), h.frame, 0)
		}
	}
	g.drums(r, hits, loud, ev.trace)
	r.Drums = []RipHit{}
	heard := func(d InstrumentType, frame int, vel, length float64) {
		r.Drums = append(r.Drums, RipHit{Start: float64(frame) * f.Hop, Drum: d, Vel: vel, Length: length})
	}
	for d, hs := range hits {
		for _, h := range hs {
			heard(InstrumentType(d), h.frame, hitVel(h.strength, loud[d]), 0)
		}
	}
	for _, of := range [...]struct {
		drum InstrumentType
		hits []ripHit
	}{{InstrClap, ev.pieces.claps}, {InstrTom, ev.pieces.toms}} {
		for _, h := range of.hits {
			g.hit(r, of.drum, h.frame, h.strength, 0)
			heard(of.drum, h.frame, h.strength, 0)
		}
	}
	for _, h := range ev.pieces.laid {
		g.hit(r, h.drum, h.frame, h.vel, h.length)
		heard(h.drum, h.frame, h.vel, h.length)
	}
	slices.SortStableFunc(r.Drums, func(a, b RipHit) int { return cmpFloat(a.Start, b.Start) })
	for _, n := range slices.Concat(ev.melody, ev.bass) {
		g.place(r, n.moved(-shift), func(b *RipBar) *[]Step { return b.part(n.line) })
	}
	f.bright(x, ev.melody, ev.bass)
	for i, ns := range [2][]ripNote{ev.melody, ev.bass} {
		for _, n := range ns {
			if i == 1 {
				n.bright = RipUnmeasured
			}
			note := n.note(f.Hop)
			note.Voice = f.voice(n.said)
			r.Notes = append(r.Notes, note)
		}
	}
	slices.SortFunc(r.Notes, func(a, b RipNote) int { return cmp.Compare(a.Start, b.Start) })
	if p.HighestKey > 0 { // taken out last, so every other note and step keeps its place and its order
		for _, n := range slices.Concat(ev.melody, ev.bass) {
			if !p.writes(n.midi) {
				ev.trace.note(StageHighest, RipDropped, WhyNone, n)
			}
		}
		over := func(s Step) bool { return !p.writes(StepPitch(r.Root, r.Scale, s.Deg, s.Oct, s.Acc)) }
		for b := range r.Bars {
			bar := &r.Bars[b]
			for l := range bar.Lines {
				bar.Lines[l] = slices.DeleteFunc(bar.Lines[l], over)
			}
			bar.Bass = slices.DeleteFunc(bar.Bass, over)
		}
		r.Notes = slices.DeleteFunc(r.Notes, func(n RipNote) bool { return !p.writes(n.MIDI) })
	}
	return r
}

// bright sets each melody-register note's share of its fundamental in its
// first partials' magnitudes, each partial averaged over the note's frames of
// the recording x (at RipRate) on which no partial of a note under the frame's
// window, melody or bass, falls within its spread; a note whose fundamental is
// covered on every frame is RipUnmeasured
func (f *RipFrames) bright(x []float64, melody, bass []ripNote) {
	all := slices.Concat(melody, bass)
	reach := int(float64(ripBrightN/2) / RipRate / f.Hop) // frames a window spans either side
	near := make([][]int, f.frames())                     // the notes under each frame's window
	for i, n := range all {
		for t := max(n.start-reach, 0); t < min(n.end+reach, len(near)); t++ {
			near[t] = append(near[t], i)
		}
	}
	tune := math.Pow(2, f.Tuning/1200)
	freq := func(i int) float64 { return NoteFreq(all[i].midi) * tune }
	binHz := float64(RipRate) / ripBrightN
	type partials struct{ sum, frames [ripBrightPartials]float64 }
	acc := make([]partials, len(melody))
	s := newSTFT(ripBrightN)
	for t, ns := range near {
		measured := func(i int) bool { return i < len(melody) && all[i].start <= t && t < all[i].end }
		if !slices.ContainsFunc(ns, measured) {
			continue
		}
		mag := s.at(x, int(math.Round(float64(t)*f.Hop*RipRate)))
		for _, i := range ns {
			if !measured(i) {
				continue
			}
		partial:
			for k := range ripBrightPartials {
				hz := float64(k+1) * freq(i)
				hi := int(hz * (1 + ripBrightSpread) / binHz)
				if hi >= len(mag) {
					break
				}
				for _, j := range ns {
					for h := 1; j != i && h <= ripBrightPartials; h++ {
						if math.Abs(float64(h)*freq(j)-hz) <= ripBrightSpread*hz {
							continue partial
						}
					}
				}
				lo := min(int(math.Ceil(hz*(1-ripBrightSpread)/binHz)), hi) // under 90 Hz the spread holds no bin
				acc[i].sum[k] += slices.Max(mag[lo : hi+1])
				acc[i].frames[k]++
			}
		}
	}
	for i, a := range acc {
		melody[i].bright = RipUnmeasured
		if a.frames[0] == 0 {
			continue
		}
		var total float64
		for k, n := range a.frames {
			if n > 0 {
				total += a.sum[k] / n
			}
		}
		if total > 0 {
			melody[i].bright = a.sum[0] / a.frames[0] / total
		}
	}
}

// MelDistance is how far two sets of mel frames are apart, the mean squared
// band difference over the longer's frames, the shorter silent past its end, so
// a note that rings on or dies early pays for it.
func MelDistance(a, b [][]float32) float64 {
	n := max(len(a), len(b))
	if n == 0 {
		return 0
	}
	var sum float64
	var count int
	for t := range n {
		var fa, fb []float32
		if t < len(a) {
			fa = a[t]
		}
		if t < len(b) {
			fb = b[t]
		}
		bands := max(len(fa), len(fb))
		for k := range bands {
			var x, y float64
			if k < len(fa) {
				x = float64(fa[k])
			}
			if k < len(fb) {
				y = float64(fb[k])
			}
			sum += (x - y) * (x - y)
			count++
		}
	}
	return sum / float64(max(count, 1))
}

// BarDistance is how far two bars are apart, the steps one has and the other
// lacks over the steps either has, a hit by its drum, step and length and a note
// by its step and pitch: zero for the same bar, one for bars sharing nothing.
func BarDistance(a, b *RipBar) float64 {
	type key struct {
		part, pos, deg, oct, acc int
		length                   float64
	}
	keys := func(bar *RipBar) map[key]bool {
		m := map[key]bool{}
		for d := range bar.Drums {
			for _, s := range bar.Drums[d] {
				m[key{d, s.Pos, 0, 0, 0, s.Length}] = true
			}
		}
		for _, line := range bar.Lines {
			for _, s := range line {
				m[key{10, s.Pos, s.Deg, s.Oct, s.Acc, 0}] = true
			}
		}
		for _, s := range bar.Bass {
			m[key{11, s.Pos, s.Deg, s.Oct, s.Acc, 0}] = true
		}
		return m
	}
	ka, kb := keys(a), keys(b)
	union, differ := len(ka), 0
	for k := range kb {
		if ka[k] {
			continue
		}
		union++
		differ++
	}
	for k := range ka {
		if !kb[k] {
			differ++
		}
	}
	if union == 0 {
		return 0
	}
	return float64(differ) / float64(union)
}

// voiceOf is the voice a line's notes were heard played with, their mean by
// length: of what each was said to be played by where the front end told any, on
// the wave of the highest share; else of the frames' genes over each, on a modal
// bank whatever wave the frame's head names, as it names saw through a phone's
// narrow band. Nil when the front end named none.
func voiceOf(notes []ripNote) *VoiceDef {
	wave, genes := "modal", lengthMean(notes, func(n ripNote) []float64 { return n.said })
	if genes != nil {
		names, waves := len(RipFamilies)-1, len(VoiceWaves)
		shares := genes[names : names+waves]
		wave, genes = VoiceWaves[slices.Index(shares, slices.Max(shares))], genes[names+waves:]
	} else if genes = lengthMean(notes, func(n ripNote) []float64 { return n.voice }); genes == nil {
		return nil
	}
	v := VoiceFromGenes(wave, genes)
	v.Unison = 1 // the genes' mean lands on two, and two detuned oscillators beat as a slow swell
	lasting(v, notes)
	return v
}

// lengthMean is the mean of what of gives for each note, by the notes' lengths;
// nil where it gives none
func lengthMean(notes []ripNote, of func(ripNote) []float64) []float64 {
	var sum []float64
	var total float64
	for _, n := range notes {
		v := of(n)
		if v == nil {
			continue
		}
		if sum == nil {
			sum = make([]float64, len(v))
		}
		w := float64(n.end - n.start)
		for i, x := range v {
			sum[i] += x * w
		}
		total += w
	}
	if total == 0 {
		return nil
	}
	for i := range sum {
		sum[i] /= total
	}
	return sum
}

// lasting raises a voice's natural fade to its line's long notes, still within 12 dB
// of their start at their end: the heads' mean genes would fade them before their release.
func lasting(v *VoiceDef, notes []ripNote) {
	lens, keys := make([]int, 0, len(notes)), make([]int, 0, len(notes))
	for _, n := range notes {
		lens, keys = append(lens, n.end-n.start), append(keys, n.midi)
	}
	slices.Sort(lens)
	slices.Sort(keys)
	tau := float64(lens[len(lens)*9/10]) * float64(RipHop) / float64(RipRate) / 1.4
	at := math.Pow(keyRefHz/(440*math.Pow(2, float64(keys[len(keys)/2]-69)/12)), v.DecayTrack)
	v.DecayTime = min(max(v.DecayTime, tau/at), 4)
	v.Ring = min(max(v.Ring, 6.9*tau/at), 8)
}

// Voices is the voices the rip heard its lines played with, named after name as
// Patterns names their tracks (LineVoice); none for a front end without a voice head.
func (r *Rip) Voices(name string) []*VoiceDef {
	var out []*VoiceDef
	for l, line := range r.Lines {
		if line.Voice != nil {
			v := line.Voice.Clone()
			v.Name = r.LineVoice(name, l)
			out = append(out, v)
		}
	}
	if r.BassVoice != nil {
		v := r.BassVoice.Clone()
		v.Name = r.LineVoice(name, -1)
		out = append(out, v)
	}
	return out
}

// LineVoice is the name of the voice line l over the bass plays on in a song or
// patterns named name, <name>_<line>_voice, and the bass line's for l of -1
func (r *Rip) LineVoice(name string, l int) string {
	if l < 0 {
		return name + "_bass_voice"
	}
	return name + "_" + r.Lines[l].Name + "_voice"
}

// Patterns writes the rip as patterns of up to bars bars each, named
// <name>_beat_<n>, <name>_melody_<n> and <name>_bass_<n>, in a group of their
// own and no tier, so they play where they are placed; a window with nothing in
// a part has no pattern for it. A line's track names the voice Voices heard for
// it, or the lead and the bass when none was.
func (r *Rip) Patterns(name string, bars int) []*PatternDef {
	bars = min(max(bars, 1), MaxPatternLen/r.Meter.Steps())
	var out []*PatternDef
	for w := 0; w*bars < len(r.Bars); w++ {
		lo, hi := w*bars, min((w+1)*bars, len(r.Bars))
		for part := range RipParts {
			if p := r.Pattern(fmt.Sprintf("%s_%s_%d", name, RipPartNames[part], w+1), name, part, lo, hi); p != nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// analysis is the package's own front end, reached by RipTestHarness alone: no
// rip a person runs reaches it, and it is the tests' until they stand on small
// fixture models, then removed (doc/todo.md). Each frame splits into harmonic and
// percussive parts by medians across time and frequency, the drums where the
// percussive part rose, the pitches by a harmonic salience.
type analysis struct{}

// RipTestHarness is the package's analysis as a front end, the tests' alone: no
// rip a person runs reaches it, and it goes once the tests stand on small fixture
// models (doc/todo.md).
func RipTestHarness() RipLiveFrontEnd { return analysis{} }

// RipHarnessKeys are the keys of RipParams only the analysis reads: a set that
// names one loads, and no rip with models reads it.
var RipHarnessKeys = []string{"kick_share", "snare_share", "snare_noise", "hat_share", "harmonics", "harmonic_decay", "compress", "second_voice", "cross"}

func (analysis) Hear(x []float64, rate int, p RipParams) (*RipFrames, error) {
	x = resample(x, rate, RipRate)
	e := newAnalysisEar(p)
	e.tune(x)
	f, _ := e.Hear(x)
	rest, _ := e.Close()
	f.extend(rest)
	f.flux(e.peak)
	return f, nil
}

// Ear is the analysis as a recording plays: the frames it gives the whole, the
// tuning read over the first ripEarTune seconds and held, the onset strength's
// bands against their loudest so far.
func (analysis) Ear(p RipParams, spectrum bool) (RipEar, error) {
	e := newAnalysisEar(p)
	if spectrum {
		e.edges, e.mel = melEdges(), make([]float64, RipMelBands)
	}
	return e, nil
}

// ripEarTune is the seconds a live analysis reads the tuning over before it
// hears a frame, or the whole recording when shorter
const ripEarTune = 8

// The bass register is also read from a window four times longer, whose bins tell
// neighboring semitones apart at 110 Hz where the short window's main lobe spans
// two and the pitch path wobbles between them; its bins reach the third partial of
// the register's top, and its harmonic part is split by the same medians, the one
// across frequency over four times the bins since they are four times as fine.
const (
	ripLongN    = 4 * RipN
	ripLongHz   = float64(RipRate) / ripLongN
	ripLongFreq = 4*ripKernel + 1
)

// analysisEar is the analysis heard as the samples arrive: each frame of both
// windows pushed once the long one's samples are in, and finished ripKernel/2
// frames later, the medians across time then holding the frames around it; a
// frame is given once the next is finished, as its drums read the next one's rise.
type analysisEar struct {
	p      RipParams
	tuning float64
	tuned  bool
	x      []float64 // samples from x0 on: what the next frames' windows read
	x0, n  int       // n samples heard
	t      int       // the next frame to push
	// both windows' transforms, their last ripKernel frames' spectra and the
	// medians over them
	short, long          *stft
	ring, longRing       [][]float64
	timeMed, longMed     []*slidingMedian
	freqMed, longFreqMed *slidingMedian
	// a frame's parts and reads, kept from frame to frame
	hm, pm, prevPM, lp, prevLP, hrow, prow, canceled []float64
	longHrow, longProw, longC, weights, pitchHz      []float64
	gamma                                            float64
	subBin, loBin, midBin, hatBin                    int
	// the frames finished, the last waiting on the next one's rise; its rise
	// under 100 Hz, to 200 Hz, to 4 kHz and over 5 kHz; each onset band's loudest
	out  *RipFrames
	rise [4]float64
	peak [3]float64
	// the mel bands' edges and a frame's energies, when the spectrum is asked
	edges, mel []float64
}

func newAnalysisEar(p RipParams) *analysisEar {
	const bins = RipN/2 + 1
	longBins := int(NoteFreq(RipBassTop)*3/ripLongHz) + 3
	binHz := float64(RipRate) / RipN
	e := &analysisEar{p: p, short: newSTFT(RipN), long: newSTFT(ripLongN),
		freqMed: newSlidingMedian(ripKernel), longFreqMed: newSlidingMedian(ripLongFreq),
		hm: make([]float64, bins), pm: make([]float64, bins), prevPM: make([]float64, bins), lp: make([]float64, bins), prevLP: make([]float64, bins),
		hrow: make([]float64, bins), prow: make([]float64, bins), canceled: make([]float64, bins),
		longHrow: make([]float64, longBins), longProw: make([]float64, longBins), longC: make([]float64, longBins),
		weights: make([]float64, max(p.Harmonics, 1)), pitchHz: make([]float64, RipPitches),
		subBin: int(ripSubHz / binHz), loBin: int(ripKickHz / binHz), midBin: int(ripSnareHz / binHz), hatBin: int(ripHatHz / binHz),
		out: &RipFrames{Hop: RipFrameSec, Range: RipRange{RipMinMIDI, RipMaxMIDI}}, peak: [3]float64{1e-9, 1e-9, 1e-9}}
	for range ripKernel {
		e.ring = append(e.ring, make([]float64, bins))
		e.longRing = append(e.longRing, make([]float64, longBins))
	}
	for range bins {
		e.timeMed = append(e.timeMed, newSlidingMedian(ripKernel))
	}
	for range longBins {
		e.longMed = append(e.longMed, newSlidingMedian(ripKernel))
	}
	for h := range e.weights {
		e.weights[h] = math.Pow(p.HarmonicDecay, float64(h))
	}
	// under one, the harmonic spectrum is flattened before the salience, so the
	// partials saturation piles on a note do not outweigh its fundamental
	if e.gamma = p.Compress; e.gamma <= 0 || e.gamma > 1 {
		e.gamma = 1
	}
	return e
}

// tune reads the tuning over x, the recording's first samples, and places the
// pitches by it
func (e *analysisEar) tune(x []float64) {
	e.tuning, e.tuned = tuning(x), true
	for i := range e.pitchHz { // the pitches where the recording's tuning puts them
		e.pitchHz[i] = NoteFreq(RipMinMIDI+i) * math.Pow(2, e.tuning/1200)
	}
}

// Hear takes the next samples at RipRate and returns the frames they finish
func (e *analysisEar) Hear(x []float64) (*RipFrames, error) {
	e.x = append(e.x, x...)
	e.n += len(x)
	if !e.tuned {
		if e.n < ripEarTune*RipRate {
			return e.give(), nil
		}
		e.tune(e.x[:ripEarTune*RipRate])
	}
	for ; e.t*RipHop+ripLongN/2 <= e.n; e.t++ {
		e.push(e.t, false)
	}
	if drop := e.t*RipHop - ripLongN/2 - e.x0; drop > 0 { // what no window reads again
		e.x, e.x0 = e.x[:copy(e.x, e.x[drop:])], e.x0+drop
	}
	return e.give(), nil
}

// Close finishes the frames whose windows run past the recording's end, the
// spectrum past it silent, and the last frames' medians over the silence after
func (e *analysisEar) Close() (*RipFrames, error) {
	if !e.tuned {
		e.tune(e.x)
	}
	frames := (e.n + RipHop - 1) / RipHop
	for ; e.t < frames+ripKernel/2; e.t++ {
		e.push(e.t, e.t >= frames)
	}
	if e.out.frames() < len(e.out.Chroma) {
		e.onset(e.rise)
	}
	return e.give(), nil
}

// give hands out the frames finished whole, keeping the one waiting
func (e *analysisEar) give() *RipFrames {
	n := e.out.frames()
	f := *e.out
	f.cut(0, n)
	e.out.cut(n, len(e.out.Chroma))
	f.Tuning = e.tuning
	return &f
}

// push takes frame t of both windows, or silence past the end, and finishes the
// frame ripKernel/2 before it
func (e *analysisEar) push(t int, silent bool) {
	const half = ripKernel / 2
	row, longRow := e.ring[t%ripKernel], e.longRing[t%ripKernel]
	if silent {
		clear(row)
		clear(longRow)
	} else {
		copy(row, e.short.at(e.x, t*RipHop-e.x0))
		copy(longRow, e.long.at(e.x, t*RipHop-e.x0))
	}
	for k, v := range row {
		e.timeMed[k].push(v)
	}
	for k, v := range longRow {
		e.longHrow[k] = e.longMed[k].push(v)
	}
	if c := t - half; c >= 0 {
		e.finish(c)
	}
}

// longHarmonic is frame c's harmonic magnitude over the long window's bins
func (e *analysisEar) longHarmonic(c int) []float64 {
	const fk = ripLongFreq
	src := e.longRing[c%ripKernel]
	bins := len(src)
	e.longFreqMed.reset()
	for k := 0; k < bins+fk/2; k++ {
		v := 0.0
		if k < bins {
			v = src[k]
		}
		m := e.longFreqMed.push(v)
		if j := k - fk/2; j >= 0 {
			e.longProw[j] = m
		}
	}
	h := e.longC
	for k := range h {
		h2, p2 := e.longHrow[k]*e.longHrow[k], e.longProw[k]*e.longProw[k]
		h[k] = src[k] * h2 / (h2 + p2 + 1e-12)
	}
	// under one, the long window's harmonic part is flattened as the short one's
	if e.gamma < 1 {
		for k, v := range h {
			h[k] = math.Pow(v, e.gamma)
		}
	}
	return h
}

// partialIn reads the magnitude at a frequency between the bins of a transform
// of the given bin width, which tells neighboring semitones apart where a bin
// is wider than one; zero past the band
func partialIn(m []float64, hz, width float64) float64 {
	pos := hz / width
	b := int(pos)
	if b+1 >= len(m) {
		return 0
	}
	frac := pos - float64(b)
	return m[b]*(1-frac) + m[b+1]*frac
}

// salienceIn sums a pitch's partials, each weighted by its rank, scaled down as
// the fundamental falls short of the strongest partial, which a note's own octave
// above and a bass's second partial both do
func (e *analysisEar) salienceIn(m []float64, width, f0 float64, n int) float64 {
	var s, top float64
	for h := 0; h < n && h < len(e.weights); h++ {
		v := partialIn(m, f0*float64(h+1), width)
		s, top = s+e.weights[h]*v, max(top, v)
	}
	if top > 0 {
		s *= min(1, partialIn(m, f0, width)/(0.3*top))
	}
	return s
}

// finish splits frame c into its harmonic and percussive parts and reads them:
// each onset band's flux and rise, the salience and the chroma
func (e *analysisEar) finish(c int) {
	const bins, half = RipN/2 + 1, ripKernel / 2
	binHz := float64(RipRate) / RipN
	f := e.out
	row := e.ring[c%ripKernel]
	if e.edges != nil {
		melBands(row, e.edges, e.mel)
		for _, v := range e.mel {
			f.Spectrum = append(f.Spectrum, float32(v))
		}
	}
	for k := range e.hrow {
		e.hrow[k] = e.timeMed[k].sorted[len(e.timeMed[k].sorted)/2]
	}
	e.freqMed.reset()
	for k := 0; k < bins+half; k++ {
		v := 0.0
		if k < bins {
			v = row[k]
		}
		m := e.freqMed.push(v)
		if j := k - half; j >= 0 {
			e.prow[j] = m
		}
	}
	var fl, fm, fh, rs, rl, rm, rh float64
	for k := range row {
		h2, p2 := e.hrow[k]*e.hrow[k], e.prow[k]*e.prow[k]
		mask := h2 / (h2 + p2 + 1e-12)
		e.hm[k], e.pm[k] = row[k]*mask, row[k]*(1-mask)
		if e.gamma < 1 {
			e.hm[k] = math.Pow(e.hm[k], e.gamma)
		}
		e.lp[k] = math.Log1p(100 * e.pm[k])
		d := max(e.lp[k]-e.prevLP[k], 0)
		r := max(e.pm[k]-e.prevPM[k], 0)
		switch {
		case k < e.subBin:
			fl, rs = fl+d, rs+r
		case k < e.loBin:
			fl, rl = fl+d, rl+r
		case k < e.midBin:
			fm, rm = fm+d, rm+r
		case k >= e.hatBin:
			fh, rh = fh+d, rh+r
		}
	}
	e.prevLP, e.lp = e.lp, e.prevLP
	e.prevPM, e.pm = e.pm, e.prevPM
	rise := [4]float64{rs, rl, rm, rh}
	if f.frames() < len(f.Chroma) { // the frame waiting reads its drums off this one's rise too
		e.onset([4]float64{max(e.rise[0], rs), max(e.rise[1], rl), max(e.rise[2], rm), max(e.rise[3], rh)})
	}
	e.rise = rise
	for i, v := range [3]float64{fl, fm, fh} {
		f.bands[i] = append(f.bands[i], v)
		e.peak[i] = max(e.peak[i], v)
	}
	// the chroma reads every pitch's full series: a ghost an octave up shares
	// the pitch class of what casts it
	var ch, bch [12]float64
	for i, f0 := range e.pitchHz {
		ch[(RipMinMIDI+i)%12] += e.salienceIn(e.hm, binHz, f0, len(e.weights))
	}
	// the bass is the strongest pitch of its register by its first partials,
	// read from the long window; those partials come out of what the melody
	// is read from
	longRow := e.longHarmonic(c)
	bass, second, bassAt, secondAt := -1, -1, 0.0, 0.0
	for i := 0; i < RipBassTop-RipMinMIDI; i++ {
		// the short window says when the register sounds, the long one which
		// semitone: their geometric mean keeps the long window's pitch and the
		// short window's onsets and ends
		s := math.Sqrt(e.salienceIn(e.hm, binHz, e.pitchHz[i], 3) * e.salienceIn(longRow, ripLongHz, e.pitchHz[i], 3))
		f.Salience = append(f.Salience, float32(s))
		bch[(RipMinMIDI+i)%12] += s
		switch {
		case s > bassAt:
			bass, second, bassAt, secondAt = i, bass, s, bassAt
		case s > secondAt:
			second, secondAt = i, s
		}
	}
	// the bass's partials come out of what the melody is read from; a
	// neighbor nearly as strong, the other bin of a wobble, loses its too
	copy(e.canceled, e.hm)
	for _, i := range []int{bass, second} {
		if i < 0 || i == second && (secondAt < 0.7*bassAt || second-bass > 2 || bass-second > 2) {
			continue
		}
		for h := 1; h <= 3; h++ {
			if b := int(e.pitchHz[i]*float64(h)/binHz + 0.5); b+1 < bins && b >= 1 {
				e.canceled[b-1], e.canceled[b], e.canceled[b+1] = 0, 0, 0
			}
		}
	}
	for i := RipBassTop - RipMinMIDI; i < RipPitches; i++ {
		f.Salience = append(f.Salience, float32(e.salienceIn(e.canceled, binHz, e.pitchHz[i], len(e.weights))))
	}
	f.Chroma, f.BassChroma = append(f.Chroma, ch), append(f.BassChroma, bch)
}

// onset gives the waiting frame its onset strength, each band's flux against its
// loudest, the kick's counting double and the hihat's half so a broadband hat does
// not outvote the beat's drum; and each drum's, its band's flux where the rise over
// this frame and the next sits as its does: a kick's under 100 Hz, a hihat's over
// 5 kHz, a snare's between with some noise over 5 kHz, which a kick's click lacks.
func (e *analysisEar) onset(rise [4]float64) {
	f, p := e.out, e.p
	t := f.frames()
	lo, mid, hi := f.bands[0][t], f.bands[1][t], f.bands[2][t]
	f.Flux = append(f.Flux, 2*lo/e.peak[0]+mid/e.peak[1]+0.5*hi/e.peak[2])
	var kick, snare, hat float64
	if sum := rise[0] + rise[1] + rise[2] + rise[3]; sum != 0 {
		sub, midShare, hiShare := rise[0]/sum, rise[2]/sum, rise[3]/sum
		if sub >= p.KickShare {
			kick = lo
		}
		if midShare >= p.SnareShare && hiShare >= p.SnareNoise && hiShare < p.HatShare {
			snare = mid
		}
		if hiShare >= p.HatShare {
			hat = hi
		}
	}
	f.Onset[InstrKick] = append(f.Onset[InstrKick], kick)
	f.Onset[InstrSnare] = append(f.Onset[InstrSnare], snare)
	f.Onset[InstrHihat] = append(f.Onset[InstrHihat], hat)
}

// flux sets each frame's onset strength from its bands against the loudest
// given, the recording's or what was heard of it
func (f *RipFrames) flux(peak [3]float64) {
	if f.bands[0] == nil {
		return
	}
	for t := range f.Flux {
		f.Flux[t] = 2*f.bands[0][t]/peak[0] + f.bands[1][t]/peak[1] + 0.5*f.bands[2][t]/peak[2]
	}
}

func (m *slidingMedian) reset() {
	m.n, m.pos = 0, 0
	m.sorted = m.sorted[:0]
}

// MelFrames is a recording as log-mel frames, which a fit and a fidelity compare:
// the rip's frame grid, RipMelBands triangular bands from 30 Hz to the top of the
// band on the mel scale, the energy under each as log1p of a hundred times it,
// the recording's peak at one so a level change is not a different sound.
func MelFrames(x []float64, rate int) [][]float32 {
	x = resample(x, rate, RipRate)
	m := NewMelStream()
	for _, v := range x {
		m.scale = max(m.scale, math.Abs(v))
	}
	e := append(m.Write(x), m.Close()...)
	out := make([][]float32, len(e))
	for t, bands := range e {
		out[t] = make([]float32, RipMelBands)
		for b, v := range bands {
			out[t][b] = float32(math.Log1p(100 * v))
		}
	}
	return out
}

// MelStream is MelFrames as a recording plays, its samples as they are: Write
// takes its next samples at RipRate and returns the frames they finish, Close
// those its end finishes, each band's energy before the logarithm. MelFrames'
// value is float32(log1p(100·energy/peak²)) of these, the peak the recording's
// loudest sample, to rounding.
type MelStream struct {
	s     *stft
	frame []float64 // the samples under a frame's window, over scale
	x     []float64 // samples from x0 on: what the next frames' windows read
	x0, n int
	t     int     // the next frame
	scale float64 // what the samples are divided by, none at zero: MelFrames' loudest
	edges []float64
}

// NewMelStream starts a stream at the recording's first sample
func NewMelStream() *MelStream {
	return &MelStream{s: newSTFT(RipN), frame: make([]float64, RipN), edges: melEdges()}
}

// melEdges is the mel bands' edges in the transform's bins: RipMelBands
// triangles from 30 Hz to the top of the band, evenly apart on the mel scale
func melEdges() []float64 {
	mel := func(hz float64) float64 { return 2595 * math.Log10(1+hz/700) }
	hz := func(m float64) float64 { return 700 * (math.Pow(10, m/2595) - 1) }
	lo, hi := mel(30), mel(RipRate/2)
	edges := make([]float64, RipMelBands+2)
	for i := range edges {
		edges[i] = hz(lo+(hi-lo)*float64(i)/float64(RipMelBands+1)) * RipN / RipRate // in bins
	}
	return edges
}

// Write takes the next samples at RipRate and returns the frames they finish
func (m *MelStream) Write(x []float64) [][]float64 {
	m.x = append(m.x, x...)
	m.n += len(x)
	var out [][]float64
	for ; m.t*RipHop+RipN/2 <= m.n; m.t++ {
		out = append(out, m.bands(m.t))
	}
	if drop := m.t*RipHop - RipN/2 - m.x0; drop > 0 {
		m.x, m.x0 = m.x[:copy(m.x, m.x[drop:])], m.x0+drop
	}
	return out
}

// Close returns the frames whose windows run past the recording's end, silent there
func (m *MelStream) Close() [][]float64 {
	var out [][]float64
	for ; m.t*RipHop < m.n; m.t++ {
		out = append(out, m.bands(m.t))
	}
	return out
}

// bands is frame t's energy under each band, its samples over scale
func (m *MelStream) bands(t int) []float64 {
	const bins = RipN/2 + 1
	for i := range m.frame {
		m.frame[i] = 0
		if j := t*RipHop - RipN/2 + i; j >= 0 && j < m.n {
			m.frame[i] = m.x[j-m.x0]
			if m.scale > 0 {
				m.frame[i] /= m.scale
			}
		}
	}
	out := make([]float64, RipMelBands)
	melBands(m.s.at(m.frame, RipN/2), m.edges, out)
	return out
}

// melBands sets out to the energy under each mel band of a frame's magnitude
// spectrum
func melBands(mag, edges, out []float64) {
	const bins = RipN/2 + 1
	scale := 1 / float64(RipN/4) // a unit sine's peak magnitude under the window
	for b := range RipMelBands {
		l, c, r := edges[b], edges[b+1], edges[b+2]
		var e float64
		for k := max(int(l), 0); k <= int(r) && k < bins; k++ {
			var w float64
			switch fk := float64(k); {
			case fk < l || fk > r:
			case fk <= c:
				w = (fk - l) / max(c-l, 1e-9)
			default:
				w = (r - fk) / max(r-c, 1e-9)
			}
			v := mag[k] * scale
			e += w * v * v
		}
		out[b] = e
	}
}

// tuning is the cents a recording's pitches sit off equal temperament at A440:
// over windows four times the frame, whose bins resolve it, every spectral peak
// from 55 Hz to 2.5 kHz votes its offset from the nearest semitone with its
// height, around the circle of a semitone; the mean's angle, zero when the
// votes agree on no offset, as noise and drums do not.
func tuning(x []float64) float64 {
	const n = 4 * RipN
	binHz := float64(RipRate) / n
	var re, im, sum float64
	spectrogram(x, n, n/2, func(_ int, mag []float64) {
		var top float64
		for _, v := range mag {
			top = max(top, v)
		}
		for k := max(int(55/binHz), 1); k <= int(2500/binHz) && k+1 < len(mag); k++ {
			if mag[k] <= mag[k-1] || mag[k] < mag[k+1] || mag[k] < 0.05*top {
				continue
			}
			a, b, c := math.Log(mag[k-1]+1e-12), math.Log(mag[k]+1e-12), math.Log(mag[k+1]+1e-12)
			peak := float64(k)
			if d := a - 2*b + c; d != 0 {
				peak += 0.5 * (a - c) / d
			}
			angle := 2 * math.Pi * 12 * math.Log2(peak*binHz/440)
			re, im, sum = re+mag[k]*math.Cos(angle), im+mag[k]*math.Sin(angle), sum+mag[k]
		}
	})
	if sum == 0 || math.Hypot(re, im)/sum < 0.3 {
		return 0
	}
	return math.Atan2(im, re) / (2 * math.Pi) * 100
}

// tempo is the lag the onset strength repeats at, the beat head's where one is
// heard, from 240 bpm to 60, under a log-Gaussian prior on the tempo and a comb
// that credits a lag with its multiples: the onsets' its double (TempoComb), the
// head's, which marks the beat and little between, four as a plain tracker reads
// it (BeatComb2 to 4). The onsets' is folded into the tracker's range; the head's
// is cut to the finest beat it marks, so the recording and not the prior parts a
// lag from its half or third. The period is in frames.
func (f *RipFrames) tempo(p RipParams) (bpm, period float64) {
	o, heard := f.beaten(), f.heard()
	minLag, maxLag := int(60/(240*f.Hop)), int(60/(60*f.Hop))
	acf := func(lag int) float64 {
		var s float64
		for t := lag; t < len(o); t++ {
			s += o[t] * o[t-lag]
		}
		return s / float64(max(len(o)-lag, 1))
	}
	comb := []float64{1, p.TempoComb}
	if heard {
		comb = []float64{1, p.BeatComb2, p.BeatComb3, p.BeatComb4}
	}
	score := func(lag int) float64 {
		b := 60 / (float64(lag) * f.Hop)
		prior := math.Exp(-0.5 * math.Pow(math.Log2(b/p.TempoPrior)/p.TempoWidth, 2))
		var s float64
		for k, w := range comb {
			if k == 0 || (k+1)*lag < len(o) {
				s += w * acf((k+1)*lag)
			}
		}
		return s * prior
	}
	best, bestScore := minLag, -1.0
	for lag := minLag; lag <= maxLag; lag++ {
		if s := score(lag); s > bestScore {
			best, bestScore = lag, s
		}
	}
	lag := float64(best)
	if best < maxLag { // the peak between its neighbors, at the bound's edge too where it is the higher
		l, c, r := score(best-1), score(best), score(best+1)
		if d := l - 2*c + r; d < 0 && l <= c {
			lag += 0.5 * (l - r) / d
		}
	}
	if heard {
		lag = f.finest(lag, p)
	}
	bpm = 60 / (lag * f.Hop)
	for !heard && bpm < ripTempoMin {
		bpm *= 2
	}
	for !heard && bpm > ripTempoMax {
		bpm /= 2
	}
	return bpm, 60 / (bpm * f.Hop)
}

// finest is the finest beat the beat head marks from a lag of per frames: its
// beats' spans cut in two, or in three, where the head on the cuts stands from
// its level between them toward its level on the beats by BeatCut2 or BeatCut3;
// halves no faster than 240 a minute, a quarter's bound, and thirds to 480, the
// eighths of a compound meter's dotted quarter
func (f *RipFrames) finest(per float64, p RipParams) float64 {
	cut := [...]float64{p.BeatCut2, p.BeatCut3}
	for {
		beats := f.beats(per, p, -1)
		by := 0
		for _, d := range [...]int{2, 3} {
			if per/float64(d) >= 60/(float64(240*(d-1))*f.Hop) && len(beats) > 2 {
				if on, at, between := f.marked(beats, d); at > between+cut[d-2]*(on-between) {
					by = d
					break
				}
			}
		}
		if by == 0 {
			return per
		}
		per /= float64(by)
	}
}

// marked is the beat head's mean on the beats, on the points cutting their spans
// in d, and on those halfway between the cuts
func (f *RipFrames) marked(beats []int, d int) (on, at, between float64) {
	var n float64
	for i := 0; i+1 < len(beats); i++ {
		span := float64(beats[i+1] - beats[i])
		on += peak(f.Beat, float64(beats[i]))
		for j := 1; j < 2*d; j++ {
			v := peak(f.Beat, float64(beats[i])+float64(j)*span/float64(2*d))
			if j%2 == 0 {
				at += v / float64(d-1)
			} else {
				between += v / float64(d)
			}
		}
		n++
	}
	return on / n, at / n, between / n
}

// ripTempoMin and ripTempoMax bound the beat the tracker follows on the onsets:
// the bars read over it name a tempo of their own, half or double, within the
// sequencer's wider range.
const (
	ripTempoMin = 80
	ripTempoMax = 200
)

// ripPulseMin is the fewest frames a tracked pulse spans, about 140 ms;
// ripTatumShare how much of the beat's onset autocorrelation a subdivision's
// must hold, at a local peak, to be the pulse tracked; ripThirds how much more
// onset each third of a beat holds than its quarters, or half its middle, for
// the beat to be a dotted quarter rather than swung
const (
	ripPulseMin   = 12
	ripTatumShare = 0.5
	ripThirds     = 1.5
)

// tatum is how many pulses the tracker follows in a beat of period frames:
// three when the beats hold onsets on both their thirds (thirds), else the
// finer of two or four whose lag is a local peak of the onset autocorrelation
// at least ripTatumShare of the beat's, each spanning ripPulseMin frames, else
// one. Every onset is a pulse there, so a ritardando keeps its count.
func (f *RipFrames) tatum(period float64, beats []int) int {
	if period/3 >= ripPulseMin && f.thirds(beats) {
		return 3
	}
	o := f.onsets()
	acf := func(lag int) float64 {
		var s float64
		for t := lag; t < len(o); t++ {
			s += o[t] * o[t-lag]
		}
		return s / float64(max(len(o)-lag, 1))
	}
	beat := acf(int(math.Round(period)))
	k := 1
	for _, n := range [...]int{2, 4} {
		lag := period / float64(n)
		if lag < ripPulseMin {
			continue
		}
		l := int(math.Round(lag))
		if v := acf(l); v >= ripTatumShare*beat && v >= acf(l-1) && v >= acf(l+1) {
			k = n
		}
	}
	return k
}

// thirds reports whether the onsets inside the beats fall on both their
// thirds, as a dotted quarter's eighths do, each by ripThirds over the onsets
// on the beats' quarters and over half those on their middles: a swung
// sixteenth sounds near the first third only and a shuffled eighth on the
// second, and a dotted quarter's sixteenths sound on its middle
func (f *RipFrames) thirds(beats []int) bool {
	o := f.onsets()
	var on [5]float64
	for i := 0; i+1 < len(beats); i++ {
		a, d := float64(beats[i]), float64(beats[i+1]-beats[i])
		for k, x := range [5]float64{1. / 4, 1. / 3, 1. / 2, 2. / 3, 3. / 4} {
			on[k] += peak(o, a+x*d)
		}
	}
	return min(on[1], on[3]) > ripThirds*max(on[0], on[4], on[2]/2)
}

// onsets is the onset strength above its local mean, clipped at zero and scaled
// to unit deviation: what the pulses inside a beat and the bars' cues are read from.
func (f *RipFrames) onsets() []float64 { return f.strength(f.Flux) }

// beaten is what the tempo and the beats are read from: the beat head on the
// onsets' scale where one is heard, so Tightness weighs it as it does them, else
// the onsets
func (f *RipFrames) beaten() []float64 {
	if f.heard() {
		return f.strength(f.Beat)
	}
	return f.onsets()
}

// strength is a per-frame value above its mean over a second either side,
// clipped at zero and scaled to unit deviation
func (f *RipFrames) strength(v []float64) []float64 {
	n := len(v)
	o := make([]float64, n)
	w := int(1 / f.Hop)
	sum := make([]float64, n+1)
	for t, x := range v {
		sum[t+1] = sum[t] + x
	}
	var sq float64
	for t := range o {
		a, b := max(t-w, 0), min(t+w+1, n)
		o[t] = max(v[t]-(sum[b]-sum[a])/float64(b-a), 0)
		sq += o[t] * o[t]
	}
	if sd := math.Sqrt(sq / float64(max(n, 1))); sd > 0 {
		for t := range o {
			o[t] /= sd
		}
	}
	return o
}

// beats places beats one period apart, give or take what the onsets justify, or
// the beat head where one is heard: each frame's best score is its strength plus
// the best earlier beat's, less a penalty growing with the square of the log of
// the interval's ratio to the period. from, unless negative, is the frame the
// first beat falls on: a live rip's bar line, the bars before it frozen.
func (f *RipFrames) beats(period float64, p RipParams, from int) []int {
	o := f.beaten()
	n := len(o)
	score, back := make([]float64, n), make([]int, n)
	lo, hi := int(period/2+0.5), int(2*period+0.5)
	for t := range n {
		best, arg := 0.0, -1
		for d := lo; d <= hi && d <= t; d++ {
			if from >= 0 && (t-d < from || math.IsInf(score[t-d], -1)) {
				continue
			}
			s := score[t-d] - p.Tightness*math.Pow(math.Log(float64(d)/period), 2)
			if arg < 0 || s > best {
				best, arg = s, t-d
			}
		}
		if from >= 0 && arg < 0 && t != from { // no path from the line reaches t
			score[t], back[t] = math.Inf(-1), -1
			continue
		}
		score[t], back[t] = o[t]+best, arg
	}
	last := n - 1
	for t := max(n-int(period)-1, 0); t < n; t++ {
		if score[t] > score[last] {
			last = t
		}
	}
	if n == 0 || math.IsInf(score[last], -1) {
		return nil
	}
	var beats []int
	for t := last; t >= 0; t = back[t] {
		beats = append(beats, t)
	}
	slices.Reverse(beats)
	return beats
}

// ripGrid is the bars of meter m over the frames: the frame each bar line
// falls on, the last the end of the last bar; a bar's sixteenths are its span
// cut in the meter's steps.
type ripGrid struct {
	lines []int
	m     Meter
}

func (g *ripGrid) bars() int { return len(g.lines) - 1 }

// beat is the frame of beat i, counted through the bars in the meter's beats
func (g *ripGrid) beat(i int) int {
	per := g.m.Beats()
	if i >= per*g.bars() {
		return g.lines[g.bars()]
	}
	a, b := g.lines[i/per], g.lines[i/per+1]
	return a + int(math.Round(float64(b-a)*float64(i%per)/float64(per)))
}

// ripReading is one way to read bars of meter m over the tracked pulses, each
// unit steps, at tempo
type ripReading struct {
	m      Meter
	pulses []int
	unit   int // steps a pulse holds
	stride int // pulses a tracked beat holds
	tempo  float64
}

// bar is a reading's bar and o's on one scale, each its steps times the other's
// steps a tracked beat: equal for one bar, a multiple for whole bars of o's
func (rd ripReading) bar(o ripReading) (a, b int) {
	return rd.m.Steps() * o.unit * o.stride, o.m.Steps() * rd.unit * rd.stride
}

// ripMeterBars is the bars of 4/4 the tracked beats must hold before the cues
// read any meter but 4/4 over them, or a reading is told by its repetition
const ripMeterBars = 6

// ripRepeatBars are the lags, in a reading's bars, its repetition is heard at
var ripRepeatBars = [...]int{1, 2, 4}

// meter decodes the bars over the pulses tracked, k a beat of tempo bpm: the
// first reading holds unless another's path scores over it by MeterMargin (twice
// for a bar of two of the best's), or, over ripMeterBars bars, comes within it at
// its tempo and repeats more at its bars or cuts them nearer their nearest. Heard
// beats are read so too (heardLines). pin fixes the meter; given, the tempo.
func (f *RipFrames) meter(pulses []int, k int, bpm float64, hits [InstrClap][]ripHit, rootPC int, bass, melody []ripNote, pin *Meter, given bool, p RipParams) (ripGrid, float64, ripReading, error) {
	readings, err := f.readings(pulses, k, bpm, pin, given)
	if err != nil {
		return ripGrid{}, 0, ripReading{}, err
	}
	c := f.lineCues(hits, rootPC, bass, p)
	notes := slices.Concat(bass, melody)
	long := len(pulses) > StepsPerBeat*ripMeterBars*k
	var best ripGrid
	var bestRd ripReading
	var bestTempo, bestUnlike, bestNear, bestFelt, bestHead float64
	bestScore := math.Inf(-1)
	for _, rd := range readings {
		lines, score, felt, head := f.barPath(rd, c, false)
		if math.IsInf(score, -1) { // heard beats short of its bar
			continue
		}
		g := ripGrid{lines: lines, m: rd.m}
		var unlike, near float64
		if len(readings) > 1 && long {
			unlike, near = f.repeats(rd), g.nearest(notes, hits, rootPC)
		}
		need := p.MeterMargin
		var same, nested, longer, two bool
		if best.bars() > 0 {
			a, b := rd.bar(bestRd)
			same, nested, longer, two = a == b, a != b && a%b == 0, a > b, a == 2*b // the same bar under another name; whole bars of best's: only stronger lines
		}
		if best.bars() > 0 && !same && rd.m.Compound() && !f.heard() { // a compound meter only names a simple reading's bar, but six heard beats are one of their own
			continue
		}
		// a longer bar of heard beats has fewer lines and more places for them, so its best
		// scores higher by chance, and a head marking the half bar too marks six beats as it
		// marks four: it is read only where the head stands at its lines over the best's, two
		// of the best's bars over the best's lines along the same stretch, and never more
		if f.heard() && longer && (!nested && head <= bestHead+p.MeterHead || nested && (!two || f.standsOver(rd.pulses, lines, best.lines) <= p.MeterHead)) {
			continue
		}
		if nested {
			need *= 2
		}
		// a bar of two of the best's shares its lags, so only its lines can tell it;
		// the same bar is named by its score with the onsets on its other felt beats
		closer := long && !nested && !same && rd.tempo == bestTempo && score > bestScore-need && (unlike <= bestUnlike-p.RepeatMargin || near <= bestNear*(1-p.NearMargin) && unlike <= bestUnlike-p.NearRepeat)
		if bestScore > math.Inf(-1) && !closer && (same && score+felt <= bestScore+bestFelt || !same && score <= bestScore+need) {
			continue
		}
		best, bestRd, bestTempo, bestScore, bestUnlike, bestNear, bestFelt, bestHead = g, rd, rd.tempo, score, unlike, near, felt, head
	}
	if best.bars() < 1 { // heard beats that no reading holds
		return best, 0, ripReading{}, nil
	}
	if pin == nil { // a drum part has a snare every other bar or a hat every bar; kicks alone are a bass's attacks, fewer hits a front end's doubts
		drums := len(hits[InstrSnare]) >= best.bars()/2 || len(hits[InstrHihat]) >= best.bars()
		best.m, bestTempo = name(best.m, bestTempo, k, drums, best.sixteenths(notes) > ripSixteenths, f.heard())
	}
	return best, bestTempo, bestRd, nil
}

// name is the meter and tempo a bar read as m at tempo, k pulses a beat, is
// stored as, whichever pulse was tracked: 6 or 8 beats halve the tempo, 2 beats
// or 3 eighths double it, fast tracked triplets read the simple meter at two
// thirds, a drumless bar with no sixteenth is in eighths at half (3/8, 5/8, 7/8;
// 6/8 as 3/8). Heard beats keep their reading: the head marks the meter's beat.
func name(m Meter, tempo float64, k int, drums, sixteenths, heard bool) (Meter, float64) {
	eighths := !drums && !sixteenths && tempo/2 >= MinBPM
	switch n, d := m.norm().Num, m.norm().Den; {
	case heard:
		return m, tempo
	case d == 2 && tempo/2 >= MinBPM: // 3/2, 4/2
		return meterOf(n, 4), tempo / 2
	case n == 2 && d == 4 && tempo*2 <= MaxBPM:
		return Meter{}, tempo * 2
	case n == 3 && d == 8 && tempo*2 <= MaxBPM:
		return Meter{3, 4}, tempo * 2
	case k == 1 && d == 8 && n%3 == 0 && tempo >= 150:
		return meterOf(n/3, 4), tempo * 2 / 3
	case d == 4 && n%2 == 1 && eighths:
		return Meter{n, 8}, tempo / 2
	case d == 8 && n == 6 && eighths:
		return Meter{n / 2, 8}, tempo / 2
	}
	return m, tempo
}

// ripSixteenths is the share of a rip's notes that must start on a sixteenth
// of the beat for the beat to be a quarter and not an eighth; under it they
// are a front end's jitter
const ripSixteenths = 0.25

// sixteenths is the share of the notes starting on odd steps of the bars, the
// sixteenths of the beat, among those within a quarter step of a step once
// their median lag against the grid is taken out, as the pitch paths start
// late against the onsets the beats sit on
func (g *ripGrid) sixteenths(notes []ripNote) float64 {
	lag := g.lag(notes)
	odd, all := 0, 0
	for _, n := range notes {
		p, ok := g.phase(n.start)
		if !ok {
			continue
		}
		_, step, ok := g.at(n.start)
		if !ok {
			continue
		}
		pos := float64(step) + p - lag
		if math.Abs(pos-math.Round(pos)) > 0.25 {
			continue
		}
		all++
		if int(math.Round(pos))%2 != 0 {
			odd++
		}
	}
	return float64(odd) / float64(max(all, 1))
}

// nearest is how far each bar is from its nearest other bar, over the notes
// and hits quantized on the grid (BarDistance), averaged: music repeats at its
// own bar, so a bar cut at the right length finds a near twin where one cut
// across the bars does not.
func (g *ripGrid) nearest(notes []ripNote, hits [InstrClap][]ripHit, root int) float64 {
	r := &Rip{Root: root, Scale: ScaleMajor, Meter: g.m, Bars: make([]RipBar, g.bars())}
	for b := range r.Bars {
		r.Bars[b].Lines = make([][]Step, 1)
	}
	g.drums(r, hits, [InstrClap]float64{}, nil)
	for _, n := range notes {
		part := func(b *RipBar) *[]Step { return &b.Lines[0] }
		if n.midi < RipBassTop {
			part = func(b *RipBar) *[]Step { return &b.Bass }
		}
		g.place(r, n, part)
	}
	if len(r.Bars) < 2 {
		return 1
	}
	var sum float64
	for i := range r.Bars {
		best := 1.0
		for j := range r.Bars {
			if j != i {
				best = math.Min(best, BarDistance(&r.Bars[i], &r.Bars[j]))
			}
		}
		sum += best
	}
	return sum / float64(len(r.Bars))
}

// repeats is how unlike itself the recording sounds a bar, two and four bars of
// a reading on, each sixteenth's chroma and onset against the one so many steps
// later: music repeats at its own bar and that bar's doubles, where another
// meter's bars fall out of step, so a loop of even beats still tells its bar.
func (f *RipFrames) repeats(rd ripReading) float64 {
	steps := split(rd.pulses, rd.unit)
	o := f.onsets()
	var loudest float64
	for _, v := range o {
		loudest = max(loudest, v)
	}
	at := make([][13]float64, max(len(steps)-1, 0)) // a sixteenth's unit chroma, and its onset against the loudest
	for i := range at {
		var c [12]float64
		for t := steps[i]; t < steps[i+1] && t < f.frames(); t++ {
			for pc := range c {
				c[pc] += f.Chroma[t][pc]
			}
		}
		var sq float64
		for _, v := range c {
			sq += v * v
		}
		for pc, v := range c {
			if sq > 0 {
				at[i][pc] = v / math.Sqrt(sq)
			}
		}
		if loudest > 0 {
			at[i][12] = peak(o, float64(steps[i])) / loudest
		}
	}
	var unlike float64
	for _, k := range ripRepeatBars {
		lag := k * rd.m.Steps()
		var dot, na, nb float64
		for i := 0; i+lag < len(at); i++ {
			for j := range at[i] {
				dot += at[i][j] * at[i+lag][j]
				na += at[i][j] * at[i][j]
				nb += at[i+lag][j] * at[i+lag][j]
			}
		}
		if na > 0 && nb > 0 {
			unlike += 1 - dot/math.Sqrt(na*nb)
		} else {
			unlike++
		}
	}
	return unlike / float64(len(ripRepeatBars))
}

// readings is the ways meter reads the tracked pulses, 4/4 first: k to a beat,
// 4/4, 3/4 and 6/8, each pulse 4/k steps; three to a beat, the beat a dotted
// quarter and a pulse an eighth, the same at three halves of bpm, or the
// pulses sixteenths at three quarters when that is out of range. Under
// ripMeterBars bars only 4/4 is read; a pin is read alone, its beat split.
func (f *RipFrames) readings(pulses []int, k int, bpm float64, pin *Meter, given bool) ([]ripReading, error) {
	if f.heard() {
		return f.heardReadings(pulses, k, bpm, pin, given)
	}
	if pin == nil && len(pulses) <= StepsPerBeat*ripMeterBars*k {
		return []ripReading{{Meter{}, pulses, StepsPerBeat / k, k, bpm}}, nil
	}
	unit, tempo := StepsPerBeat/k, bpm
	if k == 3 {
		if unit, tempo = 2, bpm*3/2; tempo > MaxBPM {
			unit, tempo = 1, bpm*3/4
		}
	}
	read := func(m Meter) ripReading { return ripReading{m, pulses, unit, k, tempo} }
	var readings []ripReading
	switch {
	case pin != nil:
		if err := pin.check(); err != nil {
			return nil, fmt.Errorf("rip: %w", err)
		}
		readings = []ripReading{read(*pin)}
	default:
		readings = []ripReading{read(Meter{}), read(Meter{3, 4}), read(Meter{6, 8})}
	}
	for i, rd := range readings {
		if b := rd.m.Beat(); b < rd.unit { // a pulse a beat at least
			rd.pulses, rd.stride, rd.unit = split(rd.pulses, rd.unit/b), rd.stride*rd.unit/b, b
			readings[i] = rd
		}
	}
	return readings, nil
}

// heardReadings is the ways meter reads beats that were heard, every k-th of the
// pulses, bpm a minute: 4/4, 3/4, 6/8 and 12/8, a bar the meter's own beats
// (Rip.Beats) at the tempo that makes its quarter, the note moved by octaves into
// the sequencer's range; or a pin alone, the beat moved so. A tempo given is a
// quarter's, the meters those of the note the head marks there (claims).
func (f *RipFrames) heardReadings(pulses []int, k int, bpm float64, pin *Meter, given bool) ([]ripReading, error) {
	beats := make([]int, 0, len(pulses)/k+1)
	for i := 0; i < len(pulses); i += k {
		beats = append(beats, pulses[i])
	}
	read := func(m Meter, u int) ripReading { // each beat heard u steps, cut into m's where they are shorter
		unit := min(m.Beat(), u)
		return ripReading{m, split(beats, u/unit), unit, 1, bpm * float64(u) / StepsPerBeat}
	}
	if pin != nil {
		if err := pin.check(); err != nil {
			return nil, fmt.Errorf("rip: %w", err)
		}
		u := pin.Beat()
		for ; bpm*float64(u)/StepsPerBeat > MaxBPM && u > 1; u /= 2 {
		}
		for ; bpm*float64(u)/StepsPerBeat < MinBPM && u < StepsPerBar; u *= 2 {
		}
		if given {
			u = StepsPerBeat
		}
		return []ripReading{read(*pin, u)}, nil
	}
	note := StepsPerBeat
	if given {
		if on, halves := f.claims(beats); halves > on {
			note /= 2
		}
	}
	var readings []ripReading
	for _, m := range [...]Meter{{}, {3, 4}, {6, 8}, {12, 8}} {
		if m = m.norm(); given && m.Beat() != note {
			continue
		}
		for ; !given && bpm*float64(m.Beat())/StepsPerBeat > MaxBPM && m.Den < StepsPerBar; m.Den *= 2 {
		}
		for ; !given && bpm*float64(m.Beat())/StepsPerBeat < MinBPM && m.Den > 1; m.Den /= 2 {
		}
		if m = meterOf(m.Num, m.Den); given {
			readings = append(readings, read(m, StepsPerBeat))
		} else {
			readings = append(readings, read(m, m.Beat()))
		}
	}
	return readings, nil
}

// split cuts each span between beats into n
func split(beats []int, n int) []int {
	out := make([]int, 0, n*len(beats))
	for i, b := range beats {
		out = append(out, b)
		if i+1 < len(beats) {
			for k := 1; k < n; k++ {
				out = append(out, b+int(math.Round(float64(k*(beats[i+1]-b))/float64(n))))
			}
		}
	}
	return out
}

// peak is the strongest onset within a frame of t
func peak(o []float64, t float64) float64 {
	var v float64
	for k := max(int(math.Round(t))-1, 0); k <= int(math.Round(t))+1 && k < len(o); k++ {
		v = max(v, o[k])
	}
	return v
}

// ripLineCues are what a bar line is scored by, per frame: a kick or a snare
// within two frames, a bass note starting within two, and the bass register's
// and the whole chroma summed up to the frame, so a span's chroma is a
// difference of sums; and the parameters that weigh them
type ripLineCues struct {
	kick, snare, bass []float64
	bassChroma        [][12]float64
	chroma            [][12]float64
	root              int
	beat              []float64 // per pulse of the reading scored: how much more onset its class, a beat apart, holds than the pulses around it
	p                 RipParams
}

// lineCues reads the per-frame terms of the bar lines
func (f *RipFrames) lineCues(hits [InstrClap][]ripHit, rootPC int, bass []ripNote, p RipParams) *ripLineCues {
	n := f.frames()
	c := &ripLineCues{kick: make([]float64, n), snare: make([]float64, n), bass: make([]float64, n), bassChroma: make([][12]float64, n+1), chroma: make([][12]float64, n+1), p: p}
	mark := func(into []float64, frame int) {
		for t := max(frame-2, 0); t <= frame+2 && t < n; t++ {
			into[t] = 1
		}
	}
	for _, h := range hits[InstrKick] {
		mark(c.kick, h.frame)
	}
	for _, h := range hits[InstrSnare] {
		mark(c.snare, h.frame)
	}
	for _, note := range bass {
		mark(c.bass, note.start)
	}
	for t := range n {
		for pc := range c.chroma[t] {
			c.bassChroma[t+1][pc] = c.bassChroma[t][pc] + f.BassChroma[t][pc]
			c.chroma[t+1][pc] = c.chroma[t][pc] + f.Chroma[t][pc]
		}
	}
	c.root = rootPC
	return c
}

// ripBarSlack is the pulses a bar may hold beyond or short of a whole bar's,
// where the tracker added or lost one, at BarMove a pulse: dear, as a slipped
// bar moves every line after it
const ripBarSlack = 2

// ripHeadReach is the frames either side of a beat the downbeat head is read
// at its highest over, as a plain tracker reads it
const ripHeadReach = 3

// beats reads, per pulse, how much its class, every stride-th pulse from it,
// stands out in onset over the eight beats around it: the beat the tracker
// found against the pulses between.
func (c *ripLineCues) beats(o []float64, pulses []int, stride int) {
	c.beat = make([]float64, len(pulses))
	for i := range pulses {
		var class, all, classes, alls float64
		for j := max(i-8*stride, 0); j < min(i+8*stride+1, len(pulses)); j++ {
			v := peak(o, float64(pulses[j]))
			all, alls = all+v, alls+1
			if (j-i)%stride == 0 {
				class, classes = class+v, classes+1
			}
		}
		if all > 0 {
			c.beat[i] = class/classes/(all/alls) - 1
		}
	}
}

// bar scores a bar of meter m from frame a, pulse i, d frames long: its comb, the
// mean onset on its sixteenths; its line's cues, a kick and no snare on it, the snare
// on the felt backbeats, the root in the bass, the chroma change over span frames
// (four tracked beats for every reading, the time before the recording silent), its
// pulse's beat class and the bass accent; apart, the onsets on its other felt beats.
func (c *ripLineCues) bar(o []float64, m Meter, i, a int, d, span float64) (comb, line, other float64) {
	n := len(o)
	steps := m.Steps()
	felt, _ := m.Felt()
	var bassOn float64
	for j := range steps {
		t := float64(a) + float64(j)*d/float64(steps)
		comb += peak(o, t)
		if j > 0 {
			bassOn += c.bass[min(int(math.Round(t)), n-1)]
		}
	}
	comb /= float64(steps)
	line = c.kick[a] - c.snare[a] + c.p.BarBeat*c.beat[i] + c.p.BarAccent*(c.bass[a]-bassOn/float64(steps-1))
	var back, backs, felts float64
	for j := 1; j < felt; j++ {
		t := float64(a) + float64(j)*d/float64(felt)
		felts += peak(o, t)
		if felt%2 == 1 || j%2 == 1 {
			back, backs = back+c.snare[min(int(math.Round(t)), n-1)], backs+1
		}
	}
	if backs > 0 {
		line += back / backs
	}
	if felt > 1 {
		felts /= float64(felt - 1)
	}
	sum := func(sums [][12]float64, from, to int) (out [12]float64) {
		from, to = max(from, 0), min(max(to, 0), n)
		for pc := range out {
			out[pc] = sums[to][pc] - sums[from][pc]
		}
		return out
	}
	w := int(math.Round(span))
	root := sum(c.bassChroma, a, a+int(math.Round(span/4)))
	normalize(&root)
	line += root[c.root]
	line += 1 - cosine(sum(c.chroma, a-w, a), sum(c.chroma, a, a+w)) // silence before the recording
	return comb, c.p.BarLine * line, felts
}

// heardLines is a reading's bar lines over beats that were heard: a line every
// bar's beats, no more and no fewer, from the phase that scores best over the
// whole reading, the first beat when anchored. A phase scores its bars' line
// cues (bar) and BarHead times head, how far the downbeat head at its lines,
// summed, stands over its mean beat's: a head of small margin leaves the place to them.
func (f *RipFrames) heardLines(rd ripReading, c *ripLineCues, anchored bool) (lines []int, score, felt, head float64) {
	n, per := len(rd.pulses), rd.m.Steps()/rd.unit
	if n <= per {
		return []int{rd.pulses[0], rd.pulses[n-1]}, math.Inf(-1), 0, 0
	}
	o := f.onsets()
	span := float64(rd.pulses[n-1]-rd.pulses[0]) / float64(n-1) * float64(4*rd.stride) // four tracked beats
	c.beats(o, rd.pulses, rd.stride)
	read := n // the beats the head is read at
	if _, ok := f.lineHead(rd.pulses[n-1]); !ok {
		read--
	}
	v, mean := make([]float64, read), 0.0
	for i, b := range rd.pulses[:read] {
		v[i], _ = f.lineHead(b)
		mean += v[i] / float64(read)
	}
	phase := 0
	score = math.Inf(-1)
	for ph := 0; ph < per && (ph == 0 || ph+per < n && !anchored); ph++ {
		var ln, ft, bars, at, ats float64
		for i := ph; i < n; i += per { // the head at every line, the last bar's end too
			if i < read {
				at, ats = at+v[i], ats+1
			}
			if i+per < n {
				_, l, e := c.bar(o, rd.m, i, rd.pulses[i], float64(rd.pulses[i+per]-rd.pulses[i]), span)
				ln, ft, bars = ln+l, ft+e, bars+1
			}
		}
		var stands float64
		if mean > 0 {
			stands = at/ats/mean - 1
		}
		// the comb left out: its steps are finer in one meter than another over the same beats
		if s := ln/bars + c.p.BarHead*stands; s > score {
			phase, score, felt, head = ph, s, ft/bars, stands
		}
	}
	for i := phase; i < n; i += per {
		lines = append(lines, rd.pulses[i])
	}
	return lines, score, felt, head
}

// lineHead is the downbeat head at a beat, its highest within ripHeadReach frames,
// and whether it is read there: it has not heard a beat on the recording's last frames
func (f *RipFrames) lineHead(at int) (float64, bool) {
	var v float64
	for t := max(at-ripHeadReach, 0); t <= at+ripHeadReach && t < len(f.Downbeat); t++ {
		v = max(v, f.Downbeat[t])
	}
	return v, at+ripHeadReach < f.frames()-1
}

// standsOver is how far the downbeat head stands at a bar's lines over the lines
// of a shorter reading from its first line to its last, in its mean level at the
// beats: over one stretch, so the longer bar's phase leaves out no low line
func (f *RipFrames) standsOver(beats, lines, shorter []int) float64 {
	mean := func(at []int, keep func(int) bool) (float64, bool) {
		var sum, n float64
		for _, b := range at {
			if v, ok := f.lineHead(b); ok && keep(b) {
				sum, n = sum+v, n+1
			}
		}
		return sum / max(n, 1), n > 0
	}
	every := func(int) bool { return true }
	level, _ := mean(beats, every)
	on, _ := mean(lines, every)
	within, ok := mean(shorter, func(b int) bool { return b >= lines[0] && b <= lines[len(lines)-1] })
	if !ok || level == 0 {
		return 0
	}
	return (on - within) / level
}

// barPath decodes a reading's bars as a path over the pulses, each a whole bar's
// pulses or within ripBarSlack of them at BarMove a pulse, scored by bar for
// its time, the first on the first pulse when anchored (a live rip's bar line):
// each line's frame, the last the last bar's end, and a bar's mean score and
// felt beats. Where the beat is heard, heardLines' and how the head stands.
func (f *RipFrames) barPath(rd ripReading, c *ripLineCues, anchored bool) (lines []int, score, felt, head float64) {
	if f.heard() {
		return f.heardLines(rd, c, anchored)
	}
	o := f.onsets()
	n := len(rd.pulses)
	per := rd.m.Steps() / rd.unit
	span := float64(rd.pulses[n-1]-rd.pulses[0]) / float64(n-1) * float64(4*rd.stride) // four tracked beats
	c.beats(o, rd.pulses, rd.stride)
	best := make([]float64, n) // of a path whose last bar ends on pulse i
	from := make([]int, n)
	for i := range best {
		best[i], from[i] = math.Inf(-1), -1
	}
	for i := range n {
		for l := max(per-ripBarSlack, 1); l <= per+ripBarSlack; l++ {
			j := i - l
			if j < 0 {
				continue
			}
			prev := best[j]
			if j <= per+ripBarSlack && (!anchored || j == 0) { // a first bar
				prev = max(prev, 0)
			}
			if math.IsInf(prev, -1) {
				continue
			}
			d := float64(rd.pulses[i] - rd.pulses[j])
			comb, line, _ := c.bar(o, rd.m, j, rd.pulses[j], d, span)
			v := prev + (comb+line-c.p.BarMove*math.Abs(float64(l-per)))*float64(l)/float64(per)
			if v > best[i] {
				best[i], from[i] = v, j
			}
		}
	}
	last, lastScore := -1, math.Inf(-1)
	for i := max(n-1-per-ripBarSlack, 0); i < n; i++ {
		if best[i] > lastScore {
			last, lastScore = i, best[i]
		}
	}
	if last < 0 {
		return []int{rd.pulses[0], rd.pulses[min(per, n-1)]}, 0, 0, 0
	}
	var at []int
	for i := last; i >= 0; i = from[i] {
		at = append(at, i)
	}
	slices.Reverse(at)
	for k, i := range at {
		lines = append(lines, rd.pulses[i])
		if k > 0 {
			_, _, ft := c.bar(o, rd.m, at[k-1], rd.pulses[at[k-1]], float64(rd.pulses[i]-rd.pulses[at[k-1]]), span)
			felt += ft
		}
	}
	bars := float64(len(at) - 1)
	return lines, lastScore / bars, felt / bars, 0
}

func cosine(a, b [12]float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot, na, nb = dot+a[i]*b[i], na+a[i]*a[i], nb+b[i]*b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// at is the bar and sixteenth a frame falls in, the bar's span cut in the
// meter's steps, false before the first bar or after the last; one within half
// a step before the first line lies on it, as one before any other line does.
func (g *ripGrid) at(frame int) (bar, step int, ok bool) {
	if frame < g.lines[0] {
		return 0, 0, float64(g.lines[0]-frame) <= g.stepFrames()/2
	}
	bar = sort.SearchInts(g.lines, frame+1) - 1
	if bar >= g.bars() {
		return 0, 0, false
	}
	a, b := g.lines[bar], g.lines[bar+1]
	step = int(math.Round(float64(frame-a) / float64(b-a) * float64(g.m.Steps())))
	if step >= g.m.Steps() {
		bar, step = bar+1, 0
		if bar >= g.bars() {
			return 0, 0, false
		}
	}
	return bar, step, true
}

// stepFrames is the mean length of a sixteenth over the bars
func (g *ripGrid) stepFrames() float64 {
	return float64(g.lines[g.bars()]-g.lines[0]) / float64(g.m.Steps()*g.bars())
}

// musicStart is the frame the recording's sound first comes within 80 dB of its
// loudest: a model hears hits in the silence before that, and a soft opening can
// sit 40 dB under the piece's loudest.
func musicStart(x []float64) int {
	var loudest float64
	block := func(t int) float64 {
		var e float64
		for _, v := range x[t*RipHop : (t+1)*RipHop] {
			e += v * v
		}
		return e
	}
	n := len(x) / RipHop
	for t := range n {
		loudest = max(loudest, block(t))
	}
	for t := range n {
		if block(t) >= loudest*1e-8 {
			return t
		}
	}
	return 0
}

// heardFrom drops the hits and notes before the frame the music starts, less two
// frames' slack for a head that fires as the attack begins.
func heardFrom(t int, hits [InstrClap][]ripHit, bass, melody []ripNote) ([InstrClap][]ripHit, []ripNote, []ripNote) {
	t -= 2
	for d := range hits {
		hits[d] = slices.DeleteFunc(hits[d], func(h ripHit) bool { return h.frame < t })
	}
	early := func(n ripNote) bool { return n.start < t }
	return hits, slices.DeleteFunc(bass, early), slices.DeleteFunc(melody, early)
}

// heard is the frames the notes the decoders heard start on, shift frames
// earlier, and their hits lie on
func (ev ripEvents) heard(shift int) (at []int) {
	for _, n := range slices.Concat(ev.melody, ev.bass) {
		at = append(at, n.start-shift)
	}
	for _, hs := range ev.hits {
		for _, h := range hs {
			at = append(at, h.frame)
		}
	}
	return at
}

// markedBeats are the beats the beat head marks over a half, none where it is
// unheard
func (f *RipFrames) markedBeats(beats []int) []int {
	if !f.heard() {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(beats), func(b int) bool { return peak(f.Beat, float64(b)) <= 0.5 })
}

// pickup opens a bar before the first, as long as the first, while something
// heard lies more than half a step before its line, so a phrase that leads into
// the first full bar is kept with its beats, into the time before the recording
// when it begins inside that bar.
func (g ripGrid) pickup(heard []int) ripGrid {
	for len(heard) > 0 && float64(slices.Min(heard)) < float64(g.lines[0])-g.stepFrames()/2 {
		g.lines = slices.Concat([]int{2*g.lines[0] - g.lines[1]}, g.lines)
	}
	return g
}

// closing lays a bar after the last, as long as the last, while a note or a hit
// heard lies past it, or a beat more than half a step past its line, which ends
// the last bar on a beat: what a recording ends on is laid, the last bar reaching
// the end, but on the last of its frames, whose window runs off it
func (g ripGrid) closing(heard, beats []int, frames int) ripGrid {
	edge := frames - RipN/2/RipHop
	past := func(t int) bool {
		_, _, ok := g.at(t)
		return !ok && t >= g.lines[0] && t < edge
	}
	beyond := func(b int) bool { return float64(b) > float64(g.lines[len(g.lines)-1])+g.stepFrames()/2 && b < edge }
	for slices.ContainsFunc(heard, past) || slices.ContainsFunc(beats, beyond) {
		k := len(g.lines)
		g.lines = append(g.lines, 2*g.lines[k-1]-g.lines[k-2])
	}
	return g
}

// beats are the tracked beats among a track's pulses
func (tr ripTrack) beats() (beats []int) {
	for i := 0; i < len(tr.pulses); i += max(tr.k, 1) {
		beats = append(beats, tr.pulses[i])
	}
	return beats
}

// phase is how far a frame sits from its nearest step, in steps, in [-0.5, 0.5)
func (g *ripGrid) phase(frame int) (float64, bool) {
	if frame < g.lines[0] {
		return 0, false
	}
	bar := sort.SearchInts(g.lines, frame+1) - 1
	if bar >= g.bars() {
		return 0, false
	}
	a, b := g.lines[bar], g.lines[bar+1]
	pos := float64(frame-a) / float64(b-a) * float64(g.m.Steps())
	return pos - math.Round(pos), true
}

// shift is the notes' lag in frames, which lay takes out of their starts
func (g *ripGrid) shift(notes []ripNote) int {
	return int(math.Round(g.lag(notes) * g.stepFrames()))
}

// lag is the median of the notes' phases, in steps: what the pitch paths start
// late by against the onsets the beats sit on, zero for too few notes to say
func (g *ripGrid) lag(notes []ripNote) float64 {
	var ph []float64
	for _, n := range notes {
		if p, ok := g.phase(n.start); ok {
			ph = append(ph, p)
		}
	}
	if len(ph) < 4 {
		return 0
	}
	slices.Sort(ph)
	return ph[len(ph)/2]
}

// frames of a bar: its line to the next bar's
func (g *ripGrid) span(bar int) (int, int) {
	return g.lines[bar], g.lines[bar+1]
}

// chroma is the chroma and the bass register's summed over the recording
func (f *RipFrames) chroma() (c, b [12]float64) {
	for t := range f.frames() {
		for pc := range c {
			c[pc] += f.Chroma[t][pc]
			b[pc] += f.BassChroma[t][pc]
		}
	}
	return c, b
}

// tonality is the key the chroma alone names (keyOf), which the bar lines'
// cue reads before the bars are known
func (f *RipFrames) tonality() (int, ScaleID) {
	return keyOf(f.chroma())
}

// key is the key a rip names over its bars g (keyOver)
func (f *RipFrames) key(g ripGrid, p RipParams) (int, ScaleID) {
	c, b := f.chroma()
	return keyOver(c, b, f.barChroma(g), p)
}

// keyScales are the scales a key is read in, in the order a tie keeps
var keyScales = [...]ScaleID{ScaleMajor, ScaleMinor, ScaleDorian, ScalePhrygian, ScaleHarmonicMinor, ScaleMinorPent}

// keyOf is the root and scale whose tones hold the most of a chroma c and whose
// other tones the least (scaleFit), leaning to the tonic (tonicLean); the root
// lands in the octave the engine's harmony root lives in.
func keyOf(c, b [12]float64) (int, ScaleID) {
	normalize(&c)
	normalize(&b)
	root, scale, best := 0, ScalePhrygian, math.Inf(-1)
	for _, s := range keyScales {
		for r := range 12 {
			if score := scaleFit(c, r, s) + tonicLean(c, b, r); score > best {
				root, scale, best = r, s, score
			}
		}
	}
	return root + 3*12, scale
}

// keyOver names a key over a recording's bars as well: of the keys whose scale
// fits c best, the one whose tonic chord, as chordOf names a bar's chord in it,
// the most of the music's bars rest on (KeyBars); then keyOf's lean, then its
// order. The bars are those holding KeyBar of a bar's music, the upper median of
// the bars that hold any.
func keyOver(c, b [12]float64, bars [][12]float64, p RipParams) (int, ScaleID) {
	normalize(&c)
	normalize(&b)
	var mass []float64
	for _, bar := range bars {
		if m := sum12(bar); m > 0 {
			mass = append(mass, m)
		}
	}
	var heard [][12]float64
	if len(mass) > 0 {
		least := p.KeyBar * slices.Sorted(slices.Values(mass))[len(mass)/2]
		for _, bar := range bars {
			if m := sum12(bar); m > 0 && m >= least {
				heard = append(heard, bar)
			}
		}
	}
	root, scale := 0, ScaleMajor
	best := [3]float64{math.Inf(-1)}
	for _, s := range keyScales {
		for r := range 12 {
			var rests float64
			rest := func(bar [12]float64) float64 {
				if chordOf(bar, r, s) == 0 {
					return 1
				}
				return 0
			}
			if n := len(heard); n > 0 {
				for _, bar := range heard {
					rests += rest(bar)
				}
				rests = p.KeyBars * rests / float64(n)
			}
			if k := [3]float64{scaleFit(c, r, s), rests, tonicLean(c, b, r)}; slices.Compare(k[:], best[:]) > 0 {
				root, scale, best = r, s, k
			}
		}
	}
	return root + 3*12, scale
}

// scaleFit is how much of a normalized chroma the scale s over root r holds,
// less what lies outside it
func scaleFit(c [12]float64, r int, s ScaleID) float64 {
	var in [12]bool
	for _, iv := range scaleTable[s] {
		in[(r+iv)%12] = true
	}
	var fit float64
	for pc := range 12 {
		if in[pc] {
			fit += c[pc]
		} else {
			fit -= c[pc]
		}
	}
	return fit
}

// tonicLean is how far a chroma c and its bass register's b lean to a tonic r:
// its share, half its fifth's and the bass's share of it
func tonicLean(c, b [12]float64, r int) float64 {
	return c[r] + 0.5*c[(r+7)%12] + b[r]
}

func sum12(c [12]float64) (s float64) {
	for _, v := range c {
		s += v
	}
	return s
}

func normalize(c *[12]float64) {
	var sum float64
	for _, v := range c {
		sum += v
	}
	if sum > 0 {
		for i := range c {
			c[i] /= sum
		}
	}
}

// barChroma is each bar's chroma, summed over the frames it spans
func (f *RipFrames) barChroma(g ripGrid) [][12]float64 {
	out := make([][12]float64, g.bars())
	for bar := range out {
		start, end := g.span(bar)
		for t := max(start, 0); t < end && t < f.frames(); t++ {
			for pc := range out[bar] {
				out[bar][pc] += f.Chroma[t][pc]
			}
		}
	}
	return out
}

// progression names each bar's chord by chordOf its chroma
func progression(bars [][12]float64, root int, scale ScaleID) []int {
	prog := make([]int, len(bars))
	for bar, c := range bars {
		prog[bar] = chordOf(c, root, scale)
	}
	return prog
}

// chordOf is the degree whose triad a chroma favors
func chordOf(c [12]float64, root int, scale ScaleID) int {
	iv := scaleTable[scale]
	deg, best := 0, math.Inf(-1)
	for d := range iv {
		pc := func(k int) int { return (root + iv[(d+k)%len(iv)]) % 12 }
		if s := c[pc(0)] + 0.6*c[pc(2)] + 0.8*c[pc(4)]; s > best {
			deg, best = d, s
		}
	}
	return deg
}

// ripHit is one onset of a band's strength
type ripHit struct {
	frame    int
	strength float64
}

// pickHits takes the local peaks of v that rise OnsetFloor over its median of the
// surrounding second and OnsetMin of its loudest, the stronger of two within gap
// frames.
func pickHits(v []float64, gap int, p RipParams, hop, peak float64) []ripHit {
	n := len(v)
	half := int(0.5 / hop)
	m := newSlidingMedian(2*half + 1)
	med := make([]float64, n)
	for t := 0; t < n+half; t++ {
		x := 0.0
		if t < n {
			x, peak = v[t], max(peak, v[t])
		}
		mv := m.push(x)
		if c := t - half; c >= 0 && c < n {
			med[c] = mv
		}
	}
	var hits []ripHit
	for t := range n {
		if v[t] <= p.OnsetFloor*med[t]+p.OnsetMin*peak {
			continue
		}
		top := true
		for d := -2; d <= 2 && top; d++ {
			if u := t + d; u >= 0 && u < n && (v[u] > v[t] || (v[u] == v[t] && u < t)) {
				top = false
			}
		}
		if !top {
			continue
		}
		if k := len(hits) - 1; k >= 0 && t-hits[k].frame < gap {
			if v[t] > hits[k].strength {
				hits[k] = ripHit{t, v[t]}
			}
			continue
		}
		hits = append(hits, ripHit{t, v[t]})
	}
	return hits
}

// drumHits picks each drum's onsets off its strength. A front end's strength is how
// sure it is, so a drum it never grows sure of stays silent where the drum's loudest
// would raise its doubts to hits, and one striking under ripDrumsPerMinute is no part.
func (f *RipFrames) drumHits(p RipParams) [InstrClap][]ripHit {
	gap := max(int(p.OnsetGap/f.Hop), 1)
	var out [InstrClap][]ripHit
	for d := range f.Onset {
		if f.Strike == nil {
			out[d] = pickHits(f.Onset[d], gap, p, f.Hop, f.loud[d])
			continue
		}
		hits := pickHits(f.Onset[d], gap, p, f.Hop, 1)
		if float64(len(hits)) >= ripDrumsPerMinute*float64(len(f.Onset[d]))*f.Hop/60 {
			out[d] = hits
		}
	}
	return out
}

// struck picks the strikes of no pitch a front end hears, from the frame the music
// starts as the hits are (heardFrom): the peaks of Struck over the parameter, the
// surer of two within OnsetGap, each as hard as StruckVel says and of the drum a
// hit of which lies within a frame of it, the surest, or of none; nil where the
// front end hears none
func (f *RipFrames) struck(hits [InstrClap][]ripHit, from int, p RipParams) []RipHit {
	if f.Struck == nil {
		return nil
	}
	type drum struct {
		of   InstrumentType
		sure float64
	}
	near := map[int]drum{}
	for d, hs := range hits {
		for _, h := range hs {
			for t := h.frame - 1; t <= h.frame+1; t++ {
				if h.strength > near[t].sure {
					near[t] = drum{InstrumentType(d), h.strength}
				}
			}
		}
	}
	out := []RipHit{}
	for _, h := range pickHits(f.Struck, max(int(p.OnsetGap/f.Hop), 1), RipParams{OnsetMin: p.Struck}, f.Hop, 1) {
		if h.frame < from-2 {
			continue
		}
		s := RipHit{Start: float64(h.frame) * f.Hop, Drum: -1, Vel: f.StruckVel[h.frame]}
		if d, ok := near[h.frame]; ok {
			s.Drum = d.of
		}
		out = append(out, s)
	}
	return out
}

// ripPieces are a kit's pieces as pieceHits names them: which of each line's hits
// another piece takes, a cymbal the hihat's and a clap the kick's and the snare's;
// the claps', the toms' and the other cymbals' hits, those struck with a hihat among
// them, a hit's strength as hard as the line or the struck head says there; which
// cymbal is struck about a frame; and laid, every cymbal's hit as heard (hearCymbals),
// in time
type ripPieces struct {
	taken                [InstrClap][]bool // by the line's hits, in their order; nil where none is asked
	claps, toms, cymbals []ripHit
	which                func(frame int) InstrumentType
	laid                 []ripStroke
}

// ripStroke is a cymbal's hit as a rip lays it: its drum, frame, velocity and
// length, 0 its whole sound
type ripStroke struct {
	drum        InstrumentType
	frame       int
	vel, length float64
}

// pieceHits names what a front end says of a kit's pieces, from the frame the music
// starts: a clap, a tom, and a cymbal the hihat's line leaves, is its head's peak over
// its bar where the struck head strikes. A hit of the hihat's line is a cymbal's where
// the cymbal's head is over its bar within two frames, and both drums' where the hat's
// is over that bar too. One of the kick's or the snare's within two frames of a clap is
// the clap's, and both drums' where the kick's head is over the clap's bar too, or the
// snare's over the clap's own: a clap is heard as a snare far oftener than as a kick.
func (f *RipFrames) pieceHits(hits [InstrClap][]ripHit, from int, p RipParams) ripPieces {
	tom, hat, cym := f.Pieces[0], f.Pieces[1], f.Pieces[2]
	claps := f.Clap != nil && p.Clap > 0
	if f.Struck == nil || tom == nil && !claps {
		return ripPieces{}
	}
	n := len(f.Struck)
	near := func(t int, do func(u int)) {
		for u := max(t-2, 0); u <= min(t+2, n-1); u++ {
			do(u)
		}
	}
	top := func(v []float64, t int) (m float64) {
		near(t, func(u int) { m = max(m, v[u]) })
		return m
	}
	gap := max(int(p.OnsetGap/f.Hop), 1)
	strike := slices.Repeat([]int{-1}, n) // the struck head's strike within two frames, if any
	for _, h := range pickHits(f.Struck, gap, RipParams{OnsetMin: p.Struck}, f.Hop, 1) {
		near(h.frame, func(u int) { strike[u] = h.frame })
	}
	struck := func(v []float64, bar float64) (out []ripHit) { // v's peaks over bar that are strikes
		for _, h := range pickHits(v, gap, RipParams{OnsetMin: bar}, f.Hop, 1) {
			if s := strike[h.frame]; s >= 0 && h.frame >= from-2 {
				out = append(out, ripHit{h.frame, f.StruckVel[s]})
			}
		}
		return out
	}
	var out ripPieces
	if claps {
		out.claps = struck(f.Clap, p.Clap)
		clap := make([]float64, n) // how sure the clap within two frames is, 0 for none
		for _, h := range out.claps {
			near(h.frame, func(u int) { clap[u] = f.Clap[h.frame] })
		}
		for _, h := range hits[InstrKick] {
			out.taken[InstrKick] = append(out.taken[InstrKick], clap[h.frame] > 0 && h.strength <= p.Clap)
		}
		for _, h := range hits[InstrSnare] {
			out.taken[InstrSnare] = append(out.taken[InstrSnare], h.strength <= clap[h.frame])
		}
	}
	if tom == nil {
		return out
	}
	// a bell is written a ride: no model has told the two apart
	out.which = func(t int) InstrumentType {
		crash, ride, bell := f.Cymbals[0], f.Cymbals[1], f.Cymbals[2]
		if crash != nil && top(crash, t) > max(top(ride, t), top(bell, t)) {
			return InstrCrash
		}
		return InstrRide
	}
	line := make([]bool, n)
	loud := lineLoud(hits, [InstrClap]float64{})[InstrHihat]
	for _, h := range hits[InstrHihat] {
		c, o := top(cym, h.frame) > p.Cymbal, top(hat, h.frame) > p.Cymbal
		out.taken[InstrHihat] = append(out.taken[InstrHihat], c && !o)
		if c && o {
			out.cymbals = append(out.cymbals, ripHit{h.frame, hitVel(h.strength, loud)})
		}
		near(h.frame, func(u int) { line[u] = true })
	}
	out.toms = struck(tom, p.Tom)
	for _, h := range struck(cym, p.Cymbal) {
		if !line[h.frame] {
			out.cymbals = append(out.cymbals, h)
		}
	}
	return out
}

// A cymbal as heard (doc/audio.md §9): the treble a hit adds over the sound
// before it, the notes' harmonics left out, and how long and how loud it plays
const (
	ringLo      = 2500.0 // Hz, the treble a ring is read in, to ringHi
	ringHi      = 11000.0
	ringBefore  = 0.045 // seconds read before a hit, ending ringGap before it
	ringGap     = 0.01
	ringFrom    = 0.03 // seconds after a hit its ring is read from, to ringTo
	ringTo      = 0.09
	ringStroke  = 0.02    // seconds from a hit its stroke is read over
	ringN       = 2048    // the transform every window is read through, 10.8 Hz bins
	ringFree    = 1.0 / 6 // the share of the treble's bins the notes must leave free to read them alone
	shortHit    = 0.2     // seconds a hit that does not ring sounds: the bank cymbal's tenth
	loneHit     = 0.045   // seconds no other drum lands within of a short hit whose stroke is read
	loneFewest  = 4       // the short hits read so it takes to move every one
	cymbalFloor = -12.0   // dB a hit's loudness moves down to at most, never up
	ripPlays    = -16.0   // dB under full scale a rip's song plays at, by its mean power
)

// ripPieceHit is a hit of the hihat's line or a cymbal of the kit's own as
// hearCymbals reads it: its velocity, the line's or the struck head's, whether it
// is a cymbal's, and which
type ripPieceHit struct {
	frame  int
	vel    float64
	cymbal bool
	drum   InstrumentType
	read   *ringRead
}

// hearCymbals reads the hits pieceHits named a cymbal's as heard, x the
// recording at RipRate: each plays as long as heard and as loud, never louder
// than named
func (ev *ripEvents) hearCymbals(x []float64, hop, tuning float64) {
	pc := &ev.pieces
	if !slices.Contains(pc.taken[InstrHihat], true) && len(pc.cymbals) == 0 {
		return
	}
	loud := lineLoud(ev.hits, [InstrClap]float64{})[InstrHihat]
	var hs []ripPieceHit
	for i, h := range ev.hits[InstrHihat] {
		hs = append(hs, ripPieceHit{frame: h.frame, vel: hitVel(h.strength, loud), cymbal: pc.taken[InstrHihat][i], drum: pc.which(h.frame)})
	}
	for _, h := range pc.cymbals {
		hs = append(hs, ripPieceHit{frame: h.frame, vel: h.strength, cymbal: true, drum: pc.which(h.frame)})
	}
	slices.SortStableFunc(hs, func(a, b ripPieceHit) int { return a.frame - b.frame })
	at := make([]float64, len(hs))
	for i, h := range hs {
		at[i] = float64(h.frame) * hop
	}
	rd := newRingReader(x, slices.Concat(ev.melody, ev.bass), tuning, hop)
	read := func(i int) *ringRead {
		if hs[i].read == nil {
			r := rd.read(hitStart(x, 0, at[i]))
			hs[i].read = &r
		}
		return hs[i].read
	}
	db := rd.loudness(hs, read, ev.others(hs, hop), at)
	for i, h := range hs {
		if !h.cymbal {
			continue
		}
		length := shortHit
		if read(i).rings() {
			length = 0
		}
		pc.laid = append(pc.laid, ripStroke{h.drum, h.frame, h.vel * math.Pow(10, db[i]/20), length})
	}
}

// others is the second of every hit, the kick's, the snare's, the claps', the toms'
// and those of hs, in time: what a short hit's stroke is read clear of
func (ev *ripEvents) others(hs []ripPieceHit, hop float64) []float64 {
	var out []float64
	for _, h := range slices.Concat(ev.hits[InstrKick], ev.hits[InstrSnare], ev.pieces.claps, ev.pieces.toms) {
		out = append(out, float64(h.frame)*hop)
	}
	for _, h := range hs {
		out = append(out, float64(h.frame)*hop)
	}
	slices.Sort(out)
	return out
}

// ringReader reads hits' treble off a recording at RipRate: a window's power
// at each of the treble's bins, a unit noise reading one, and the bins the
// notes sounding over a read leave free
type ringReader struct {
	x                    []float64
	notes                []ripNote
	tuning, hop          float64
	lo, hi               int       // the treble's bins
	before, stroke, ring []float64 // each window's Hann
	re, im               []float64
}

func newRingReader(x []float64, notes []ripNote, tuning, hop float64) *ringReader {
	hann := func(sec float64) []float64 {
		w := make([]float64, int(math.Round(sec*RipRate)))
		for i := range w {
			w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(len(w)))
		}
		return w
	}
	return &ringReader{x: x, notes: notes, tuning: tuning, hop: hop,
		lo: int(math.Ceil(ringLo * ringN / RipRate)), hi: int(math.Floor(ringHi * ringN / RipRate)),
		before: hann(ringBefore), stroke: hann(ringStroke), ring: hann(ringTo - ringFrom),
		re: make([]float64, ringN), im: make([]float64, ringN)}
}

// power is y's power at each of the treble's bins under window w from sample
// a, the samples outside y silent
func (r *ringReader) power(y []float64, a int, w []float64) []float64 {
	clear(r.re)
	clear(r.im)
	var sum float64
	for i, v := range w {
		if j := a + i; j >= 0 && j < len(y) {
			r.re[i] = y[j] * v
		}
		sum += v * v
	}
	fft(r.re, r.im)
	out := make([]float64, r.hi-r.lo+1)
	for k := range out {
		re, im := r.re[r.lo+k], r.im[r.lo+k]
		out[k] = (re*re + im*im) / sum
	}
	return out
}

// free is the treble's bins no harmonic of a note sounding from second a to b
// lies within the shorter window's lobe of
func (r *ringReader) free(a, b float64) []bool {
	free := slices.Repeat([]bool{true}, r.hi-r.lo+1)
	const lobe, bin = 2 / ringBefore, float64(RipRate) / ringN
	for _, n := range r.notes {
		cells := n.cells
		if len(cells) < 2 {
			cells = []ripVisit{{midi: n.midi, start: n.start, end: n.end}}
		}
		for _, c := range cells {
			if float64(c.start)*r.hop > b || float64(c.end)*r.hop < a {
				continue
			}
			f0 := NoteFreq(c.midi) * math.Pow(2, r.tuning/1200)
			for h := 1.0; h*f0-lobe <= ringHi; h++ {
				for k := max(int(math.Ceil((h*f0-lobe)/bin)), r.lo); k <= min(int((h*f0+lobe)/bin), r.hi); k++ {
					free[k-r.lo] = false
				}
			}
		}
	}
	return free
}

// ringRead is a hit's treble: the bins read, every one where the notes leave
// under ringFree of them free, and its mean power there over the window before
// the hit, its stroke's and its ring's
type ringRead struct {
	bins                 []int
	before, stroke, ring float64
}

// read is the treble of a hit that starts t seconds in
func (r *ringReader) read(t float64) ringRead {
	at := func(sec float64) int { return int(math.Round(sec * RipRate)) }
	free := r.free(t-ringGap-ringBefore, t+ringTo)
	var rd ringRead
	for k, f := range free {
		if f {
			rd.bins = append(rd.bins, k)
		}
	}
	if float64(len(rd.bins)) < ringFree*float64(len(free)) {
		rd.bins = make([]int, len(free))
		for k := range rd.bins {
			rd.bins[k] = k
		}
	}
	rd.before = meanAt(r.power(r.x, at(t-ringGap-ringBefore), r.before), rd.bins)
	rd.stroke = meanAt(r.power(r.x, at(t), r.stroke), rd.bins)
	rd.ring = meanAt(r.power(r.x, at(t+ringFrom), r.ring), rd.bins)
	return rd
}

// meanAt is v's mean at the indices at
func meanAt(v []float64, at []int) float64 {
	var sum float64
	for _, k := range at {
		sum += v[k]
	}
	return sum / float64(len(at))
}

// db is how far the ring stands over the sound before the hit, in dB
func (rd *ringRead) db() float64 { return 10 * math.Log10((rd.ring+1e-30)/(rd.before+1e-30)) }

// rings reports a ring over the sound before at all: the hit plays whole
func (rd *ringRead) rings() bool { return rd.db() > 0 }

// loudness is the dB each cymbal's hit moves by, cymbalFloor to none: the treble it
// adds, its ring's where it rings, as a share of the recording's mean power, against
// what its drum's registered sound adds there at its velocity as a share of a rip's
// song's, none where none is registered; a short hit's the median over those no other
// drum lands within loneHit of, others in seconds, where loneFewest are
func (r *ringReader) loudness(hs []ripPieceHit, read func(int) *ringRead, others, at []float64) []float64 {
	db := make([]float64, len(hs))
	var mean float64
	for _, v := range r.x {
		mean += v * v / float64(len(r.x))
	}
	if mean == 0 {
		return db
	}
	refs := map[InstrumentType]*cymbalRef{}
	clamp := func(v float64) float64 { return min(max(v, cymbalFloor), 0) }
	var short []int
	var strokes []float64
	for i, h := range hs {
		if !h.cymbal {
			continue
		}
		ref, ok := refs[h.drum]
		if !ok {
			ref = r.bankCymbal(h.drum)
			refs[h.drum] = ref
		}
		if ref == nil {
			continue
		}
		rd := read(i)
		if rd.rings() {
			db[i] = clamp(10 * math.Log10((rd.ring-rd.before)/mean/ref.share(ref.ring, h.vel, rd.bins)))
			continue
		}
		short = append(short, i)
		lo, _ := slices.BinarySearch(others, at[i]-loneHit)
		if hi, _ := slices.BinarySearch(others, math.Nextafter(at[i]+loneHit, math.Inf(1))); hi-lo == 1 {
			strokes = append(strokes, 10*math.Log10(max(rd.stroke-rd.before, 1e-30)/mean/ref.share(ref.stroke, h.vel, rd.bins)))
		}
	}
	if len(strokes) >= loneFewest {
		for _, i := range short {
			db[i] = clamp(median(strokes))
		}
	}
	return db
}

// cymbalRef is the registered cymbal's treble at each velocity layer, its
// strokes' mean power at each bin over a stroke's window and a ring's: what a
// rip's song plays a cymbal's hit on
type cymbalRef struct {
	of           *SoundDef
	vel          []float64
	stroke, ring [][]float64
}

// bankCymbals is each drum's last bankCymbal: a registered sound is never written,
// another put in its place, so one read off the same sound is the same
var bankCymbals [DrumCount]atomic.Pointer[cymbalRef]

// bankCymbal reads the treble of a cymbal's registered sound, which a rip's hit on
// it plays; nil where none is registered. It is one reading a sound, not one a rip.
func (r *ringReader) bankCymbal(drum InstrumentType) *cymbalRef {
	d := SoundDefByName(drumSoundNames[drum])
	if d == nil {
		return nil
	}
	if ref := bankCymbals[drum].Load(); ref != nil && ref.of == d {
		return ref
	}
	t := renderTakes(d, SoundShape{}, nil)
	ref := &cymbalRef{of: d, vel: t.vel}
	for _, takes := range t.layers {
		stroke, ring := make([]float64, r.hi-r.lo+1), make([]float64, r.hi-r.lo+1)
		for _, take := range takes {
			y := resample(take, AudioSampleRate, RipRate)
			for k, v := range r.power(y, 0, r.stroke) {
				stroke[k] += v / float64(len(takes))
			}
			for k, v := range r.power(y, int(math.Round(ringFrom*RipRate)), r.ring) {
				ring[k] += v / float64(len(takes))
			}
		}
		ref.stroke, ref.ring = append(ref.stroke, stroke), append(ref.ring, ring)
	}
	bankCymbals[drum].Store(ref)
	return ref
}

// share is the registered cymbal's treble of, its strokes' or its rings', at
// velocity vel over a read's bins, as a share of a rip's song's mean power
func (ref *cymbalRef) share(of [][]float64, vel float64, bins []int) float64 {
	return vel * vel * meanAt(of[nearestLayer(ref.vel, vel)], bins) / math.Pow(10, ripPlays/10)
}

// drums quantizes the hits to the grid, a hit's velocity its strength against
// its line's loudest (lineLoud); tr keeps where each went
func (g *ripGrid) drums(r *Rip, hits [InstrClap][]ripHit, loud [InstrClap]float64, tr *ripTrace) {
	loud = lineLoud(hits, loud)
	for d := range hits {
		for _, h := range hits[d] {
			bar, step, why := g.hit(r, InstrumentType(d), h.frame, hitVel(h.strength, loud[d]), 0)
			if tr == nil {
				continue
			}
			if why != WhyNone {
				tr.hit(StageBars, RipDropped, why, InstrumentType(d), h.frame, 0)
			} else if at, ok := r.stepAt(bar, step); ok {
				tr.hit(StageBars, RipMoved, WhyNone, InstrumentType(d), h.frame, at)
			}
		}
	}
}

// lineLoud is each line's loudest hit: loud's where it is not zero, else the
// strongest of the line's hits
func lineLoud(hits [InstrClap][]ripHit, loud [InstrClap]float64) [InstrClap]float64 {
	for d, hs := range hits {
		if loud[d] == 0 {
			for _, h := range hs {
				loud[d] = max(loud[d], h.strength)
			}
		}
	}
	return loud
}

// hitVel is a line's hit's velocity: its strength against the line's loudest,
// 0.4 for none to 1 for the loudest
func hitVel(strength, loudest float64) float64 {
	return 0.4 + 0.6*strength/loudest
}

// hit quantizes a drum's hit of a length, 0 its whole sound, to the grid, two on
// one step one at the louder's velocity and the longer's length: its bar and
// step, or why it is not laid there
func (g *ripGrid) hit(r *Rip, d InstrumentType, frame int, vel, length float64) (bar, step int, why RipWhy) {
	bar, step, ok := g.at(frame)
	if !ok {
		return 0, 0, WhyOutside
	}
	evs := &r.Bars[bar].Drums[d]
	if i := slices.IndexFunc(*evs, func(s Step) bool { return s.Pos == step }); i >= 0 {
		s := &(*evs)[i]
		s.Vel = max(s.Vel, vel)
		if length == 0 || s.Length > 0 && length > s.Length {
			s.Length = length
		}
		return bar, step, WhyHeld
	}
	*evs = append(*evs, Step{Pos: step, Vel: vel, Length: length})
	return bar, step, WhyNone
}

// ripNote is a stretch of frames the pitch track held one pitch over, with the
// voice genes the front end heard over its frames when it hears those, and what
// it said plays the note's own pitch when it tells that (RipVoiceSize values)
type ripNote struct {
	start, end, midi int
	vel              float64
	strength         float64 // mean salience over the note, against the register's reference loudness
	second           bool    // heard under another note of the register, then on a line over the bass other than the melody
	line             int     // its line over the bass (RipNote.Line), -1 the bass line
	bright           float64 // RipNote.Bright
	bend, bendAt     float64 // RipNote.Bend and BendAt
	voice, said      []float64
	cells            []ripVisit // the cells its sound passed through, when other than its own
	laid             *ripLaid   // where a stream laid it, nil offline and for a note no bar holds
}

// ripLaid is a frozen note's step and the rip's bar it lies in
type ripLaid struct {
	bar  int
	step Step
}

// moved is the note some frames later
func (n ripNote) moved(frames int) ripNote {
	n.start, n.end = n.start+frames, n.end+frames
	return n
}

// note is the note as the transcript holds it, but for its voice
func (n ripNote) note(hop float64) RipNote {
	return RipNote{Start: float64(n.start) * hop, End: float64(n.end) * hop, MIDI: n.midi, Vel: n.vel, Bass: n.line < 0, Second: n.line > 0, Line: max(n.line, 0), Bright: n.bright, Bend: n.bend, BendAt: n.bendAt, Program: -1}
}

// notes tracks a register's lines: the bass as one path, the melody as two
// decoded together where SecondVoice is set, the second's notes kept where they
// reach SecondVoice of the register's mean strength and last twice MinNote, which
// drops a decaying partial's. The melody comes back as one list, which streams
// parts into its lines once settle has given the bass what both registers heard.
func (f *RipFrames) notes(lo, hi int, p RipParams) []ripNote {
	if p.SecondVoice <= 0 || lo < RipMelodyLow {
		return f.path(lo, hi, p)
	}
	first, second := f.pair(lo, hi, p)
	all := slices.Concat(first, second)
	if len(all) == 0 {
		return nil
	}
	var strength float64
	for _, n := range all {
		strength += n.strength
	}
	strength /= float64(len(all))
	short := max(int(2*p.MinNote/f.Hop), 1)
	kept := slices.Clone(first)
	for _, n := range second {
		if n.strength >= p.SecondVoice*strength && n.end-n.start >= short {
			kept = append(kept, n)
		}
	}
	return kept
}

// head is a head's score for midi at frame t, zero outside the frames and the pitches
func (f *RipFrames) head(h []float32, t, midi int) float32 {
	if h == nil || t < 0 || t >= f.frames() || !f.Pitches().Holds(midi) {
		return 0
	}
	return h[f.cell(t, midi)]
}

// peaks reports whether a head's score for midi peaks at t, at least over
func (f *RipFrames) peaks(h []float32, t, midi int, over float64) bool {
	v := f.head(h, t, midi)
	return h != nil && float64(v) >= over && v >= f.head(h, t-1, midi) && v > f.head(h, t+1, midi)
}

// struck reports whether state s's strike peaks at t over the register's bar,
// StrikeLow under the melody's register
func (r register) struck(t, s int, p RipParams) bool {
	return r.f.peaks(r.f.Strike, t, r.lo+s, r.bar(p))
}

// bar is how sure a strike of the register must be: StrikeLow under the
// melody's register
func (r register) bar(p RipParams) float64 {
	if r.lo < RipBassTop {
		return p.StrikeLow
	}
	return p.Strike
}

// refusal is why state s's strike at t starts no note, in the order strikes
// asks, with the pitch's last note struck at last; WhyNone where it starts one
func (r register) refusal(t, s, last, gap int, p RipParams, sounds func(t, s int) bool) RipWhy {
	switch {
	case !r.struck(t, s, p):
		return WhyUnderBar
	case t-last < gap:
		return WhyAgain
	case r.f.stronger(t, r.lo+s, r.lo, -12, -19, -24): // partials of the register's own strikes only, as a bass note often doubles a melody note
		return WhyPartial
	case !sounds(t, s):
		return WhySilent
	}
	return WhyNone
}

// stronger reports a stronger strike within two frames of t at one of the
// intervals ds from midi, at or over from
func (f *RipFrames) stronger(t, midi, from int, ds ...int) bool {
	for _, d := range ds {
		for u := t - 2; u <= t+2 && midi+d >= from; u++ {
			if f.head(f.Strike, u, midi+d) > f.head(f.Strike, t, midi) {
				return true
			}
		}
	}
	return false
}

// renews reports a strike sure enough to start a sounding pitch again: another
// note's attack sets off strikes on the pitches ringing, a tone either side as
// sure as its own
func (r register) renews(t, s int, p RipParams) bool {
	f := r.f
	return r.struck(t, s, p) && float64(f.head(f.Strike, t, r.lo+s)) >= p.StrikeAgain && !f.stronger(t, r.lo+s, f.Pitches().Min, -2, -1, 1, 2)
}

// least is the frames a note of pitch midi struck at t lasts at least: MinPiano's
// or MinSung's where that is set and the front end says a piano or a singer plays
// the pitch over MinNote of frames from t, MinNote's else
func (f *RipFrames) least(t, midi int, p RipParams) int {
	frames := func(s float64) int { return max(int(s/f.Hop), 1) }
	if p.MinPiano > 0 || p.MinSung > 0 {
		switch by := f.playedBy(t, midi, frames(p.MinNote)); {
		case by == "piano" && p.MinPiano > 0:
			return frames(p.MinPiano)
		case by == "voice" && p.MinSung > 0:
			return frames(p.MinSung)
		}
	}
	return frames(p.MinNote)
}

// playedBy is the family of the highest share in what the front end said plays
// pitch midi over n frames from t, each frame weighed by the pitch's salience
// there; "" where it was told of no frame
func (f *RipFrames) playedBy(t, midi, n int) string {
	if f.Voices == nil {
		return ""
	}
	names, cell := len(RipFamilies)-1, midi-f.Pitches().Min
	var said [len(RipFamilies)]float64
	for u := max(t, 0); u < min(t+n, f.frames()); u++ {
		k := slices.Index(f.VoiceAt[u*RipVoiceCells:][:RipVoiceCells], uint8(cell))
		if k < 0 {
			continue
		}
		w := float64(f.Salience[f.cell(u, midi)])
		for j, b := range f.Voices[(u*RipVoiceCells+k)*RipVoiceSize:][:names] {
			said[j] += w * float64(b)
		}
	}
	top := slices.Max(said[:names])
	if top == 0 {
		return ""
	}
	return RipFamilies[slices.Index(said[:names], top)]
}

// until is the frame a note of state s struck at t ends on: past the shortest it
// may last (least), where its salience falls under Voicing of the reference or its
// release peaks over Release, or where a sure strike renews it, past StrikeGap, or
// within that shortest where it is the surer: a pitch struck twice at once is one note
func (r register) until(t, s int, p RipParams) int {
	f := r.f
	T, short, gap := f.frames(), f.least(t, r.lo+s, p), int(p.StrikeGap/f.Hop)
	surer := func(u int) bool { return f.head(f.Strike, u, r.lo+s) > f.head(f.Strike, t, r.lo+s) }
	end := t + 1
	for end < T && !(r.renews(end, s, p) && (end-t < short && surer(end) || end-t >= gap)) &&
		(end < t+short || r.sal(end, s) >= p.Voicing*r.ref && !f.peaks(f.Release, end, r.lo+s, p.Release)) {
		end++
	}
	return end
}

// strikes reads a register's notes from a front end that hears each pitch struck:
// a note starts where a strike peaks over Strike, as hard as the front end heard,
// and lasts, any number at once, to its end (until). None starts where the pitch
// never sounds, at a stronger strike's partial, or within StrikeGap of its last.
func (f *RipFrames) strikes(lo, hi int, p RipParams, tr *ripTrace) []ripNote {
	r, ok := f.register(lo, hi)
	if !ok {
		for midi := lo; tr != nil && midi < lo+registerReach(lo, hi); midi++ {
			tr.passed(f, 0, f.frames(), midi, WhyUnheard)
		}
		return nil
	}
	T, gap := f.frames(), int(p.StrikeGap/f.Hop)
	sounds := func(t, s int) bool {
		for u, end := t, min(t+f.least(t, r.lo+s, p), T); u < end; u++ {
			if r.sal(u, s) >= p.StrikeHold*r.ref {
				return true
			}
		}
		return false
	}
	var notes []ripNote
	for s := range r.reach {
		last := -gap
		for t := 0; t < T; {
			if why := r.refusal(t, s, last, gap, p, sounds); why != WhyNone {
				tr.refuse(r, t, s, why, p)
				t++
				continue
			}
			end := r.until(t, s, p)
			if end-t >= f.least(t, r.lo+s, p) {
				last = t
				n := r.note(t, end, s)
				if f.Velocity != nil {
					n.vel = min(max(float64(f.head(f.Velocity, t, lo+s)), 0.1), 1)
				}
				notes = append(notes, n)
			} else {
				tr.refuse(r, t, s, WhyShort, p)
			}
			tr.passed(f, t+1, end, lo+s, WhyInside)
			t = end
			// let go under a pedal it rings on, and only a sure strike starts it again
			for t < T && r.sal(t, s) >= p.Voicing*r.ref && !r.renews(t, s, p) {
				t++
			}
			tr.passed(f, end, t, lo+s, WhyRung)
		}
	}
	tr.made(StageStrikes, notes...)
	slices.SortFunc(notes, func(a, b ripNote) int { return cmp.Or(a.start-b.start, a.midi-b.midi) })
	if f.Cents != nil {
		var before []ripNote
		if tr != nil {
			before = slices.Clone(notes)
		}
		notes = r.glides(notes, p, func(t, midi int) bool { return r.renews(t, midi-lo, p) || f.peaks(f.Strike, t, midi, ripSure) },
			func(t, midi int) bool { return f.peaks(f.Release, t, midi, p.Release) })
		tr.between(StageGlides, before, notes)
	}
	return notes
}

// ripHalfCell is the cents from a pitch's center to its cell's edge: frequencies
// nearer each other than that are nearer one pitch than a semitone apart
const ripHalfCell = 50.0

// What tells a rest from a slide, and a step from a lean, in a sound followed
// past its cell (glides), beside the errors the front end states
const (
	// ripStill is the cents the halves of a visit may lie apart where it rests:
	// under the half a cell a slide straight across one puts between them, over
	// what the pitch of a note sung or bowed wanders
	ripStill = 45.0
	// ripSlide is the cents a second a resting sound moves at the most, a
	// semitone in a quarter of one
	ripSlide = 400.0
	// ripStep is the cents between two rests that make them two notes: under the
	// semitone a step sung or bowed loosely moves, over what one note leans
	ripStep = 80.0
	// ripSure is how sure a strike starts its note though another sound comes
	// into its cell, whatever is struck a tone either side
	ripSure = 0.92
)

// named is the frequency pitch midi's cell names at frame t, in cents from MIDI
// 0, and the error the front end states for it
func (f *RipFrames) named(t, midi int) (cents, err float64) {
	i := f.cell(t, midi)
	return 100*float64(midi) + float64(f.Cents[i]), float64(f.CentsError[i])
}

// oneFrequency says whether two readings name one frequency: nearer each other
// than half a cell by more than the errors stated for them, so a reading the
// front end is unsure of names none
func oneFrequency(a, ea, b, eb float64) bool { return math.Abs(a-b)+ea+eb < ripHalfCell }

// ripVisit is a stretch of one sound in one pitch's cell: the frequency it sits
// at there, in cents from MIDI 0, and the error stated for it, both medians, and
// whether it rests there, MinNote at least with its halves nearer each other than
// a slide puts them (ripStill, ripSlide) or the errors stated for them, or passes
type ripVisit struct {
	midi, start, end int
	level, err       float64
	rests            bool
}

// rest reads where a visit's sound sits and whether it rests there, its halves
// within still cents of each other or within their errors, which it reports
func (f *RipFrames) rest(v *ripVisit, short int, still float64) bool {
	if n := v.end - v.start; n >= short && n > 1 {
		a, ea := f.stood(v.start, v.start+n/2, v.midi)
		b, eb := f.stood(v.end-n/2, v.end, v.midi)
		v.rests = math.Abs(a-b) <= max(ea+eb, still)
	}
	v.level, v.err = f.stood(v.start, v.end, v.midi)
	return v.rests
}

// stood is the frequency pitch midi's cell names over frames a to b and the error
// stated for it, each the frames' median
func (f *RipFrames) stood(a, b, midi int) (cents, err float64) {
	at, e := make([]float64, b-a), make([]float64, b-a)
	for i := range at {
		at[i], e[i] = f.named(a+i, midi)
	}
	return median(at), median(e)
}

// glides follows each note's sound past its cell, when a front end hears where
// in its cell each pitch sits: where the reading is sure the sound is nearer the
// next pitch, or the cell loses it, and the next cell sounds naming the frequency
// this one named a frame before (oneFrequency), the note sounds on there, and
// only a sure strike starts another. A reading that surely jumps ends the note.
func (r register) glides(notes []ripNote, p RipParams, sure, released func(t, midi int) bool) []ripNote {
	f, T := r.f, r.f.frames()
	voiced := func(t, midi int) bool {
		return f.Pitches().Holds(midi) && float64(f.Salience[f.cell(t, midi)]) >= p.Voicing*r.ref
	}
	taken := make([]bool, len(notes)) // read into a sound, its own or another's
	starts := map[[2]int]int{}        // a pitch and a frame: the note starting there
	in := map[int][]int{}             // a pitch: its notes
	for i, n := range notes {
		starts[[2]int{n.midi, n.start}], in[n.midi] = i, append(in[n.midi], i)
	}
	held := map[int][]ripVisit{} // a pitch: the stretches of its cell the sounds read hold
	holds := func(t, midi int) bool {
		return slices.ContainsFunc(held[midi], func(v ripVisit) bool { return v.start <= t && t < v.end })
	}
	// next is the frame the sound of visit v leaves its cell at and the pitch whose
	// cell takes it there, 0 for none; the first visit is the note as strikes read it
	next := func(v ripVisit, first bool) (int, int) {
		for t := v.start + 1; t < T; t++ {
			here, lost := voiced(t, v.midi), false
			wait := first && t < v.end // strikes waits MinNote for a struck pitch to sound
			switch {
			case wait:
				lost = !here
			case first:
				if lost = true; here {
					return t, 0 // let go or struck again
				}
			case !here:
				lost = true
			case released(t, v.midi):
				return t, 0
			default:
				if j, ok := starts[[2]int{v.midi, t}]; ok && !taken[j] {
					if sure(t, v.midi) {
						return t, 0
					}
					taken[j] = true
				}
			}
			if !voiced(t-1, v.midi) {
				if lost && !wait {
					return t, 0
				}
				continue
			}
			was, ew := f.named(t-1, v.midi)
			takes := func(to int) bool {
				if !voiced(t, to) {
					return false
				}
				is, ei := f.named(t, to)
				return oneFrequency(was, ew, is, ei)
			}
			side := v.midi + 1 // the pitch the sound was nearer
			if was < 100*float64(v.midi) {
				side = v.midi - 1
			}
			if lost {
				for _, to := range [2]int{side, 2*v.midi - side} {
					if takes(to) {
						return t, to
					}
				}
				if wait {
					continue
				}
				return t, 0
			}
			is, ei := f.named(t, v.midi)
			if off := is - 100*float64(v.midi); math.Abs(off)-ei > ripHalfCell {
				if to := v.midi + int(math.Copysign(1, off)); takes(to) {
					return t, to
				}
				if math.Abs(is-was)-ei-ew >= ripHalfCell {
					return t, 0 // what the cell hears now is another sound
				}
			}
		}
		return T, 0
	}
	// enter takes pitch midi's cell at frame t for a sound: not one another sound
	// holds or a sure strike's note sounds in, and with it the note read there
	enter := func(t, midi int) bool {
		if holds(t, midi) {
			return false
		}
		for _, j := range in[midi] {
			if o := notes[j]; !taken[j] && o.start <= t && t < o.end {
				if sure(o.start, midi) {
					return false
				}
				taken[j] = true
			}
		}
		return true
	}
	var out []ripNote
	for i, n := range notes {
		if taken[i] {
			continue
		}
		taken[i] = true
		// a note no sure strike started whose last frame names the frequency a sound
		// read holds in the cell beside it is that sound, heard from the next cell
		if a, ea := f.named(n.end-1, n.midi); !sure(n.start, n.midi) && slices.ContainsFunc([]int{n.midi - 1, n.midi + 1}, func(m int) bool {
			if !holds(n.end-1, m) {
				return false
			}
			b, eb := f.named(n.end-1, m)
			return oneFrequency(a, ea, b, eb)
		}) {
			continue
		}
		sound := []ripVisit{{midi: n.midi, start: n.start, end: n.end}}
		for {
			v := &sound[len(sound)-1]
			end, to := next(*v, len(sound) == 1)
			if v.end = end; to == 0 || !enter(end, to) {
				break
			}
			sound = append(sound, ripVisit{midi: to, start: end})
		}
		short := f.least(n.start, n.midi, p)
		for k := range sound {
			f.rest(&sound[k], short, min(ripStill, ripSlide*f.Hop*float64((sound[k].end-sound[k].start)/2)))
			held[sound[k].midi] = append(held[sound[k].midi], sound[k])
		}
		out = append(out, r.parted(n, sound, short)...)
	}
	slices.SortFunc(out, func(a, b ripNote) int { return cmp.Or(a.start-b.start, a.midi-b.midi) })
	return out
}

// parted is a sound's visits as its notes: a visit that rests ripStep or more
// from where the sound last rested, their errors counted, is a step that landed
// and starts a note; the visits that pass belong to the note they follow,
// or the first, as its glide and its scoop. Each has the velocity the sound was
// struck with, and lasts short frames at least.
func (r register) parted(struck ripNote, sound []ripVisit, short int) []ripNote {
	var out []ripNote
	from, last := 0, -1
	for i := 0; i <= len(sound); i++ {
		if i < len(sound) && !sound[i].rests {
			continue
		}
		if i < len(sound) && (last < 0 || math.Abs(sound[last].level-sound[i].level)+sound[last].err+sound[i].err < ripStep) {
			last = i
			continue
		}
		if g := sound[from:i]; g[len(g)-1].end-g[0].start >= short {
			out = append(out, r.glided(struck, g, short))
		}
		from, last = i, i
	}
	return out
}

// glided is one note of a sound's visits: at the pitch of its longest rest, or
// the next where the rest surely sits nearer it; where it rests nowhere, at the
// first visit's, from where it starts. Its bend is the semitones it surely ends
// half a cell or more from that level, from the share of its length it last
// stood there
func (r register) glided(struck ripNote, g []ripVisit, short int) ripNote {
	f, start, end := r.f, g[0].start, g[len(g)-1].end
	n := ripNote{start: start, end: end, midi: g[0].midi, vel: struck.vel, voice: f.voiceOver(start, end)}
	// edge is where the sound sits at frame at of a visit: where it stands over
	// the MinNote of frames a to b around it, or else that frame's own reading
	edge := func(a, b, midi, at int) (float64, float64) {
		if v := (ripVisit{midi: midi, start: a, end: b}); f.rest(&v, short, 0) {
			return v.level, v.err
		}
		return f.named(at, midi)
	}
	level, _ := edge(start, min(start+short, g[0].end), n.midi, start)
	rest := -1
	for i, v := range g {
		if v.rests && (rest < 0 || v.end-v.start > g[rest].end-g[rest].start) {
			rest = i
		}
		for t := v.start; t < v.end; t++ {
			n.strength += float64(f.Salience[f.cell(t, v.midi)])
		}
	}
	n.strength /= float64(end-start) * r.ref
	if rest >= 0 {
		level, n.midi = g[rest].level, g[rest].midi
		if math.Abs(level-100*float64(n.midi))-g[rest].err > ripHalfCell {
			n.midi = min(max(int(math.Round(level/100)), f.Pitches().Min), f.Pitches().Max-1)
		}
	}
	if len(g) > 1 || n.midi != g[0].midi {
		n.cells = slices.Clone(g)
	}
	last := g[len(g)-1]
	to, e := edge(max(end-short, last.start), end, last.midi, end-1)
	if math.Abs(to-level)-e < ripHalfCell {
		return n
	}
	n.bend = min(max(math.Round(to-level)/100, -MaxStepBend), MaxStepBend)
	for k := len(g) - 1; k >= 0; k-- {
		for t := g[k].end - 1; t >= g[k].start; t-- {
			if at, e := f.named(t, g[k].midi); math.Abs(at-level) <= e {
				n.bendAt = min(math.Round(float64(t+1-start)/float64(end-start)*100)/100, 0.99)
				return n
			}
		}
	}
	return n
}

// lines reads the registers. A front end that hears each pitch struck reads both by
// strikes, any number at once, the bass line's own notes kept only where no strike
// sounds, as a plain bass's are struck softly, and long and strong enough to be sure.
// A low note with little sound at its own pitch is a higher note's shadow, and one
// that rises over none of its partials' steady levels is a tone that never stops.
func (f *RipFrames) lines(x []float64, p RipParams, tr *ripTrace) (bass, melody []ripNote) {
	rg := f.Pitches()
	line := f.notes(rg.Min, RipBassReach, p)
	if f.Strike == nil {
		melody = f.notes(RipMelodyLow, rg.Max, p)
		tr.made(StagePath, line...)
		tr.made(StagePath, melody...)
		return line, melody
	}
	melody, bass = f.strikes(RipBassTop, rg.Max, p, tr), f.strikes(rg.Min, RipBassTop, p, tr)
	struck := slices.Clone(bass)
	for _, n := range line {
		if n.midi >= RipBassTop || float64(n.end-n.start)*f.Hop < ripLineNote || n.strength < ripLineStrength {
			continue
		}
		over := 0
		for _, o := range struck {
			over += max(min(o.end, n.end)-max(o.start, n.start), 0)
		}
		if 4*over < n.end-n.start {
			bass = append(bass, n)
			tr.made(StagePath, n)
		}
	}
	steady := map[[2]int]ripSteady{}
	bass = slices.DeleteFunc(bass, func(n ripNote) bool {
		switch {
		case ownPitch(x, n, f.Hop, f.Tuning) < ripOwnPitch:
			tr.note(StageOwnPitch, RipDropped, WhyNone, n)
			return true
		case steadyRise(x, n, f.Hop, f.Tuning, steady) < ripSteadyRise:
			tr.note(StageSteadyRise, RipDropped, WhyNone, n)
			return true
		}
		return false
	})
	slices.SortFunc(bass, func(a, b ripNote) int { return cmp.Or(a.start-b.start, a.midi-b.midi) })
	return bass, melody
}

// ownPitch is how far a note's level at its own pitch, tuning cents off A440,
// stands over the stronger of its next two partials, in dB, over the 160 ms
// after its attack; x at RipRate.
func ownPitch(x []float64, n ripNote, hop, tuning float64) float64 {
	at := int((float64(n.start)*hop + 0.03) * RipRate)
	if at+ripToneWin > len(x) {
		return 0
	}
	f0 := 440 * math.Pow(2, (float64(n.midi-69)+tuning/100)/12)
	return newRipTone(f0).level(x, at) - max(newRipTone(2*f0).level(x, at), newRipTone(3*f0).level(x, at))
}

// ripToneWin is the samples a tone's level is read over, 160 ms at RipRate, and
// ripSteadyReads the most times a steady level is read across a recording
const (
	ripToneWin     = RipRate * 16 / 100
	ripSteadyReads = 240
)

// ripTone reads one frequency's level under a Hann window ripToneWin long
type ripTone struct{ c, s []float64 }

func newRipTone(hz float64) ripTone {
	t := ripTone{make([]float64, ripToneWin), make([]float64, ripToneWin)}
	for i := range ripToneWin {
		w, ph := 0.5-0.5*math.Cos(2*math.Pi*float64(i)/ripToneWin), 2*math.Pi*hz*float64(i)/RipRate
		t.c[i], t.s[i] = w*math.Cos(ph), w*math.Sin(ph)
	}
	return t
}

// level is the tone's in x from at, in dB
func (t ripTone) level(x []float64, at int) float64 {
	var re, im float64
	c, s := t.c, t.s[:len(t.c)]
	for i, v := range x[at : at+len(c)] {
		re += v * c[i]
		im += v * s[i]
	}
	return 10 * math.Log10(re*re+im*im+1e-12)
}

// ripSteady is a partial's tone and its steady level across a recording
type ripSteady struct {
	tone  ripTone
	floor float64
}

// steadyRise is how far a note's level stands over its pitch's steady level, the
// level a fifth of the recording's quarter seconds (at most ripSteadyReads) sit
// under, at the strongest of its first three partials, in dB: a tone that never
// stops, as a mains hum, rises at none, while a bass note a phone thins still
// rises at its second or third
func steadyRise(x []float64, n ripNote, hop, tuning float64, steady map[[2]int]ripSteady) float64 {
	at := int((float64(n.start)*hop + 0.03) * RipRate)
	if at+ripToneWin > len(x) {
		return math.Inf(1)
	}
	f0 := 440 * math.Pow(2, (float64(n.midi-69)+tuning/100)/12)
	rise := math.Inf(-1)
	for h := 1; h <= 3; h++ {
		p, ok := steady[[2]int{n.midi, h}]
		if !ok {
			p.tone = newRipTone(float64(h) * f0)
			var levels []float64
			for a := 0; a+ripToneWin <= len(x); a += max(RipRate/4, (len(x)-ripToneWin)/ripSteadyReads) {
				levels = append(levels, p.tone.level(x, a))
			}
			slices.Sort(levels)
			p.floor = levels[len(levels)/5]
			steady[[2]int{n.midi, h}] = p
		}
		rise = max(rise, p.tone.level(x, at)-p.floor)
	}
	return rise
}

// dynamics moves each note's velocity with the loudness of its passage against the
// recording's median, up to ripDynamics dB, as a model's heads see each frame's bands
// over its own level and hear a soft passage's notes as hard as a loud one's
func dynamics(x []float64, hop float64, lines ...[]ripNote) {
	energy := make([]float64, len(x)+1)
	for i, v := range x {
		energy[i+1] = energy[i] + v*v
	}
	level := func(n ripNote) float64 {
		at := int(float64(n.start) * hop * RipRate)
		lo, hi := max(at-RipRate/2, 0), min(at+RipRate/2, len(x))
		if hi <= lo {
			return math.Inf(-1)
		}
		return 10 * math.Log10((energy[hi]-energy[lo])/float64(hi-lo)+1e-12)
	}
	var all []float64
	for _, l := range lines {
		for _, n := range l {
			all = append(all, level(n))
		}
	}
	if len(all) == 0 {
		return
	}
	slices.Sort(all)
	mid := all[len(all)/2]
	for _, l := range lines {
		for i := range l {
			db := min(max(level(l[i])-mid, -ripDynamics), ripDynamics)
			l[i].vel = min(max(l[i].vel*math.Pow(10, db/20), 0.1), 1)
		}
	}
}

// settle gives a note both registers heard, where the bass's reach and the
// melody's rows overlap, to the line it continues: the one whose nearest other
// note in time is nearer in pitch, the bass on a tie. A reached note more than an
// octave from every other bass note is not the bass's at all. So a bass line that
// climbs keeps its notes, and a melody that dips keeps its own.
func settle(bass, melody []ripNote) (b, m []ripNote) {
	nearest := func(notes []ripNote, n ripNote) float64 { // semitones to the nearest other note within a second
		best := math.Inf(1)
		for _, o := range notes {
			if o.start == n.start && o.midi == n.midi {
				continue
			}
			if gap := max(o.start-n.end, n.start-o.end); gap < 200 { // frames, about a second
				best = math.Min(best, math.Abs(float64(o.midi-n.midi)))
			}
		}
		return best
	}
	bass = slices.DeleteFunc(slices.Clone(bass), func(n ripNote) bool {
		if n.midi < RipBassTop {
			return false
		}
		near := nearest(bass, n)
		return !math.IsInf(near, 1) && near > 12
	})
	dropB, dropM := map[int]bool{}, map[int]bool{}
	for i, n := range melody {
		for j, bn := range bass {
			if bn.midi != n.midi || 2*(min(bn.end, n.end)-max(bn.start, n.start)) <= min(n.end-n.start, bn.end-bn.start) {
				continue
			}
			if nearest(bass, bn) <= nearest(melody, n) {
				dropM[i] = true
			} else {
				dropB[j] = true
			}
		}
	}
	for i, n := range bass {
		if !dropB[i] {
			b = append(b, n)
		}
	}
	for i, n := range melody {
		if !dropM[i] {
			m = append(m, n)
		}
	}
	return b, m
}

// register is a register of the salience as a decoder reads it: its states,
// the pitches from lo then the unvoiced one, and the reference loudness its own
// rows' ninetieth-percentile peak sets. Rows it reaches into, the next register's
// on another scale, sound at reachShare of their strength, so a line takes one
// only where it is strong and continues.
type register struct {
	f          *RipFrames
	lo, states int
	reach      int // the first state in the next register's rows, states when none
	ref        float64
}

// reachShare is what a reached row's salience counts for against the register's own
const reachShare = 0.75

// ripRegisters is how many registers the decoders read
const ripRegisters = 4

// registers are the registers the decoders read of f, as register takes them:
// those a live rip carries a reference loudness for
func (f *RipFrames) registers() [ripRegisters][2]int {
	rg := f.Pitches()
	return [...][2]int{{rg.Min, RipBassReach}, {RipMelodyLow, rg.Max}, {rg.Min, RipBassTop}, {RipBassTop, rg.Max}}
}

// register is the register of the pitches lo to hi, its reference the one the
// frames carry for it, a live rip's over the recording heard, or else read
// over the frames
func (f *RipFrames) register(lo, hi int) (register, bool) {
	r := register{f: f, lo: lo, states: hi - lo, reach: registerReach(lo, hi)}
	if ref, ok := f.refs[[2]int{lo, hi}]; ok {
		r.ref = ref
		return r, r.ref > 0
	}
	peaks := make([]float64, f.frames())
	for t := range peaks {
		peaks[t] = r.peak(t)
	}
	slices.Sort(peaks)
	r.ref = peaks[len(peaks)*9/10]
	return r, r.ref > 0
}

// registerReach is how many of the rows of a register lo to hi are its own:
// those under RipBassTop when it crosses there
func registerReach(lo, hi int) int {
	if lo < RipBassTop && hi > RipBassTop {
		return RipBassTop - lo
	}
	return hi - lo
}

// peak is the register's loudest own row at frame t
func (r register) peak(t int) (v float64) {
	for s := range r.reach {
		v = max(v, r.sal(t, s))
	}
	return v
}

func (r register) sal(t, s int) float64 {
	return float64(r.f.Salience[r.f.cell(t, r.lo+s)])
}

// emit is a state's score at a frame: the salience against the reference, one
// at most, a reached row's at reachShare, or Voicing for the unvoiced state
func (r register) emit(t, s int, p RipParams) float64 {
	if s == r.states {
		return p.Voicing
	}
	if s >= r.reach {
		return reachShare * min(r.sal(t, s)/r.ref, 1)
	}
	return min(r.sal(t, s)/r.ref, 1)
}

// relax is one line's step of a decoder: out[s] is the best in[q] less the cost
// of moving from q to s, Jump a semitone between pitches, Switch between a
// pitch and the unvoiced state, nothing to stay unvoiced; arg[s] is the q. The
// moves between pitches are swept each way, so a step is linear in the states.
func (r register) relax(in, out []float64, arg []uint8, p RipParams) {
	n := r.states
	best, from := math.Inf(-1), 0
	for s := 0; s < n; s++ {
		if best -= p.Jump; in[s] > best {
			best, from = in[s], s
		}
		out[s], arg[s] = best, uint8(from)
	}
	best, from = math.Inf(-1), 0
	for s := n - 1; s >= 0; s-- {
		if best -= p.Jump; in[s] > best {
			best, from = in[s], s
		}
		if best > out[s] {
			out[s], arg[s] = best, uint8(from)
		}
	}
	top, at := in[n], n
	for s := 0; s < n; s++ {
		if v := in[n] - p.Switch; v > out[s] {
			out[s], arg[s] = v, uint8(n)
		}
		if v := in[s] - p.Switch; v > top {
			top, at = v, s
		}
	}
	out[n], arg[n] = top, uint8(at)
}

// path is one line through a register: a hidden path through the salience
// scored against the costs of moving and of starting or ending a note, cut
// into notes
func (f *RipFrames) path(lo, hi int, p RipParams) []ripNote {
	r, ok := f.register(lo, hi)
	if !ok {
		return nil
	}
	n := r.states + 1
	prev, cur := make([]float64, n), make([]float64, n)
	back := make([][]uint8, f.frames())
	for s := range prev {
		prev[s] = r.emit(0, s, p)
	}
	for t := 1; t < f.frames(); t++ {
		back[t] = make([]uint8, n)
		r.relax(prev, cur, back[t], p)
		for s := range cur {
			cur[s] += r.emit(t, s, p)
		}
		prev, cur = cur, prev
	}
	track := make([]int, f.frames())
	s := 0
	for q := range prev {
		if prev[q] > prev[s] {
			s = q
		}
	}
	for t := f.frames() - 1; t >= 0; t-- {
		track[t] = s
		if t > 0 {
			s = int(back[t][s])
		}
	}
	return r.cut(track, p)
}

// pair decodes a register as two lines, a hidden path over pairs of states, each
// line paying its own moves, starts and ends: no pair a unison, a semitone or a
// harmonic apart, and A paying Cross a frame to be the quieter, so A is the line
// the ear follows through a crossing or a rest. A long recording keeps scores at
// checkpoints and backpointers a block at a time, so it costs little memory.
func (f *RipFrames) pair(lo, hi int, p RipParams) (a, b []ripNote) {
	r, ok := f.register(lo, hi)
	if !ok {
		return nil, nil
	}
	S, T := r.states+1, f.frames()
	// apart says two states may sound together: the unvoiced state with any,
	// two pitches when neither a unison, a semitone nor a harmonic interval apart
	apart := make([]bool, S*S)
	for a := range S {
		for b := range S {
			switch max(a, b) - min(a, b) {
			case 0, 1, 11, 12, 13, 18, 19, 20, 23, 24, 25, 27, 28, 29, 30, 31, 32:
				apart[a*S+b] = a == r.states || b == r.states
			default:
				apart[a*S+b] = true
			}
		}
	}
	e := make([]float64, S) // a frame's emissions, one a state
	emit := func(t int) {
		for s := range S {
			e[s] = r.emit(t, s, p)
		}
	}
	score := func(a, b int) float64 {
		if !apart[a*S+b] {
			return math.Inf(-1)
		}
		if e[a] < e[b] {
			return e[a] + e[b] - p.Cross
		}
		return e[a] + e[b]
	}
	mid, col, out := make([]float64, S*S), make([]float64, S), make([]float64, S)
	argB, argA := make([]uint8, S*S), make([]uint8, S)
	// step scores a frame's pairs from the last frame's: along B for each A,
	// then along A for each B, a pair's move costing the two lines' moves
	step := func(t int, prev, cur []float64, back []uint16) {
		emit(t)
		for qa := range S {
			r.relax(prev[qa*S:qa*S+S], mid[qa*S:qa*S+S], argB[qa*S:qa*S+S], p)
		}
		for b := range S {
			for qa := range S {
				col[qa] = mid[qa*S+b]
			}
			r.relax(col, out, argA, p)
			for a := range S {
				cur[a*S+b] = out[a] + score(a, b)
				if back != nil {
					qa := int(argA[a])
					back[a*S+b] = uint16(qa*S + int(argB[qa*S+b]))
				}
			}
		}
	}
	const block = 256
	prev, cur := make([]float64, S*S), make([]float64, S*S)
	emit(0)
	for a := range S {
		for b := range S {
			prev[a*S+b] = score(a, b)
		}
	}
	ta, tb := make([]int, T), make([]int, T)
	walk := func(state int, t0, t int, backs [][]uint16) int {
		for u := t; u > t0; u-- {
			ta[u], tb[u] = state/S, state%S
			state = int(backs[u-t0-1][state])
		}
		return state
	}
	best := func() int {
		state := 0
		for s := range prev {
			if prev[s] > prev[state] {
				state = s
			}
		}
		return state
	}
	if T <= 16*block {
		backs := make([][]uint16, T)
		for t := 1; t < T; t++ {
			backs[t-1] = make([]uint16, S*S)
			step(t, prev, cur, backs[t-1])
			prev, cur = cur, prev
		}
		state := walk(best(), 0, T-1, backs)
		ta[0], tb[0] = state/S, state%S
		return r.cut(ta, p), r.cut(tb, p)
	}
	var marks [][]float64 // the scores every block frames
	for t := 1; t < T; t++ {
		if (t-1)%block == 0 {
			marks = append(marks, slices.Clone(prev))
		}
		step(t, prev, cur, nil)
		prev, cur = cur, prev
	}
	state := best()
	backs := make([][]uint16, block)
	for i := range backs {
		backs[i] = make([]uint16, S*S)
	}
	for t := T - 1; t >= 1; {
		t0 := (t - 1) / block * block
		copy(prev, marks[t0/block])
		for u := t0 + 1; u <= t; u++ {
			step(u, prev, cur, backs[u-t0-1])
			prev, cur = cur, prev
		}
		state = walk(state, t0, t, backs)
		t = t0
	}
	ta[0], tb[0] = state/S, state%S
	return r.cut(ta, p), r.cut(tb, p)
}

// cut reads a line's track, a state a frame, into notes: a run of one pitch is
// a note, two when it dips under Retrigger of its peak and rises again, and none
// when shorter than MinNote. A rise without such a dip is no new note, since
// strings that beat rise and fall within one; a repeat is Retrigger's to find.
func (r register) cut(track []int, p RipParams) []ripNote {
	var notes []ripNote
	minFrames := max(int(p.MinNote/r.f.Hop), 1)
	flush := func(n ripNote) {
		if n.end-n.start >= minFrames {
			notes = append(notes, r.note(n.start, n.end, n.midi-r.lo))
		}
	}
	open := ripNote{start: -1}
	var peak float64
	dipped := false
	for t, pitch := range track {
		if open.start >= 0 && pitch == open.midi-r.lo {
			v := r.sal(t, pitch)
			if v < peak*p.Retrigger {
				dipped = true
			} else if dipped && v > 0.7*peak {
				flush(ripNote{start: open.start, end: t, midi: open.midi})
				open, peak, dipped = ripNote{start: t, midi: open.midi}, 0, false
			}
			peak = max(peak, v)
			continue
		}
		if open.start >= 0 {
			flush(ripNote{start: open.start, end: t, midi: open.midi})
			open = ripNote{start: -1}
		}
		if pitch < r.states {
			open, peak, dipped = ripNote{start: t, midi: r.lo + pitch}, r.sal(t, pitch), false
		}
	}
	if open.start >= 0 {
		flush(ripNote{start: open.start, end: len(track), midi: open.midi})
	}
	return notes
}

// note is the register's note on row s over frames start to end: its strength
// the mean salience against the register's reference, a velocity from it, and
// the voice a front end heard there
func (r register) note(start, end, s int) ripNote {
	var sum float64
	for t := start; t < end; t++ {
		sum += r.sal(t, s)
	}
	n := ripNote{start: start, end: end, midi: r.lo + s, strength: sum / float64(end-start) / r.ref}
	n.vel = min(max(0.3, n.strength), 1)
	if v := r.f.Velocity; v != nil {
		if i := r.f.cell(start, r.lo+s); i >= 0 && i < len(v) {
			n.vel = min(max(float64(v[i]), 0.1), 1)
		}
	}
	n.voice = r.f.voiceOver(start, end)
	return n
}

// voiceOver is the mean of the voice genes a front end heard over frames a to b;
// nil without a voice head.
func (f *RipFrames) voiceOver(a, b int) []float64 {
	if f.Voice == nil {
		return nil
	}
	genes := make([]float64, VoiceGeneCount)
	for t := a; t < b; t++ {
		for i := range genes {
			genes[i] += float64(f.Voice[t*VoiceGeneCount+i])
		}
	}
	for i := range genes {
		genes[i] /= float64(max(b-a, 1))
	}
	return genes
}

// place quantizes a note onto the grid, on a line of its bar
func (g *ripGrid) place(r *Rip, n ripNote, part func(*RipBar) *[]Step) {
	if l, ok := g.step(r, n); ok {
		holdStep(part(&r.Bars[l.bar]), l.step)
	}
}

// step is a note's bar and its step there, the key's nearest degree with an
// accidental for the semitones left, its length in sixteenths; not ok where it
// starts on none
func (g *ripGrid) step(r *Rip, n ripNote) (ripLaid, bool) {
	bar, pos, ok := g.at(n.start)
	if !ok {
		return ripLaid{}, false
	}
	deg, oct, acc := PitchStep(r.Root, r.Scale, n.midi)
	dur := min(max(int(math.Round(float64(n.end-n.start)/g.stepFrames())), 1), MaxPatternLen)
	return ripLaid{bar, Step{Pos: pos, Vel: n.vel, Deg: deg, Oct: oct, Acc: acc, Dur: dur, Bend: n.bend, BendAt: n.bendAt}}, true
}

// holdStep lays a step on a line, which holds every pitch struck at a step, the
// louder kept of one pitch struck twice
func holdStep(line *[]Step, s Step) {
	if i := slices.IndexFunc(*line, func(e Step) bool { return e.Pos == s.Pos && e.Deg == s.Deg && e.Oct == s.Oct && e.Acc == s.Acc }); i >= 0 {
		if (*line)[i].Vel < s.Vel {
			(*line)[i] = s
		}
		return
	}
	*line = append(*line, s)
	slices.SortFunc(*line, func(a, b Step) int { return a.Pos - b.Pos })
}

// RipEvent is one step of patterns played as they would sound: a drum's hit, or
// a note's pitch, length, instrument and glide (Step.Bend). At and For are the
// sample it sounds on and the samples it is held, as RenderBars plays them, and
// Slot and Track the slot and the pattern's track that play it.
type RipEvent struct {
	Bar, Step, Dur int
	Instr          InstrumentType
	MIDI           int // 0 for a drum
	Vel            float64
	Bend, BendAt   float64
	At, For        int
	Slot, Track    int
}

// ExpectedEvents is what a timeline played by RenderBars under heads and the
// harmony given would sound, step by step, a pattern shorter than a bar as often
// as it plays, chance steps left out since they may not, each at the sample its
// beat's tempo and its late put it on: the truth a rendered loop is labeled
// with. A humanized track's lag is drawn as it plays, and left out.
func ExpectedEvents(timeline [][MusicSlots]PatternID, heads []BarHead, root int, scale ScaleID, prog []int) []RipEvent {
	heads = heads[:min(len(heads), len(timeline))]
	h := newHarmony()
	h.set(root, scale, prog)
	starts := stepStarts(heads)
	var out []RipEvent
	first, from := 0, 0 // the bar's first step, and the bar its meter began on, where the patterns count from
	for bar, head := range heads {
		m := head.Meter
		if bar > 0 {
			h.advanceBar()
			if m != heads[bar-1].Meter {
				from = bar
			}
		}
		for slot, id := range timeline[bar] {
			p := GetPattern(id)
			if p == nil || p.Steps <= 0 {
				continue
			}
			for ti, tr := range p.Tracks {
				for _, ev := range tr.Events {
					if ev.Prob > 0 && ev.Prob < 1 || ev.Vel <= 0 {
						continue
					}
					for step := ((ev.Pos-(bar-from)*m.Steps())%p.Steps + p.Steps) % p.Steps; step < m.Steps(); step += p.Steps {
						sps := SamplesPerStep(head.Tempo(step / m.Beat()))
						e := RipEvent{Bar: bar, Step: step, Dur: max(ev.Dur, 1), Instr: tr.Instr, Vel: ev.Vel, Slot: slot, Track: ti}
						e.At = starts[first+step] + LateSamples(ev.Late, sps)
						e.For = e.Dur * sps
						if !tr.Instr.IsDrum() {
							e.MIDI = h.resolve(ev.Deg, ev.Oct, ev.Acc, tr.FollowChord)
							e.Bend, e.BendAt = ev.Bend, ev.BendAt
						}
						out = append(out, e)
					}
				}
			}
		}
		first += m.Steps()
	}
	return out
}

// ExpectedRip is the rip a perfect listener would make of patterns placed in the
// slots and played for bars bars of meter m at bpm under the harmony given, as
// ExpectedRipBars makes it of RenderMusic's output: what CompareRips grades a
// rip of that output against.
func ExpectedRip(slots [MusicSlots]PatternID, bpm int, m Meter, bars, root int, scale ScaleID, prog []int) *Rip {
	timeline, heads := steady(slots, bpm, m, bars)
	return ExpectedRipBars(timeline, heads, root, scale, prog)
}

// steady is the timeline and heads RenderMusic plays: the slots for bars bars
// of meter m at bpm
func steady(slots [MusicSlots]PatternID, bpm int, m Meter, bars int) ([][MusicSlots]PatternID, []BarHead) {
	timeline, heads := make([][MusicSlots]PatternID, max(bars, 0)), make([]BarHead, max(bars, 0))
	for i := range timeline {
		timeline[i], heads[i] = slots, BarHead{Meter: m, BPM: bpm}
	}
	return timeline, heads
}

// ExpectedRipBars is the rip a perfect listener would make of a timeline
// RenderBars plays under heads: each bar's drum hits by instrument and its tonal
// notes by pitch, a note under E3 a bass note, each at the step sounding nearest
// its onset, so a late note lies where it is heard and one heard past the last
// step is left out. A rip has one tempo and meter, the first bar's.
func ExpectedRipBars(timeline [][MusicSlots]PatternID, heads []BarHead, root int, scale ScaleID, prog []int) *Rip {
	heads = heads[:min(len(heads), len(timeline))]
	r := &Rip{Root: root, Scale: scale, Bars: make([]RipBar, len(heads)), Lines: []RipLine{{Name: "melody"}}}
	if len(heads) == 0 {
		return r
	}
	for b := range r.Bars {
		r.Bars[b].Lines = make([][]Step, 1)
	}
	r.BPM, r.Meter = heads[0].BPM, heads[0].Meter
	type place struct{ at, bar, step int }
	starts, grid := stepStarts(heads), []place{}
	for bar, h := range heads {
		for step := range h.Meter.Steps() {
			grid = append(grid, place{starts[len(grid)], bar, step})
		}
	}
	grid = append(grid, place{starts[len(starts)-1], -1, 0}) // the end, where nothing is laid
	for _, e := range ExpectedEvents(timeline, heads, root, scale, prog) {
		i, _ := slices.BinarySearchFunc(grid, e.At, func(p place, at int) int { return cmp.Compare(p.at, at) })
		if i == len(grid) || i > 0 && e.At-grid[i-1].at < grid[i].at-e.At {
			i--
		}
		if grid[i].bar < 0 {
			continue
		}
		b, pos := &r.Bars[grid[i].bar], grid[i].step
		if e.Instr.IsDrum() {
			if e.Instr < InstrClap {
				b.Drums[e.Instr] = append(b.Drums[e.Instr], Step{Pos: pos, Vel: e.Vel})
			}
			continue
		}
		deg, oct, acc := PitchStep(root, scale, e.MIDI)
		s := Step{Pos: pos, Vel: e.Vel, Deg: deg, Oct: oct, Acc: acc, Dur: e.Dur}
		if e.MIDI < RipBassTop {
			b.Bass = append(b.Bass, s)
		} else {
			b.Lines[0] = append(b.Lines[0], s)
		}
	}
	return r
}

// RipScore grades a rip against what was played, each part in [0, 1]: the tempo
// within two BPM, the bars found, and the drums, melody and bass as the harmonic
// mean of recall and precision of their steps, a note's pitch included. Total
// weighs the drums and the melody double.
type RipScore struct {
	Tempo, Bars, Drums, Melody, Bass, Total float64
}

// CompareRips grades got against want, the bars aligned by got's downbeat, so a
// rip that missed the first bar is graded on the rest, and one that opened a
// pickup bar before the recording on the bars after it. Steps count from each
// rip's first bar in its own meter, so a rip in another meter is graded on its
// notes where they sound and on Bars by the bar lines it shares.
func CompareRips(got, want *Rip) RipScore {
	var s RipScore
	if d := got.BPM - want.BPM; d >= -2 && d <= 2 {
		s.Tempo = 1
	}
	gs, ws := got.Meter.Steps(), want.Meter.Steps()
	offset := 0 // got's first bar line, in steps from want's
	if got.BPM > 0 {
		offset = gs * int(math.Round(got.Downbeat/(float64(gs)*60/StepsPerBeat/float64(got.BPM))))
	}
	lo, hi := max(offset, 0), min(offset+len(got.Bars)*gs, len(want.Bars)*ws)
	if len(want.Bars) > 0 {
		shared := 0
		for line := (lo + ws - 1) / ws * ws; line < hi; line += ws {
			if (line-offset)%gs == 0 {
				shared++
			}
		}
		s.Bars = float64(shared) / float64(len(want.Bars))
	}
	key := func(r *Rip, at int, st Step, pitched bool) int {
		if !pitched {
			return at
		}
		return at<<8 | StepPitch(r.Root, r.Scale, st.Deg, st.Oct, st.Acc)
	}
	keys := func(r *Rip, first, bar int, pick func(*RipBar) []Step, pitched bool) map[int]bool {
		out := map[int]bool{}
		for i := range r.Bars {
			for _, st := range pick(&r.Bars[i]) {
				if at := first + i*bar + st.Pos; at >= lo && at < hi {
					out[key(r, at, st, pitched)] = true
				}
			}
		}
		return out
	}
	f := func(pick func(*RipBar) []Step, pitched bool) float64 {
		var tp, fp, fn int
		have, wantKeys := keys(got, offset, gs, pick, pitched), keys(want, 0, ws, pick, pitched)
		for k := range wantKeys {
			if have[k] {
				tp++
			} else {
				fn++
			}
		}
		for k := range have {
			if !wantKeys[k] {
				fp++
			}
		}
		if tp+fp+fn == 0 {
			return 1 // nothing played, nothing heard
		}
		return 2 * float64(tp) / float64(2*tp+fp+fn)
	}
	var drums float64
	for d := range InstrClap {
		drums += f(func(b *RipBar) []Step { return b.Drums[d] }, false)
	}
	s.Drums = drums / float64(InstrClap)
	s.Melody = f(func(b *RipBar) []Step { return slices.Concat(b.Lines...) }, true)
	s.Bass = f(func(b *RipBar) []Step { return b.Bass }, true)
	s.Total = (s.Tempo + s.Bars + 2*s.Drums + 2*s.Melody + s.Bass) / 7
	return s
}
