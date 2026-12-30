// Package audio is a pure-Go synthesis, sound effect and music engine streaming
// 16-bit stereo PCM to a player process, a device or a writer. Audio is all it
// plays: sfx, sound effects played on a trigger, and music, the patterns its
// sequencer plays. A sound is the synthesized one-shot both draw on: an sfx plays
// one, as does each drum of the music's kit.
package audio

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// maxPreStartCmds bounds the pre-Start buffer; the mixer queue is 256
const maxPreStartCmds = 64

// mixerStopPeriods bounds Stop's wait for the mix goroutine, in mixer periods.
// Bounded rather than indefinite because a wedged backend must not hang shutdown
// and leave the terminal in raw mode; on timeout Stop proceeds and leaks it.
const mixerStopPeriods = 5

// Play rejection reasons, index-aligned with RejectNames. Exported so the
// embedder can publish them without mirroring the enum.
const (
	RejNotRunning = iota
	RejSilent
	RejPaused
	RejMuted
	RejBadID
	RejQueueFull
	RejectCount
)

var rejectNames = [RejectCount]string{
	RejNotRunning: "not_running",
	RejSilent:     "silent",
	RejPaused:     "paused",
	RejMuted:      "muted",
	RejBadID:      "bad_id",
	RejQueueFull:  "queue_full",
}

// RejectNames returns the reason labels, index-aligned with Rejections.
func RejectNames() [RejectCount]string { return rejectNames }

// AudioEngine manages audio via pipe to system tools
// Control flows through one command channel into the mixer goroutine;
// sequencer, tracks, and voices are mixer-confined and lock-free
type AudioEngine struct {
	config *AudioConfig
	buffer time.Duration // resolved mixer period
	cache  *soundCache
	mixer  *Mixer
	deck   *Deck

	// levels is the per-SoundID sfx level, resolved once from the
	// name-keyed config at Start. Guarded by mu with config; read on Play.
	levels []float64
	// specErr retains non-fatal problems in the embedder's sound TOML.
	// Written on the wiring goroutine before the mixer exists; read-only after.
	specErr error
	// Commands issued before Start builds the mixer, replayed in order
	// at mixer creation. Both ends run on the wiring goroutine, which
	// happens-before the scheduler goroutine that sends afterward
	preStart []audioCmd

	// Backend lifecycle; beMu because failover runs concurrently with Stop
	beMu       sync.Mutex
	candidates []*BackendConfig // untried, priority order
	backend    *BackendConfig
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	// sink is the closer for non-process backends (OSS device, wav file);
	// nil for process backends and for the null sink.
	sink     io.Closer
	procExit chan struct{} // closed on active backend exit; nil for OSS

	stderrTail *tailBuffer
	musicWAV   *wavSink // RecordMusic's file, closed by Stop

	kitMu   sync.Mutex
	offline [InstrumentCount][2]offlineDrum // the drums RenderLines last played, the latest first, by kitMu
	drums   [DrumCount]string               // the sound each drum plays, SetKit's; "" its own, by kitMu

	running    atomic.Bool
	paused     atomic.Bool
	sfxMuted   atomic.Bool
	musicMuted atomic.Bool
	silentMode atomic.Bool
	tuning     atomic.Uint64 // float64 bits of the cents every tonal note sounds off A440
	slotMuted  [MusicSlots]atomic.Bool

	// rejected counts Play rejections by reason. The pre-mixer gates leave no
	// trace in played/dropped, so without it a zeroed SoundID table would go
	// unnoticed.
	rejected [RejectCount]atomic.Uint64

	// rendering is the start's render behind Start, nil for one Start ran itself;
	// ready is closed once the start's sounds play (Ready)
	rendering atomic.Pointer[Rendering]
	ready     chan struct{}
	readyOnce sync.Once

	stopChan chan struct{}
	stopOnce sync.Once
	mu       sync.RWMutex // config
	wg       sync.WaitGroup
}

// NewAudioEngine creates an audio engine
func NewAudioEngine(cfg ...*AudioConfig) (*AudioEngine, error) {
	config := DefaultAudioConfig()
	if len(cfg) > 0 && cfg[0] != nil {
		config = cfg[0]
	}
	buffer := config.Buffer
	if buffer == 0 {
		buffer = AudioBufferDuration
	}
	if buffer < AudioBufferMin || buffer > AudioBufferMax || buffer%AudioBufferStep != 0 {
		return nil, fmt.Errorf("buffer %v: want a multiple of %v from %v to %v",
			buffer, AudioBufferStep, AudioBufferMin, AudioBufferMax)
	}
	ae := &AudioEngine{
		config:     config,
		buffer:     buffer,
		cache:      newSoundCache(),
		deck:       newDeck(),
		stderrTail: &tailBuffer{},
		ready:      make(chan struct{}),
		stopChan:   make(chan struct{}),
	}
	ae.sfxMuted.Store(!config.Enabled)
	ae.musicMuted.Store(!config.Enabled)
	return ae, nil
}

