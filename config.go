package audio

import (
	"io"
	"io/fs"
	"time"
)

// DefaultSfxLevel is the level a sound plays at as sfx when SfxLevels names
// none; the embedder's mix lives in SfxLevels and SoundShapes, not here
const DefaultSfxLevel = 0.7

// AudioConfig holds engine configuration; the sample rate is the constant
// AudioSampleRate.
type AudioConfig struct {
	Enabled bool
	// SfxVolume scales every sound effect, 0..1; music plays at its own level
	SfxVolume float64
	// Keyed by sound name, as SoundIDs are assigned at Start: the level a sound
	// plays at as sfx, and the shaping it renders under, sfx or drum.
	SfxLevels    map[string]float64
	SoundShapes  map[string]SoundShape
	ForceBackend string
	// Sink is the host's speakers: a writer that takes the stream in place of any
	// backend found by name, never closed by the engine: the speakers outlive a run.
	Sink io.WriteCloser
	// BaseSounds, BaseVoices and BasePatterns are the banks registered at Start.
	// The package ships no specs, voices or authored patterns of its own: the
	// embedder owns them, and the sounds document and PatternTOML override them by
	// name. A tonal instrument no voice defines plays a plain sine.
	BaseSounds   []*SoundDef
	BaseVoices   []*VoiceDef
	BasePatterns []*Pattern // their roles, groups and tiers are the drawn arrangement
	// SoundFS and SoundFile name the sounds document, read at Start with its
	// includes resolved inside SoundFS; a nil SoundFS reads none
	SoundFS     fs.FS
	SoundFile   string
	PatternTOML []byte // raw music.toml
	// Buffer is the mixer period; zero is AudioBufferDuration.
	Buffer time.Duration
	// Renders is the keep Start takes the sounds' takes from and leaves them in,
	// so a process's later engine starts on an earlier one's; nil renders each.
	Renders *Renders
	// RenderBehind returns Start before the sounds render: they play once in
	// (Ready), a sound played sooner is silent and music started sooner waits.
	RenderBehind bool
}

// bufferFrames is how many frames one mixer period of d renders.
func bufferFrames(d time.Duration) int {
	return int(int64(AudioSampleRate) * int64(d) / int64(time.Second))
}

// DefaultAudioConfig returns a neutral configuration
func DefaultAudioConfig() *AudioConfig {
	return &AudioConfig{Enabled: false, SfxVolume: 0.5}
}
