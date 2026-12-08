package audio

import (
	"io"
)

// cmdOp discriminates audioCmd variants
type cmdOp uint8

const (
	cmdPlay cmdOp = iota
	cmdBPM
	cmdMeter
	cmdSwing
	cmdTuning
	cmdMusicVol
	cmdPattern
	cmdMask
	cmdSlotMute
	cmdHarmony
	cmdNote
	cmdMusicStart
	cmdMusicStop
	cmdMusicReset
	cmdSwapOutput
	cmdSeed
	cmdIntensity
	cmdReloadSound   // swap a rendered variant set; grows per-ID tables
	cmdReloadPattern // re-resolve slots pointing at a replaced pattern
	cmdReloadVoice   // install a voice; grows the kit's table for a new instrument
	cmdPlayBuffer    // audition a caller-rendered buffer, unregistered
	cmdStopBuffers   // end every buffer cmdPlayBuffer started
	cmdAutoFill
	cmdMusicTap // w receives the music bus alone, as it plays; nil detaches
	cmdKit      // bind each drum to a sound and its takes
	cmdBinaural // the bed's carrier, beat and level, each glided to
	cmdDrone    // a slot's sound, level and placement; no sound lets it go
)

// audioCmd is the unified control/play message consumed by the mixer goroutine
// Single channel preserves ordering between playback and control commands
type audioCmd struct {
	op      cmdOp
	sound   SoundID
	pattern PatternID
	instr   InstrumentType
	tier    Intensity // arrangement tier
	slot    int8      // sequencer slot | drone slot
	f1      float64   // play volume | swing | music volume | note velocity | drone level
	place   placing   // cmdPlay, cmdDrone: where the sound sounds
	i1      int       // bpm | crossfade | midi note | harmony root | meter's beats
	i2      int       // duration samples | scale | mask value | meter's note
	ints    []int     // harmony progression
	seed    int64     // sequencer rng seed (explicit width, no int-size assumption)
	b       bool      // quantize | auto-fill on
	reveal  bool      // per-bar track build-up on the incoming pattern
	w       io.Writer
	bufs    []floatBuffer // cmdReloadSound: rendered variant set, mixer-owned on receipt
	takes   drumTakes     // cmdReloadSound: the velocity layers a drum plays, mixer-owned on receipt
	buf     floatBuffer   // cmdPlayBuffer: single take, mixer-owned on receipt
	voice   *VoiceDef     // cmdReloadVoice: the registered entry, read-only once sent
	drums   *kitDrums     // cmdKit: mixer-owned on receipt
	bed     Binaural      // cmdBinaural
}