// Start probes backends in priority order and launches the mixer
// Returns an error when no backend survives; the engine still enters silent
// mode so the already-published AudioPlayer stays valid
func (ae *AudioEngine) Start() error {
	if !ae.running.CompareAndSwap(false, true) {
		return fmt.Errorf("audio engine already running")
	}

	// Registration, then the render, before the mixer goroutine exists or, behind
	// Start, beside it. A bad user spec degrades to the base bank, not to silence.
	for _, d := range ae.config.BaseSounds {
		if _, err := RegisterSound(d); err != nil {
			return ae.failStart(fmt.Errorf("base sounds: %w", err))
		}
	}
	for _, d := range ae.config.BaseVoices {
		if _, err := RegisterVoice(d); err != nil {
			return ae.failStart(fmt.Errorf("base voices: %w", err))
		}
	}
	if ae.config.SoundFS != nil {
		bank, err := LoadSoundsFS(ae.config.SoundFS, ae.config.SoundFile)
		ae.specErr = err
		if bank != nil {
			for _, d := range bank.Sound {
				if _, rerr := RegisterSound(d); rerr != nil {
					ae.specErr = errors.Join(ae.specErr, rerr)
				}
			}
			for _, d := range bank.Voice {
				if _, rerr := RegisterVoice(d); rerr != nil {
					ae.specErr = errors.Join(ae.specErr, rerr)
				}
			}
		}
	}
	freezeSounds()

	ae.resolveLevels()
	registerMelodyGen()
	for _, p := range ae.config.BasePatterns {
		if RegisterPattern(p) == PatternSilence {
			return ae.failStart(fmt.Errorf("base patterns: %w", ValidatePattern(p)))
		}
	}
	if len(ae.config.PatternTOML) > 0 {
		pats, err := LoadPatternsTOML(ae.config.PatternTOML)
		ae.specErr = errors.Join(ae.specErr, err)
		for _, p := range pats {
			RegisterPattern(p) // ID zero -> name-keyed override, dynamic otherwise
		}
	}
	arr := buildArrangement()

	var kit *kit
	var sounds *startSounds
	behind := ae.config.RenderBehind
	if behind {
		sounds = planStart(ae.config.SoundShapes, ae.drumNames())
		kit = sounds.empty(ae.cache)
		ae.rendering.Store(sounds.r.behind(ae.config.Renders))
	} else {
		kit = buildKit(ae.cache, ae.config.SoundShapes, ae.drumNames(), ae.config.Renders)
	}

	cands := []*BackendConfig{{Type: BackendSink, Name: BackendNameHost}}
	if ae.config.Sink == nil {
		var err error
		if cands, err = DetectBackends(ae.config.ForceBackend); err != nil {
			return ae.goSilent(err)
		}
	}

	ae.beMu.Lock()
	ae.candidates = cands
	w, err := ae.nextBackendLocked()
	ae.beMu.Unlock()
	if err != nil {
		return ae.goSilent(err)
	}

	ae.mixer = NewMixer(w, ae.cache, kit, ae.buffer)
	ae.mixer.sequencer.arr, ae.mixer.deck = arr, ae.deck // before the mix goroutine exists
	ae.mixer.awaiting = behind
	ae.mixer.SetMusicMuted(ae.musicMuted.Load())
	ae.mixer.SetSfxMuted(ae.sfxMuted.Load())
	ae.mixer.SetSfxVolume(ae.SfxVolume())
	ae.mixer.SetPaused(ae.paused.Load())
	for _, c := range ae.preStart {
		ae.mixer.Send(c)
	}
	ae.preStart = nil
	ae.mixer.Start()

	ae.wg.Add(1)
	go ae.supervise()
	if behind {
		ae.wg.Add(1)
		go ae.handOver(ae.rendering.Load(), sounds)
	} else {
		ae.readyOnce.Do(func() { close(ae.ready) })
	}
	return nil
}

// failStart ends a Start that registered what it cannot run
func (ae *AudioEngine) failStart(err error) error {
	ae.running.Store(false)
	ae.readyOnce.Do(func() { close(ae.ready) })
	return err
}

// goSilent latches silent mode: no mixer takes a sound in, so none renders on
func (ae *AudioEngine) goSilent(err error) error {
	ae.silentMode.Store(true)
	if g := ae.rendering.Load(); g != nil {
		g.halt()
	}
	ae.readyOnce.Do(func() { close(ae.ready) })
	return err
}

// handOver gives the mixer the sounds rendered behind Start, for its next pass
func (ae *AudioEngine) handOver(g *Rendering, sounds *startSounds) {
	defer ae.wg.Done()
	<-g.fin
	if g.halted() {
		return
	}
	sounds.in = func() { ae.readyOnce.Do(func() { close(ae.ready) }) }
	ae.mixer.pending.Store(sounds)
}

// Ready is closed once the start's sounds play: as a Start that renders them
// returns, or once the mixer has taken in those rendered behind one. A failed,
// silent or stopped engine closes it too.
func (ae *AudioEngine) Ready() <-chan struct{} { return ae.ready }

// Rendered is the share of the start's sounds rendered, from 0 to 1: the whole
// once a Start that rendered them itself returns
func (ae *AudioEngine) Rendered() float64 {
	if g := ae.rendering.Load(); g != nil {
		return g.Rendered()
	}
	select {
	case <-ae.ready:
		return 1
	default:
		return 0
	}
}

// nextBackendLocked advances through remaining candidates until one survives
// its probe; caller holds beMu
func (ae *AudioEngine) nextBackendLocked() (io.Writer, error) {
	var errs []string
	for len(ae.candidates) > 0 {
		c := ae.candidates[0]
		ae.candidates = ae.candidates[1:]
		w, err := ae.attach(c)
		if err == nil {
			ae.backend = c
			return w, nil
		}
		errs = append(errs, c.Name+": "+err.Error())
	}
	return nil, fmt.Errorf("%w: %s", ErrNoAudioBackend, strings.Join(errs, "; "))
}

