# audio

A pure-Go synthesis, sound effect and music engine. It streams 16-bit stereo PCM
at 44.1 kHz to a player process it finds on the host, an OSS device, a WAV file,
or a writer the host supplies, and it reads what it plays from TOML documents.
Its design is [doc/audio.md](doc/audio.md).

Three words name what it plays:

- **audio** is everything: the engine, its backend, the channel mutes, the pause.
- **music** is what the sequencer plays: patterns on four crossfading slots
  (rhythm, melody, a free layer or the phrase fill, bass), arranged by group,
  tier and motif, over a harmony of root, scale and chord progression.
- **sfx**, a sound effect, is a sound played on a trigger outside the music.

A **sound** is the synthesized one-shot both draw on, layers of sources through
processor chains and buses, pre-rendered into variants; a **voice** is a tonal
instrument, an oscillator stack through a filter and an ADSR, or a string as a
delay line or as its partials; a **pattern** is steps of drum hits and notes on a
sixteenth grid, its notes scale degrees, an accidental for one off the key,
the harmony resolves at play time.

## Packages

- `audio`, the engine, imports the standard library, `github.com/lixenwraith/toml`
  with that module's `macro` expander, and `github.com/lixenwraith/vmath` for the
  sine table its renders read; nothing else. It ships no sounds, voices or
  patterns of its own: the embedder's banks are data it is handed.
- `audio/model` holds the identifiers an embedder's protocol carries, sound,
  instrument, pattern, scale and tier, with no mixer, backend or synthesis
  dependency, for builds that leave the engine out.
- `audio/ripmodels` is the rip's learned front end: a frame model, a transformer
  (`github.com/lixenwraith/transformer`) over band frames, three bands a
  semitone from G♯0, with a notes model, a cell net over their harmonic stack,
  beside it when one is given.
- `audio/bank` is the engine's instruments, embedded: the drum kit and the tonal
  voices the sequencer's instruments play. An embedder registers them after
  sound effects of its own, with patterns of its own, as vif does with its
  bank, or ignores them and hands the engine its own.
- [doc/audio.md](doc/audio.md): the design; [doc/term-index.md](doc/term-index.md):
  its terms; [doc/todo.md](doc/todo.md): where it may grow;
  [doc/agent-notes.md](doc/agent-notes.md): what earlier work learned.

stapes, the authoring tool, runs over this engine alone.

## Embedding

```go
sounds, err := audio.LoadSoundsFS(own, "sfx.toml") // the embedder's sound effects
played, err := bank.Sounds()                      // the instruments, registered after them; bank.Sounds(bank.Cymbals()...) without its long sounds
patterns, err := audio.LoadPatternsTOML(music)    // its music as written: what SavePatternFile saves it over

var keep audio.Renders // the process's: a later engine starts on the takes it holds

cfg := audio.DefaultAudioConfig()
cfg.Enabled = true
cfg.BaseSounds, cfg.BaseVoices, cfg.BasePatterns = append(sounds.Sound, played.Sound...), played.Voice, patterns
cfg.SfxLevels, cfg.SoundShapes = levels, shapes      // the embedder's mix, by sound name
cfg.SoundFS, cfg.SoundFile = os.DirFS(userDir), "sounds.toml" // overrides by name
cfg.PatternTOML = userMusic
cfg.Sink = speakers // the host's own writer; else ForceBackend names one, "" detects
cfg.Renders, cfg.RenderBehind = &keep, true // Start returns as the sounds render

eng, err := audio.NewAudioEngine(cfg)
if err := eng.Start(); errors.Is(err, audio.ErrNoAudioBackend) {
	// silent, still valid: every Play is counted and dropped
}
coin := eng.SoundID("coin") // resolve once, after Start
<-eng.Ready()                // the sounds are in: eng.Rendered() is how far until then
eng.Play(coin)
eng.PlayAt(coin, audio.Placement{Pan: -0.5, Pitch: 2, Cutoff: 1200, Gain: -6}) // left, higher, muffled, quieter
eng.SetDrone(0, audio.Drone{Sound: eng.SoundID("hum"), Level: 0.3})               // held until set off; set again to move it
eng.SetHarmony(40, audio.ScalePhrygian, nil)
eng.SetIntensity(audio.IntensityNormal, 0, true, true)
eng.StartMusic()
eng.FadeOut()
eng.Stop()
```

`Start` registers the base banks, loads the sound document with its includes,
freezes the sound registry, registers the patterns and builds the arrangement,
pre-renders every sound's variants and the kit's drums, on the caller or behind
it (`RenderBehind`), into a keep where one is named (`Renders`, which `Prepare`
fills before any engine exists), then
probes backends in order: `pacat`, `pw-cat`, `aplay`, `sox`, `ffplay`, `/dev/dsp`
on FreeBSD. `null` discards, `wav:<path>` captures the stream, `Sink` replaces
detection. A backend that dies fails over to the next; none left latches silence.
Control flows through one command channel into the mixer goroutine, so playback,
transport, tempo, patterns, harmony and hot reloads keep their order.

## Documents

