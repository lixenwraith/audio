// Package bank is the engine's instruments: the drum kit and the tonal voices
// its sequencer's instruments play, embedded. An embedder registers them after
// sound effects of its own, with patterns of its own, or ignores them and
// hands the engine its own. Each call parses afresh, so no two callers share a
// definition.
package bank

import (
	"embed"

	"github.com/lixenwraith/audio"
)

//go:embed drums.toml voices.toml
var files embed.FS

// Sounds parses the instruments: the kit's sounds and the tonal voices.
func Sounds() (*audio.SoundSpecFile, error) {
	return audio.LoadSoundsFS(files, "drums.toml", "voices.toml")
}