// attach spawns and probes a single backend
// The probe pre-rolls one silent buffer and confirms process survival,
// catching bad args, dead daemons, and broken pipes at selection time
// Limitation: a process that accepts data but routes nowhere passes
func (ae *AudioEngine) attach(c *BackendConfig) (io.Writer, error) {
	switch c.Type {
	case BackendNull:
		ae.sink, ae.procExit = nil, nil
		return io.Discard, nil
	case BackendSink:
		// The host's speakers outlive the run: a scenario change plays on through
		// them, so the engine never closes what it did not open
		ae.sink, ae.procExit = nil, nil
		return ae.config.Sink, nil
	case BackendWAV:
		s, err := newWAVSink(c.Path)
		if err != nil {
			return nil, err
		}
		ae.sink, ae.procExit = s, nil
		return s, nil
	case BackendOSS:
		f, err := os.OpenFile(c.Path, os.O_WRONLY, 0)
		if err != nil {
			return nil, err
		}
		ae.sink, ae.procExit = f, nil
		return f, nil
	}

	cmd := exec.Command(c.Path, c.Args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = ae.stderrTail // bounded tail, off the raw-mode terminal; a probe exit quotes its last line
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return nil, err
	}

	exit := make(chan struct{})
	ae.wg.Add(1)
	go func() {
		defer ae.wg.Done()
		cmd.Wait()
		close(exit)
	}()

	silence := make([]byte, bufferFrames(ae.buffer)*AudioBytesPerFrame)
	if _, err := stdin.Write(silence); err != nil {
		cmd.Process.Kill()
		<-exit
		return nil, fmt.Errorf("probe write: %w", err)
	}
	select {
	case <-exit:
		return nil, fmt.Errorf("exited during probe: %s", ae.stderrTail.LastLine())
	case <-time.After(AudioProbeWindow):
	}

	ae.cmd, ae.stdin, ae.procExit = cmd, stdin, exit
	return stdin, nil
}

// supervise reacts to backend death or mixer write failure with failover
func (ae *AudioEngine) supervise() {
	defer ae.wg.Done()
	for {
		ae.beMu.Lock()
		exit := ae.procExit
		ae.beMu.Unlock()

		select {
		case <-ae.stopChan:
			return
		case <-exit: // nil for OSS: blocks; mixer errors still covered
		case <-ae.mixer.Errors():
		}
		if !ae.failover() {
			return
		}
	}
}

// failover kills the dead backend and attaches the next candidate, and reports
// whether the engine still runs: one Stop reached first attaches nothing, which
// nothing would end and Stop would wait on. Exhausted candidates latch silent
// mode; mixer keeps state, skips writes
func (ae *AudioEngine) failover() bool {
	ae.beMu.Lock()
	defer ae.beMu.Unlock()
	if !ae.running.Load() {
		return false
	}

	if ae.cmd != nil && ae.cmd.Process != nil {
		ae.cmd.Process.Kill()
	}
	if ae.stdin != nil {
		ae.stdin.Close()
	}
	if ae.sink != nil {
		ae.sink.Close()
	}
	ae.cmd, ae.stdin, ae.sink, ae.procExit, ae.backend = nil, nil, nil, nil, nil

	w, err := ae.nextBackendLocked()
	if err != nil {
		ae.silentMode.Store(true)
		return true
	}
	ae.mixer.SwapOutput(w)
	return true
}

// Stop terminates the engine. On return the mix goroutine has finished (see
// Stopped), so the caller may inspect mixer-confined state or call
// ResetRegistries.
func (ae *AudioEngine) Stop() {
	if !ae.running.CompareAndSwap(true, false) {
		return
	}
	ae.stopOnce.Do(func() { close(ae.stopChan) })
	g := ae.rendering.Load()
	if g != nil {
		g.halt()
	}

	if ae.mixer != nil {
		ae.mixer.Stop()
	}

	// Tear the backend down before waiting, not after: the mix goroutine can be
	// blocked in Write on a pipe whose reader is gone, and closing the pipe is
	// what unblocks it. Waiting first deadlocks. The sink closes here too and
	// therefore may precede the final Write — wavSink handles that itself.
	ae.beMu.Lock()
	if ae.stdin != nil {
		ae.stdin.Close()
	}
	if ae.sink != nil {
		ae.sink.Close()
	}
	if ae.musicWAV != nil {
		ae.musicWAV.Close()
	}
	if ae.cmd != nil && ae.cmd.Process != nil {
		ae.cmd.Process.Kill()
	}
	ae.beMu.Unlock()

	if ae.mixer != nil {
		ae.mixer.Wait(mixerStopPeriods * ae.buffer)
	}
	ae.wg.Wait()
	if g != nil {
		<-g.fin
	}
	ae.readyOnce.Do(func() { close(ae.ready) })
}

// Stopped reports whether the mix goroutine has returned. False after Stop
// means a backend write never unblocked: mixer-confined state is still live,
// and ResetRegistries or a fresh Start would race it.
func (ae *AudioEngine) Stopped() bool {
	return ae.mixer == nil || ae.mixer.Wait(0)
}

// FadeOut fades the whole mix to silence as a pause does and waits it out, so a
// run that ends does not cut its sound off mid-note; it returns at once where
// nobody would hear the fade (heard). Stop follows it.
func (ae *AudioEngine) FadeOut() {
	ae.SetPaused(true)
	if ae.IsEnabled() && ae.mixer != nil && ae.heard() {
		time.Sleep(AudioPauseFade + ae.buffer)
	}
}

