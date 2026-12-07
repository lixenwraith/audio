package audio

import (
	"crypto/sha256"
	"encoding/json"
	"sync"
)

// soundCache stores pre-rendered unity-gain variant sets, indexed by SoundID.
// Sized at Start from the frozen registry. Immutable afterward except through
// replace, which arrives as cmdReloadSound and runs on the mix goroutine — so
// the goroutine that reads store is the only one that writes it.
type soundCache struct {
	store [][]floatBuffer
}

func newSoundCache() *soundCache { return &soundCache{} }

// variants returns the pre-rendered set; nil for unknown IDs, which is the
// degrade-to-silence path.
func (c *soundCache) variants(id SoundID) []floatBuffer {
	if id <= 0 || int(id) >= len(c.store) {
		return nil
	}
	return c.store[id]
}

func (c *soundCache) count() int { return len(c.store) }

// replace swaps one sound's variant set, growing to cover a SoundID assigned
// after Start. Mix-goroutine confined. The grow allocates; that is a control
// -path cost paid once per newly defined sound, never per sample.
func (c *soundCache) replace(id SoundID, bufs []floatBuffer) {
	if id <= 0 {
		return
	}
	for int(id) >= len(c.store) {
		c.store = append(c.store, nil)
	}
	c.store[id] = bufs
}

// Renders keeps the takes rendered through it, for a process's engines and its
// Prepare: a take kept is taken rather than rendered again. Its renders run one at
// a time, each once the one begun before it is done, so two never share the
// processors. A take is never written once kept, and the keep holds every one
// rendered through it. The zero Renders is empty.
type Renders struct {
	mu    sync.Mutex
	takes map[takeKey]*keptTake
	last  *Rendering // the render begun last, which the next waits for
}

// takeKey is what a take's samples follow: the definition as rendered, the
// variance it is struck at and the variant its noise is drawn for
type takeKey struct {
	def digest
	v   variance
	i   int
}

// digest is a definition as rendered, by its encoding: an engine's own copy of
// a definition finds the takes another's rendered
type digest = [sha256.Size]byte

func defDigest(d *SoundDef) (digest, bool) {
	b, err := json.Marshal(d)
	if err != nil {
		return digest{}, false
	}
	return sha256.Sum256(b), true
}

// keptTake is a take rendered or rendering; done is closed once buf holds it
type keptTake struct {
	done chan struct{}
	buf  floatBuffer
}

// claim returns the take's entry, and whether rendering it is the caller's
func (k *Renders) claim(key takeKey) (*keptTake, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if e, ok := k.takes[key]; ok {
		return e, false
	}
	if k.takes == nil {
		k.takes = make(map[takeKey]*keptTake)
	}
	e := &keptTake{done: make(chan struct{})}
	k.takes[key] = e
	return e, true
}

// queue makes g the keep's last render and returns the one before it; a nil keep
// queues nothing
func (k *Renders) queue(g *Rendering) *Rendering {
	if k == nil {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	prev := k.last
	k.last = g
	return prev
}

// Prepare begins rendering into the keep what an engine started on cfg renders,
// and returns at once: cfg's sounds and its sound document's under its shapes,
// each drum's layers among them, read as they render, so no engine may rewrite
// them meanwhile. An engine on the keep renders once Prepare's render is done,
// taking what it kept; a sound registered by other means, or a kit set on it, it
// renders itself.
func (k *Renders) Prepare(cfg *AudioConfig) *Rendering {
	defs, ids := []*SoundDef{nil}, map[string]SoundID{}
	add := func(d *SoundDef) {
		if ValidateSound(d) != nil {
			return // the engine refuses it, and says why
		}
		if id, ok := ids[d.Name]; ok {
			defs[id] = d
			return
		}
		ids[d.Name] = SoundID(len(defs))
		defs = append(defs, d)
	}
	for _, d := range cfg.BaseSounds {
		add(d)
	}
	if cfg.SoundFS != nil {
		if bank, _ := LoadSoundsFS(cfg.SoundFS, cfg.SoundFile); bank != nil {
			for _, d := range bank.Sound {
				add(d)
			}
		}
	}
	var names [DrumCount]string
	copy(names[:], drumSoundNames[:])
	p := planSounds(defs, func(name string) SoundID { return ids[name] }, cfg.SoundShapes, names)
	return p.r.behind(k)
}