The sound document is `[[sound]]` and `[[voice]]` tables, with `include` for
files beside it; the music document is `[[pattern]]` tables whose `role`,
`groups`, `tiers` and `motif` place a pattern in the drawn arrangement, and
`[[song]]` timelines of them; a pattern or a song may name its `meter` (`3/4`,
`6/8`), 4/4 when it does not, a step a sixteenth in every one, and a song's
bar may name a meter or a tempo of its own at its head (`"2/8"`, `"72bpm"`),
held until another bar names one. Both may
define `[macros]` and invoke them, so a drum lane or a note line is written
once. A macro may compute a value from its parameters, and a document is
refused for a fault in a macro it defines, invoked or not. A later definition of
a name replaces the earlier in place, keeping its runtime ID; a new voice name
adds an instrument patterns name as they name any.
`LoadSoundsTOML`, `LoadSoundsFS`, `LoadPatternDefs` and `LoadPatternsTOML` read
them, rejecting unknown keys; `MarshalSoundsFile`, `MarshalSounds`,
`MarshalVoices`, `MarshalPatternDefs` and `MarshalPatterns` write them back
with every invocation expanded, `SaveSoundsFile` and `SavePatternFile` over the
bytes a document was loaded from, and a reload plays identically.

A save keeps its source's `[macros]`, the file's own comments and the comment
above each entry, which follows the entry's name, and writes every entry anew:
an invocation of those macros where one expands to it, written out where none
does, the result loaded to check it means the same. It loses a comment inside
an entry; `include` is the session's; a source with nothing of its own is saved
as `MarshalSoundsFile` and `MarshalPatternFile` write it; and a saved document
saved again is the same bytes, so a save moves only what was edited.

## Live editing

`DefineSound`, `DefineVoice` and `DefinePattern` register and hot-swap while the
mixer runs: a sounding note or hit finishes on what it began with, the next
trigger takes the new definition. `RenderPreview` renders one take of a sound off
the registry, `PlayBuffer` auditions it and `StopBuffers` ends the auditions,
`RenderVariants` renders the set, `WriteWAV` exports a buffer, `RecordMusic` taps
the music bus to a file, and `Transport`, `MusicMeter`, `SlotPattern`,
`MusicGroup`, `Stats` and `Rejections` report what plays. `ResetRegistries` clears everything between a Stop and the
next Start.

`Deck` plays the embedder's own sounds on one timeline, a recording in two
channels beside the notes heard in it: a clock to pause, seek and loop, a level a
sound and a track, and any speed down to an eighth, pitches kept and each strike
heard once.

`PlayAt`, `SetDrone`, `SetBinaural` and `Deck` are what the two channels differ by. A
placed sfx sounds where its `Placement` puts it, panned, pitched, muffled and
quieter. A drone is a sound held sounding in a slot, eight at once: it repeats
until let go, a sound that sets `loop` without a seam, and each call glides its
level and placement to what is asked, so it follows what it sounds for. The
binaural bed is a tone under the music in each ear, a beat apart around a
carrier, at a level of its own, which headphones give as a beat. It is off
until set, and then the stream is what it was without one.

## Ripping a recording

A `Ripper` listens to a recording (`WAV`, `Samples`) and estimates its tempo,
meter, bars, key, each bar's chord root and, per bar, the kick, snare and hihat
hits, the melody and the bass line as steps of the grid; `Rip.Patterns` writes
them as patterns of up to four bars. `RipParams` holds every threshold and
`DefaultRipParams` the hand-set start, which the engine's own rendered music
checks (`RenderMusic`, `ExpectedRip`, `CompareRips`), and `Fidelity` grades a
render against the recording itself, both heard into a `RipSound` by
`Ripper.Sound`. The front end is a seam: a `Ripper` hears through any
`RipFrontEnd` that fills `RipFrames`, as the `ripmodels` subpackage does with a
transformer over `BandFrames`, which also hears the voices the notes are played
with (`VoiceDef.Genes`), and with none it rips nothing: the package's own
analysis is the tests' harness alone (`RipTestHarness`). A front end that hears
strikes has its notes held to the recording, by installed scores or by a trained
judge bound to the heads its row reads (`LoadRipJudge`, `Ripper.Judge`), and the
strikes judged can be read with their verdicts and rows (`Ripper.Strikes`,
`Rip.Strikes`), and what each stage of the decoders made, dropped or moved
(`Ripper.Stages`, `Rip.Stages`), which `ReadStages` reads against a truth.
`ReadWAV` reads any PCM or float width to mono. The primitives a search fits a
rip with are here and the searches are not: `RenderNote` plays a voice at a note
offline and `MelDistance` compares mel frames, `StruckFromGenes` makes a drum of
genes, `RenderHit` plays a hit alone and `HitFrames` hears it as a fit does,
`Rip.Notes` is the transcript they fit to, which `WriteMIDI` and `ReadMIDI`
carry to and from a Standard MIDI File; `BarDistance`, `Cluster` and
`Rip.Cluster` group a rip's bars within a threshold and `Rip.Song` writes the
groups as one-bar patterns and a `SongDef`, the `[[song]]` of a pattern document
that `RenderTimeline` plays offline, the patterns changed at the bar lines under
the notes still ringing, on the drums `Rip.Kit` matches to the recording's (an
`eq` and a level each) and `SetKit` binds.

## Determinism

Every render and draw is seeded: a sound's noise realizations by its name and
variant index, so one bank member cannot perturb another; the sequencer's pool
draws and its step chances on separate streams of one seed, so a bar of timing
skew between two runs moves no later draw. With the same seed and the same
bar-aligned commands the music is the same.