// heard reports whether a fade would reach anyone: the backend plays somewhere,
// and a channel may still sound or the mixer's last pass wrote a sound
func (ae *AudioEngine) heard() bool {
	ae.beMu.Lock()
	nowhere := ae.backend != nil && ae.backend.Type == BackendNull
	ae.beMu.Unlock()
	return !nowhere && !(ae.musicMuted.Load() && ae.sfxMuted.Load() && ae.mixer.silent.Load())
}

// RecordMusic writes the music bus alone, as it plays, to a WAV file at path;
// sfx, mutes and pauses are not in it. Stop closes the file.
func (ae *AudioEngine) RecordMusic(path string) error {
	if ae.mixer == nil {
		return errors.New("music recording needs a running mixer; -ab null runs one without a device")
	}
	w, err := newWAVSink(path)
	if err != nil {
		return err
	}
	ae.beMu.Lock()
	prev := ae.musicWAV
	ae.musicWAV = w
	ae.beMu.Unlock()
	ae.mixer.Send(audioCmd{op: cmdMusicTap, w: w})
	if prev != nil {
		prev.Close() // a write racing the swap is discarded by the closed sink
	}
	return nil
}

// SetPaused toggles the paused state (music frozen + sfx gated)
func (ae *AudioEngine) SetPaused(paused bool) {
	ae.paused.Store(paused)
	if ae.mixer != nil {
		ae.mixer.SetPaused(paused)
	}
}

// resolveLevels builds the per-ID sfx level once from the name-keyed
// config, so Play indexes a slice rather than looking up a name per shot.
func (ae *AudioEngine) resolveLevels() {
	defs := registeredSounds()
	v := make([]float64, len(defs))
	ae.mu.RLock()
	m := ae.config.SfxLevels
	ae.mu.RUnlock()
	for i := 1; i < len(defs); i++ {
		lvl, ok := m[defs[i].Name]
		if !ok {
			lvl = DefaultSfxLevel
		}
		v[i] = lvl
	}
	ae.mu.Lock()
	ae.levels = v
	ae.mu.Unlock()
}

// Play queues a sound effect; volume computed here, dampening at the mixer.
// Every rejection path is counted — see Rejections.
func (ae *AudioEngine) Play(id SoundID) bool { return ae.PlayAt(id, Placement{}) }

// Placement is where and how a sound effect sounds: Pan from -1, the left ear
// alone, to 1, the right, at equal power; Pitch in semitones, the sound played
// faster or slower; Cutoff in hertz, a two-pole low-pass, 0 for none; Gain in
// dB, which only attenuates. The zero value is the sound as Play plays it.
type Placement struct {
	Pan, Pitch, Cutoff, Gain float64
}

// PlayAt plays a sound effect as Play does, placed
func (ae *AudioEngine) PlayAt(id SoundID, at Placement) bool {
	switch {
	case !ae.running.Load():
		ae.rejected[RejNotRunning].Add(1)
		return false
	case ae.silentMode.Load():
		ae.rejected[RejSilent].Add(1)
		return false
	case ae.paused.Load():
		ae.rejected[RejPaused].Add(1)
		return false
	case ae.sfxMuted.Load():
		ae.rejected[RejMuted].Add(1)
		return false
	case ae.mixer == nil:
		ae.rejected[RejNotRunning].Add(1)
		return false
	}

	ae.mu.RLock()
	vol := ae.config.SfxVolume
	ok := id > 0 && int(id) < len(ae.levels)
	if ok {
		vol *= ae.levels[id]
	}
	ae.mu.RUnlock()
	if !ok {
		ae.rejected[RejBadID].Add(1)
		return false
	}
	if g := bounded(at.Gain, MaxPlacedAttenuation); g < 0 {
		vol *= math.Pow(10, g/20)
	}

	if !ae.mixer.Send(audioCmd{op: cmdPlay, sound: id, f1: vol, place: at.placing()}) {
		ae.rejected[RejQueueFull].Add(1) // Send also bumps dropped for cmdPlay
		return false
	}
	return true
}

// Drone is a sound held sounding in a slot until let go: Sound repeats from its
// start as it ends, at Level of its sfx level under the sfx volume, placed as At.
// One that sets loop repeats without a seam. No sound or no level is no drone.
type Drone struct {
	Sound SoundID
	Level float64
	At    Placement
}

// SetDrone holds d in one of the DroneSlots, moving the level and placement of
// the one it holds to d's as it sounds; another sound fades that one out before
// it begins. Drones duck no music, are silent under the sfx mute and hold through
// a pause. It reports whether a running engine took it.
func (ae *AudioEngine) SetDrone(slot int, d Drone) bool {
	if slot < 0 || slot >= DroneSlots || !ae.running.Load() || ae.silentMode.Load() || ae.mixer == nil {
		return false
	}
	vol := 0.0
	ae.mu.RLock()
	if d.Sound > 0 && int(d.Sound) < len(ae.levels) && d.Level > 0 {
		vol = min(d.Level, 1) * ae.levels[d.Sound]
	}
	ae.mu.RUnlock()
	if g := bounded(d.At.Gain, MaxPlacedAttenuation); g < 0 {
		vol *= math.Pow(10, g/20)
	}
	if vol == 0 {
		d.Sound = SoundNone
	}
	return ae.mixer.Send(audioCmd{op: cmdDrone, slot: int8(slot), sound: d.Sound, f1: vol, place: d.At.placing()})
}

