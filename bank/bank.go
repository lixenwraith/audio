// Package bank is the engine's instruments: the drum kit and the tonal voices
// its sequencer's instruments play, embedded. An embedder registers them after
// sound effects of its own, with patterns of its own, or ignores them and
// hands the engine its own. Each call parses afresh, so no two callers share a
// definition.
package bank

import (
	"embed"
	"fmt"
	"slices"

	"github.com/lixenwraith/audio"
)

//go:embed drums.toml voices.toml
var files embed.FS

// Cymbals are the kit's long sounds, over half of what the kit takes to render at
// a start. An embedder that plays none, or must start fast, leaves them out:
// Sounds(Cymbals()...).
func Cymbals() []string { return []string{"crash", "ride", "ridebell"} }

// Sounds parses the instruments: the kit's sounds and the tonal voices, but the
// drums named, which are then neither rendered nor heard: a pattern's or a song's
// hit on one is silent. A name the kit has no drum of is an error.
func Sounds(without ...string) (*audio.SoundSpecFile, error) {
	f, err := audio.LoadSoundsFS(files, "drums.toml", "voices.toml")
	if err != nil {
		return nil, err
	}
	for _, name := range without {
		i := slices.IndexFunc(f.Sound, func(d *audio.SoundDef) bool { return d.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("the bank has no drum %q to leave out", name)
		}
		f.Sound = slices.Delete(f.Sound, i, i+1)
	}
	return f, nil
}