// Rejections returns Play rejection counts, index-aligned with RejectNames.
func (ae *AudioEngine) Rejections() [RejectCount]uint64 {
	var out [RejectCount]uint64
	for i := range ae.rejected {
		out[i] = ae.rejected[i].Load()
	}
	return out
}

// SoundID resolves a name for callers to cache at wiring time.
func (ae *AudioEngine) SoundID(name string) SoundID { return SoundIDByName(name) }

// SpecError reports non-fatal problems in the embedder's sound TOML.
func (ae *AudioEngine) SpecError() error { return ae.specErr }

// send routes a command to the mixer, buffering it until Start builds one
func (ae *AudioEngine) send(c audioCmd) bool {
	if ae.mixer == nil {
		if len(ae.preStart) < maxPreStartCmds {
			ae.preStart = append(ae.preStart, c)
			return true
		}
		return false
	}
	return ae.mixer.Send(c)
}

func (ae *AudioEngine) IsSfxMuted() bool { return ae.sfxMuted.Load() }

func (ae *AudioEngine) IsEnabled() bool {
	return ae.running.Load() && !ae.silentMode.Load()
}

func (ae *AudioEngine) IsRunning() bool { return ae.running.Load() }

// SetSfxMuted refuses each sound effect played while muted and silences the
// drones, which sound again as it lifts
func (ae *AudioEngine) SetSfxMuted(muted bool) {
	ae.sfxMuted.Store(muted)
	if ae.mixer != nil {
		ae.mixer.SetSfxMuted(muted)
	}
}

func (ae *AudioEngine) SetMusicMuted(muted bool) {
	ae.musicMuted.Store(muted)
	if ae.mixer != nil {
		ae.mixer.SetMusicMuted(muted)
	}
}

func (ae *AudioEngine) IsMusicMuted() bool { return ae.musicMuted.Load() }

func (ae *AudioEngine) StartMusic() {
	if !ae.musicMuted.Load() {
		ae.send(audioCmd{op: cmdMusicStart})
	}
}

func (ae *AudioEngine) StopMusic() { ae.send(audioCmd{op: cmdMusicStop}) }

func (ae *AudioEngine) ResetMusic() { ae.send(audioCmd{op: cmdMusicReset}) }

func (ae *AudioEngine) SetMusicBPM(bpm int) { ae.send(audioCmd{op: cmdBPM, i1: bpm, b: true}) }

// SetMusicMeter sets the bar the transport counts, from its next bar line while
// it runs: the patterns count their steps from there.
func (ae *AudioEngine) SetMusicMeter(m Meter) error {
	if err := m.check(); err != nil {
		return err
	}
	ae.send(audioCmd{op: cmdMeter, i1: m.Num, i2: m.Den, b: true})
	return nil
}

func (ae *AudioEngine) SetMusicSeed(seed int64) { ae.send(audioCmd{op: cmdSeed, seed: seed}) }

func (ae *AudioEngine) SetMusicSwing(a float64) { ae.send(audioCmd{op: cmdSwing, f1: a}) }

// SetTuning moves every tonal note cents off A440, the live mixer's and the
// offline renders', within a semitone either way: the pitch standard of a
// recording a render stands in for.
func (ae *AudioEngine) SetTuning(cents float64) {
	cents = min(max(cents, -MaxTuningCents), MaxTuningCents)
	ae.tuning.Store(math.Float64bits(cents))
	ae.send(audioCmd{op: cmdTuning, f1: math.Pow(2, cents/1200)})
}

// Tuning is the cents every tonal note sounds off A440
func (ae *AudioEngine) Tuning() float64 { return math.Float64frombits(ae.tuning.Load()) }

func (ae *AudioEngine) SetMusicVolume(vol float64) { ae.send(audioCmd{op: cmdMusicVol, f1: vol}) }

// Binaural is the bed under the music: a sine in each ear, the left at Carrier
// less half Beat and the right at Carrier plus half, in Hz, each at Level of
// full scale, heard on headphones as one tone beating at Beat. A Level of zero
// is no bed.
type Binaural struct {
	Carrier, Beat, Level float64
}

// SetBinaural sets the bed, held to the carriers, beats and levels it plays. It
// sounds while the music does, unducked, and fades in with it; a new level is
// crossed to over the same fade and a new carrier or beat glided to, each ear's
// phase carried on. No offline render holds it.
func (ae *AudioEngine) SetBinaural(b Binaural) {
	if !(b.Level > 0) || math.IsNaN(b.Carrier+b.Beat) {
		b = Binaural{}
	}
	b.Level = min(b.Level, 1)
	b.Carrier = min(max(b.Carrier, MinBinauralCarrier), MaxBinauralCarrier)
	b.Beat = min(max(b.Beat, 0), MaxBinauralBeat)
	ae.send(audioCmd{op: cmdBinaural, bed: b})
}

// SetPattern targets a sequencer slot: 0 rhythm, 1 melody, 2 fill, 3 bass. A
// crossfade of 0 plays p under the notes the slot still rings, as a song's bar
// line does; any other retires them over at least MinCrossfadeSamples.
func (ae *AudioEngine) SetPattern(slot int, p PatternID, crossfadeSamples int, quantize bool) {
	ae.send(audioCmd{op: cmdPattern, slot: int8(slot), pattern: p, i1: crossfadeSamples, b: quantize})
}

// SetTrackMask sounds only the tracks mask sets, a bit a track, of pattern id in a
// slot: the one it plays, or one it changes to on its bar line, whenever it begins
// there until the next mask. Another pattern begins with every track.
func (ae *AudioEngine) SetTrackMask(slot int, id PatternID, mask uint32) {
	ae.send(audioCmd{op: cmdMask, slot: int8(slot), pattern: id, i2: int(mask)})
}

// SetSlotMuted silences a slot or lets it sound again. Its pattern plays on in
// time either way, and the mute outlasts a change of pattern.
func (ae *AudioEngine) SetSlotMuted(slot int, muted bool) {
	if slot < 0 || slot >= MusicSlots {
		return
	}
	ae.slotMuted[slot].Store(muted)
	ae.send(audioCmd{op: cmdSlotMute, slot: int8(slot), b: muted})
}

// IsSlotMuted reports a slot's mute
func (ae *AudioEngine) IsSlotMuted(slot int) bool {
	return slot >= 0 && slot < MusicSlots && ae.slotMuted[slot].Load()
}

// SetHarmony updates key, scale, and chord progression
// root<=0 keeps root, scale out of range keeps scale, nil progression keeps
func (ae *AudioEngine) SetHarmony(root int, scale ScaleID, progression []int) {
	ae.send(audioCmd{op: cmdHarmony, i1: root, i2: int(scale), ints: progression})
}

func (ae *AudioEngine) TriggerMelodyNote(note int, velocity float64, durationSamples int, instr InstrumentType) {
	ae.send(audioCmd{op: cmdNote, i1: note, f1: velocity, i2: durationSamples, instr: instr})
}

func (ae *AudioEngine) IsMusicPlaying() bool {
	return ae.mixer != nil && ae.mixer.musicRunning.Load()
}

// --- engine.AudioTelemetry ---

func (ae *AudioEngine) Stats() (played, dropped uint64) {
	if ae.mixer != nil {
		return ae.mixer.GetStats()
	}
	return 0, 0
}

func (ae *AudioEngine) BackendName() string {
	ae.beMu.Lock()
	defer ae.beMu.Unlock()
	if ae.backend != nil {
		return ae.backend.Name
	}
	return ""
}

func (ae *AudioEngine) IsSilent() bool { return ae.silentMode.Load() }

func (ae *AudioEngine) SfxVolume() float64 {
	ae.mu.RLock()
	defer ae.mu.RUnlock()
	return ae.config.SfxVolume
}

func (ae *AudioEngine) SetSfxVolume(vol float64) {
	if vol < 0 {
		vol = 0
	} else if vol > 1 {
		vol = 1
	}

	ae.mu.Lock()
	ae.config.SfxVolume = vol
	ae.mu.Unlock()
	if ae.mixer != nil {
		ae.mixer.SetSfxVolume(vol)
	}
}

// SetConfig replaces config
func (ae *AudioEngine) SetConfig(cfg *AudioConfig) {
	if cfg == nil {
		return
	}

	ae.mu.Lock()
	ae.config = cfg
	ae.mu.Unlock()
	ae.resolveLevels()
	if ae.mixer != nil {
		ae.mixer.SetSfxVolume(cfg.SfxVolume)
	}
}

// SetIntensity draws a tier's rhythm and melody from its configured pools;
// reveal requests the sequencer's per-bar track build-up on arrival
func (ae *AudioEngine) SetIntensity(t Intensity, crossfadeSamples int, quantize, reveal bool) {
	ae.send(audioCmd{op: cmdIntensity, tier: t, i1: crossfadeSamples, b: quantize, reveal: reveal})
}

// DefineSound renders on the caller; active voices retain their previous buffers.
// Existing names keep their IDs and deterministic noise seed; new names append.
// One editor goroutine must own ID assignment and table growth.
func (ae *AudioEngine) DefineSound(d *SoundDef) (SoundID, error) {
	id, err := defineSound(d)
	if err != nil {
		return SoundNone, err
	}
	ae.mu.RLock()
	shape := ae.config.SoundShapes[d.Name]
	ae.mu.RUnlock()
	bufs := RenderVariants(d, shape)
	ae.resolveLevels() // covers a newly appended ID

	if ae.mixer == nil {
		return id, nil // pre-Start: preloadAll renders from the registry
	}
	if !ae.mixer.Send(audioCmd{op: cmdReloadSound, sound: id, bufs: bufs, takes: renderTakes(d, shape, bufs)}) {
		return id, fmt.Errorf("sound %q: mixer queue full, reload dropped", d.Name)
	}
	return id, nil
}

// DefinePattern validates, registers and hot-swaps a pattern. Slots currently
// playing it re-resolve on the next tick, mid-bar, keeping their step position
// and track mask. Pass a Clone — registering a struct the mixer already holds
// mutates it underneath the mix goroutine.
func (ae *AudioEngine) DefinePattern(p *Pattern) (PatternID, error) {
	if err := ValidatePattern(p); err != nil {
		return PatternSilence, err
	}
	id := RegisterPattern(p)
	if id == PatternSilence {
		return PatternSilence, fmt.Errorf("pattern %q: registration failed", p.Name)
	}
	ae.send(audioCmd{op: cmdReloadPattern, pattern: id})
	return id, nil
}

// RenderMusic plays the registered patterns placed in slots for bars bars of
// meter m at bpm, under the harmony given and seed's draws, offline and without
// the start's fade-in: the engine's own render of what it would play, for a test,
// a tuner or an offline conductor. It needs a started engine, renders the drums
// again rather than share the mixer's cache, and leaves the live sequencer alone.
func (ae *AudioEngine) RenderMusic(slots [MusicSlots]PatternID, bpm int, m Meter, bars, root int, scale ScaleID, prog []int, seed int64) ([]float64, error) {
	if bars < 1 {
		return nil, fmt.Errorf("render: %d bars", bars)
	}
	timeline := make([][MusicSlots]PatternID, bars)
	for i := range timeline {
		timeline[i] = slots
	}
	return ae.RenderTimeline(timeline, bpm, m, root, scale, prog, seed)
}

// RenderTimeline is RenderMusic over a timeline, the patterns each bar's slots
// hold, changed at the bar line under the notes still ringing: what a song is
// once its bars are matched to a dictionary of patterns.
func (ae *AudioEngine) RenderTimeline(timeline [][MusicSlots]PatternID, bpm int, m Meter, root int, scale ScaleID, prog []int, seed int64) ([]float64, error) {
	return ae.RenderLines(timeline, bpm, m, root, scale, prog, seed, nil)
}

// RenderLines plays a timeline offline at one tempo in one meter, as
// RenderBars does with every bar's head the same.
func (ae *AudioEngine) RenderLines(timeline [][MusicSlots]PatternID, bpm int, m Meter, root int, scale ScaleID, prog []int, seed int64, only []InstrumentType) ([]float64, error) {
	heads := make([]BarHead, len(timeline))
	for i := range heads {
		heads[i] = BarHead{Meter: m, BPM: bpm}
	}
	return ae.RenderBars(timeline, heads, root, scale, prog, seed, only)
}

// RenderBars plays a timeline offline, bar by bar, each in its head's meter and
// at its tempo, or beat by beat at each beat's, and returns the mix as mono
// float samples, the beats where BeatStarts puts them; only, when not nil,
// leaves every other instrument silent. The patterns change at the bar lines
// under the notes still ringing, as a song's do.
func (ae *AudioEngine) RenderBars(timeline [][MusicSlots]PatternID, heads []BarHead, root int, scale ScaleID, prog []int, seed int64, only []InstrumentType) ([]float64, error) {
	if !ae.running.Load() {
		return nil, errors.New("render needs a started engine")
	}
	if len(timeline) < 1 || len(heads) != len(timeline) {
		return nil, fmt.Errorf("render: %d bars, %d heads", len(timeline), len(heads))
	}
	for _, h := range heads {
		if err := h.check(); err != nil {
			return nil, fmt.Errorf("render: %w", err)
		}
	}
	ae.mu.RLock()
	shapes := ae.config.SoundShapes
	ae.mu.RUnlock()
	k := &kit{voices: voiceTable(), tuning: math.Pow(2, ae.Tuning()/1200)}
	if only != nil {
		k.only = make([]bool, max(len(k.voices), int(DrumCount)))
		for _, i := range only {
			if i >= 0 && int(i) < len(k.only) {
				k.only[i] = true
			}
		}
	}
	k.bind(ae.drumSet(shapes))
	s := NewSequencer(heads[0].Tempo(0), k)
	s.SetMeter(heads[0].Meter, false)
	s.autoFill = false
	s.Reseed(seed)
	s.SetHarmonyCfg(root, scale, prog)
	var held [MusicSlots]PatternID
	place := func(bar int) {
		for slot, id := range timeline[bar] {
			if id != held[slot] {
				s.SetPattern(slot, id, 0, false)
				held[slot] = id
			}
		}
	}
	place(0)
	s.Start()
	s.startGain, s.startInc = 1, 0
	starts := BeatStarts(heads)
	buf := make([]float64, starts[len(starts)-1])
	beat, tempo := 0, heads[0].Tempo(0)
	for bar, h := range heads {
		if bar > 0 {
			if h.Meter != heads[bar-1].Meter {
				s.SetMeter(h.Meter, true)
			}
			place(bar)
		}
		for b := range h.Meter.Beats() {
			// quantized, the change lands as the beat's first step fires; set at
			// once, the new step length is held against the old step's count
			// and the beat starts late by their difference
			if t := h.Tempo(b); t != tempo {
				s.SetBPM(t, true)
				tempo = t
			}
			s.Generate(buf[starts[beat]:starts[beat+1]])
			beat++
		}
	}
	return buf, nil
}

// SetKit binds each drum kit names to the registered sound it names, live and in
// RenderLines alike, as a song plays its matched kit; a drum it leaves out, or a
// nil kit, plays its own sound
func (ae *AudioEngine) SetKit(kit map[string]string) error {
	var names [DrumCount]string
	for drum, sound := range kit {
		i, ok := InstrumentByName(drum)
		if !ok || !i.IsDrum() {
			return fmt.Errorf("kit: %q is not a drum", drum)
		}
		if SoundDefByName(sound) == nil {
			return fmt.Errorf("kit: %s: no sound %q", drum, sound)
		}
		names[i] = sound
	}
	ae.kitMu.Lock()
	ae.drums = names
	ae.kitMu.Unlock()
	if ae.mixer == nil {
		return nil // Start's kit reads the names
	}
	ae.mu.RLock()
	shapes := ae.config.SoundShapes
	ae.mu.RUnlock()
	if !ae.mixer.Send(audioCmd{op: cmdKit, drums: ae.drumSet(shapes)}) {
		return errors.New("kit: mixer queue full, binding dropped")
	}
	return nil
}

// drumNames is the sound each drum plays, as SetKit bound it
func (ae *AudioEngine) drumNames() [DrumCount]string {
	ae.kitMu.Lock()
	defer ae.kitMu.Unlock()
	var out [DrumCount]string
	for i, n := range ae.drums {
		out[i] = cmp.Or(n, drumSoundNames[i])
	}
	return out
}

// drumSet is each drum's sound as bound and its takes, rendered again only
// where a definition or a shape changed
func (ae *AudioEngine) drumSet(shapes map[string]SoundShape) *kitDrums {
	var k kitDrums
	for i, name := range ae.drumNames() {
		if d := SoundDefByName(name); d != nil {
			k.ids[i] = SoundIDByName(name)
			k.takes[i] = ae.offlineTakes(InstrumentType(i), d, shapes[name])
		}
	}
	return &k
}

// DefineVoice registers a voice, a tonal instrument's in place or a new
// instrument's, and hands it to the mixer: a note already sounding finishes on the
// voice it began with, the next trigger takes the new one. Pass a Clone, as the
// mixer reads the registered struct.
func (ae *AudioEngine) DefineVoice(d *VoiceDef) (InstrumentType, error) {
	id, err := RegisterVoice(d)
	if err != nil {
		return 0, err
	}
	if !ae.send(audioCmd{op: cmdReloadVoice, instr: id, voice: d}) {
		return id, fmt.Errorf("voice %q: mixer queue full, reload dropped", d.Name)
	}
	return id, nil
}

// PlayBuffer auditions a caller-rendered buffer without registering it — the
// path for an unsaved spec. The mixer owns the slice for the life of the voice;
// do not mutate it afterward. Volume is absolute, not scaled by SfxLevels, but
// the sfx volume and the mute/pause gates still apply.
func (ae *AudioEngine) PlayBuffer(buf []float64, volume float64) bool {
	if !ae.running.Load() || ae.paused.Load() || ae.sfxMuted.Load() || ae.silentMode.Load() {
		return false
	}
	if ae.mixer == nil || len(buf) == 0 {
		return false
	}
	ae.mu.RLock()
	vol := ae.config.SfxVolume * volume
	ae.mu.RUnlock()
	return ae.mixer.Send(audioCmd{op: cmdPlayBuffer, buf: buf, f1: vol})
}

// StopBuffers ends every buffer PlayBuffer started, each faded out over a few
// milliseconds; the music, the drones and sounds played by name play on.
func (ae *AudioEngine) StopBuffers() bool {
	if !ae.running.Load() || ae.mixer == nil {
		return false
	}
	return ae.mixer.Send(audioCmd{op: cmdStopBuffers})
}

// Deck is the engine's deck, which plays from Start on; a silent engine's stands
func (ae *AudioEngine) Deck() *Deck { return ae.deck }

// SetSoundShape updates render shaping for one sound and re-renders it. This
// is the slider-drag path: shaping is a render-time input, so it cannot be
// applied at playback.
func (ae *AudioEngine) SetSoundShape(name string, p SoundShape) error {
	d := SoundDefByName(name)
	if d == nil {
		return fmt.Errorf("sound %q: not registered", name)
	}
	ae.mu.Lock()
	if ae.config.SoundShapes == nil {
		ae.config.SoundShapes = make(map[string]SoundShape)
	}
	ae.config.SoundShapes[name] = p
	ae.mu.Unlock()
	_, err := ae.DefineSound(d)
	return err
}

// SetSfxLevel updates the level one sound plays at as sfx; Play applies it, so
// nothing re-renders.
func (ae *AudioEngine) SetSfxLevel(name string, vol float64) {
	ae.mu.Lock()
	if ae.config.SfxLevels == nil {
		ae.config.SfxLevels = make(map[string]float64)
	}
	ae.config.SfxLevels[name] = vol
	ae.mu.Unlock()
	ae.resolveLevels()
}

// Transport reports the sequencer playhead: the bar, and the step the patterns
// are on, counted from where the meter began, so a pattern of n steps plays its
// step%n and the bar its step%MusicMeter().Steps(). The position freezes rather
// than resetting on Stop, so a stopped readout still shows where playback left off.
func (ae *AudioEngine) Transport() (bar int64, step int, running bool) {
	if ae.mixer == nil {
		return 0, 0, false
	}
	p := ae.mixer.sequencer.pos.Load()
	return int64(p >> 32), int(p & 0x7fffffff), ae.mixer.musicRunning.Load()
}

// MusicMeter is the meter the transport counts its bars in
func (ae *AudioEngine) MusicMeter() Meter {
	if ae.mixer == nil {
		return Meter{}
	}
	p := ae.mixer.sequencer.meterPub.Load()
	return meterOf(int(p>>8), int(p&0xff))
}

// MusicGroup names the group the sequencer draws from; "" before any tier is applied
func (ae *AudioEngine) MusicGroup() string {
	if ae.mixer == nil {
		return ""
	}
	seq := ae.mixer.sequencer
	if g := int(seq.groupPub.Load()); g >= 0 && g < len(seq.arr.groups) {
		return seq.arr.groups[g]
	}
	return ""
}

// SlotPattern reports what a slot is currently sounding, which differs from the
// last SetPattern during a crossfade and during an auto-fill bar.
func (ae *AudioEngine) SlotPattern(slot int) PatternID {
	if ae.mixer == nil || slot < 0 || slot >= MusicSlots {
		return PatternSilence
	}
	return PatternID(ae.mixer.sequencer.slotPat[slot].Load())
}

// SetAutoFill toggles the slot-2 phrase fill. An editor auditioning a pattern
// in slot 2 needs it off; the fill swaps the slot out from under it once per
// phrase.
func (ae *AudioEngine) SetAutoFill(on bool) { ae.send(audioCmd{op: cmdAutoFill, b: on}) }
