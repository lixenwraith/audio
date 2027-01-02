# Agent Notes

What agents working on this repository learned that no rule in
[AGENTS.md](../AGENTS.md) and nothing in the [README](../README.md) or
[audio.md](audio.md) states: facts that cost a session an hour to rediscover,
and how to check them. Read it before starting. When a task teaches you one, add
it in the same PR, one bullet under its topic; delete a note that proves wrong or
that a document now states, and link the document instead.

## Toolchain

- A package variable made by `sync.OnceValue` is set at init, so what its
  function calls stays linked into every program, and the generic's dictionary
  marks the type used in an interface, which keeps every method its fields reach:
  the transcript patterns so cost 326 KB over a function behind a `sync.Once`,
  which links what only its callers reach.
- The `gofmt` on a container's `PATH` can be older than the module's Go; run
  `"$(go env GOROOT)/bin/gofmt" -l`.
- A container whose Go is older than the module's, where none may be fetched,
  builds and tests with `-modfile` (a copy of `go.mod` at its Go, `toml` and
  `transformer` replaced by local copies whose `go.mod` say the same) and
  `-overlay` for the few lines that use newer library calls
  (`reflect.Type.Fields`, `errors.AsType`); CI's toolchain is the authority.
- A `transformer` version not yet tagged builds and tests through a workspace
  kept outside the checkout: a `go.work` that uses both checkouts and replaces
  the version to come by transformer's (`replace <module> v0.6.0 => <dir>`),
  `GOWORK=<file>` on each command, `go.mod` requiring that version.
  `go.sum` needs its two lines for CI's build once the tag exists: `go mod
  download` after the tag, or the hashes of the commit to be tagged
  (`golang.org/x/mod`'s `zip.CreateFromVCS` into `dirhash.HashZip`, and
  `dirhash.Hash1` over its `go.mod`), which hold while that tree does not
  change; the same tool gives the lines of a version already in `go.sum`.
- A player's line is read against a distribution's current tools in a chroot of
  Arch's bootstrap image, its pacman trusting the proxy's CA: PipeWire,
  WirePlumber and `pipewire-pulse` under a session bus, a null sink made with
  `pw-cli create-node adapter` (`object.linger=true`), and `pw-record --target
  <sink> -P stream.capture.sink=true` on it says whether a line plays.

## Tests

- A test that needs voices registers stand-ins: the root package's tests run
  with an empty voice registry (`VoiceDefByName` is nil until an embedder hands
  the engine the bank's). `ResetRegistries` in a cleanup.
- The mixer drops ticks under load, so audio time lags the wall clock and one tick
  can take 200 ms under `-race`: a test waiting on mixer state gives it seconds,
  not periods. Force it with a sleep at the top of `Mixer.renderTick`.
- CI runs the tests in two jobs side by side, plain and under `-race`, each with
  `-timeout 20m`; the detector costs a test six to sixteen times its time. Under
  it a test runs to its `plainOnly`, set before the rip of what a started engine
  rendered and after each engine call the test makes has run once: the engine's
  work stays under the detector, and the plain job reads the rip, which shares
  nothing with the engine's goroutines. `TestANoteOverTheHighestKeyIsNotWritten`
  rips whole under it, so a goroutine added to the rip is seen. `plainOnly`
  reads `-race` from the binary's build settings (`debug.ReadBuildInfo`), not a
  tag. `ripmodels` runs whole under it (transformer's goroutines, parallel
  subtests) and is the race job's longest package. Keep a rip test to the
  fewest bars that still fail when its rule breaks.
- A test's elapsed time leaves out its parallel subtests':
  `TestEveryKeyReadsItsPeakAtItsOwnBin` reads 0.01 s and takes two minutes of
  four cores under `-race`. Read a package's time, or `-json`'s subtest lines.
- A race between the supervisor and `Stop` is forced, not waited for: a sleep
  laid over `supervise` ahead of its `failover` (`go test -overlay`), and for
  players two scripts named `pacat` and `aplay` on a `PATH` of the test's own,
  one that outlives the probe and exits, one that reads to its end. A failover
  that attached after `Stop` left that player running and `Stop` waiting on it.
- A labeled corpus for the rip renders offline with no device: register a bank and
  voices, `freezeSounds`, `buildKit(newSoundCache(), nil, names, nil)`, which renders
  the cache and the kit, `NewSequencer(bpm, kit)` with patterns placed in its
  slots, then `Generate` over whole bars. The music fades in over
  `MusicStartFadeIn`, so the first bar is quiet and a recall test skips it.
- `melody_gen` is no fixed pattern: every sequencer that plays it rewrites the
  registered lead in place from its second bar on, so an offline render's first
  bar replays the last render's last bar and a label read off the pattern after
  the render gives every bar the last one's notes. Stapes' corpus exported
  whole and in `part`s must match byte for byte; that comparison found it, 43
  loops in 9468.
- A player's ring of pending onsets fires a wait of w on the w-th sample from the
  one it is scheduled on, 1 being that sample, so a humanized lag of h sounds h-1
  late and a **late** step waits `max(lag, 1)` plus its samples. `SetPattern`
  empties the ring; `RenderBars` places a bar's patterns before its first step
  fires and a late onset is floored under its step, so none is lost at a line. A
  late step on a humanized track can spill past its step; label renders use none.
- A test that rips without a model asks for the analysis by name,
  `RipTestHarness` (`harnessRip` at the defaults): a `Ripper` with no front end
  is refused, and `TestNoFileButATestNamesTheHarness` fails on a file but a
  test's naming it or what it is made of.
- `RenderBars` generates beat by beat, setting a beat's tempo quantized just before
  it: splitting `Generate`'s buffer moves no sample, so a render of heads without
  beat tempos is the one it made bar by bar (the snapshot holds it).

## The snapshot

- `go run ./bank/snapshot [-wav] <dir> [document.toml ...]` writes down what a
  build plays, the instruments beside its stand-in sound effects and patterns,
  3 s. `patterns.txt` and `sounds.txt` list what the engine holds once started:
  every pattern in the order registered, a line an event, and every sound and
  voice, a line a table, a field left unset left out. `index.txt` is a line a
  render, with its samples, its peak and first half second's RMS in dB and the
  sha256 of its samples: each sound
  (`RenderPreview`), each voice at C2 to C5 at 0.4 and 0.8 (`RenderNote`), each
  pattern alone for four bars in its role's slot, the free layer for one of no
  role, and one song of them all by name, four at a time for four bars, at 140
  in E Phrygian under seed 1. The line it prints is the counts and one sha256
  over the three files.
- So `diff -r` of two holds a change that must not move what plays, a diff of
  `index.txt` reads a render's or a voice's levels before and after, and a
  document says what it plays: one music and one sound document are laid over
  the stand-in as vif lays a player's over its bank (`PatternTOML`, `SoundFS`
  and `SoundFile`), a name the stand-in has replaced in place, so a diff against
  the stand-in's own snapshot is what the document changes, note by note. One
  argument moved in a macro moves a line of `patterns.txt` a pattern that
  invokes it, those renders and the song.
- The stand-in (`bank/snapshot/testdata`) is a cut of the sound effects and the
  music as they left for vif: each source and chain kind, a bus, a ref and a
  `Tone` among seven effects, each role and macro in eleven patterns, and that
  bank's `melody_gen`, without which the generator's pattern renders silent.
  Every line of the listings and the index but `song` was a line of the
  snapshot before they left, so an entry is added by cutting it whole from
  vif's bank with a save (`LoadPatternFile`, drop the rest, `SavePatternFile`),
  never rewritten; what vif's whole bank plays beyond it is vif's to hold.
- The stand-in's music is cut again when vif's bank writes what it holds
  otherwise: vif's `music.toml` loaded, the patterns the stand-in lacks dropped,
  saved over vif's bytes, and the stand-in's own head comment put back in vif's
  place. The cut is then as a save writes it (`SavePatternFile` over itself
  gives its bytes), each pattern decodes as it did, and the snapshot is the same.
- It does not cover a sound's variants and a drum's velocity layers except as
  the patterns' hits play them; what only the live engine makes (the drawn
  arrangement, fills, reveals and crossfades, the mixer's levels, ducking and
  limiter), though the pools follow from the role, groups, tiers, motif and
  order `patterns.txt` lists; any tempo, meter, key or seed but the one; a
  document's `[[song]]`; MIDI and the rip.
- `melody_gen` is listed as registered, before any render: its own render
  rewrites its lead (Tests, above), and the song starts it on what that left.
- The listings are the same on amd64 and 386; 46 of the snapshot's 66 renders
  hash differently there, their levels the same to the hundredth of a dB.
  Compare snapshots taken on one platform.
- On arm64, where Go fuses a multiply and an add, no render hashes as on amd64;
  `qemu-aarch64-static` runs that snapshot in a container in minutes. vmath
  v0.5.0's table, amd64's entries written out, moved 14 renders there, the
  stand-in's sounds and its drum patterns, their levels the same to the
  hundredth of a dB, and none on amd64. v0.7.0's table and `SinLerp`, all this
  module calls of it, are v0.5.0's: what it made faster moves nothing here.
- A rewrite of a bank's macros is checked below the engine too: both files
  parsed and expanded (`macro.Set.Define`, `Expand`) to trees
  `reflect.DeepEqual` holds equal. What an expansion spends of the budget is
  its `macro.Budget`'s `Spent` after `ExpandIn`: 73,806 for the music of vif's
  bank and 116 for its sfx.

## Render speed

- A render that may move only within a bound (a table's sine, a carried fall) is
  held against main sample by sample, since the snapshot's hashes move with any
  last bit: a scratch program, built twice with its `go.mod` replacing the
  module by each checkout, renders in one order every take of the kit at each
  velocity, the stand-in sfx, random struck sounds, every bank voice at each key
  and four velocities, gene voices of each wave and the snapshot's patterns and
  song; one build writes them, the other reads them back and prints each
  render's largest difference over its peak.
- A sine read from vmath's table (`SinLerp`) is an output, never a recursion's
  coefficient: its sine and cosine at one angle make a phasor of length
  sqrt(1+r²), up to 5e-6 over one, so a rotation, a resonator or a filter built
  on them grows or rings off its pitch. Glides, biquads and a modal bank's
  partials keep `math.Sincos`, `math.Exp` and their like.
- A clip's knee jumps a third of its peak (x - x³/3 is 2/3 at one, where the
  clip holds one), so the least change upstream of a clip can move a sample
  across it that far: a sine fed to a clip moved samples by 0.33 of peak in
  three takes of six until a clipped sound kept `math.Sin` (`liftOf`).
- A value carried from sample to sample through a method on a pointer stays in
  memory: a fall carried in a struct of its own, stepped by a pointer method,
  took 3.1 ns a sample, one carried in the caller's local (`fall.at`) 1.4 ns,
  `math.Exp` 8.3. A loop that stores through `v.slice[i]` loads `v`'s slice
  headers again each turn and checks every index: the modal bank's loop ran 2.9
  times as fast on locals cut to one length.
- A table tanh (a point every 1/64 to 12, a cubic with tanh's own slopes, within
  7e-10 of `math.Tanh`, 1.6 times as fast in a loop of its own) made the pad and
  the lead no faster: in `Sample` the drive's tanh is not what holds a sample
  back.
- An idle voice costs what asking it costs: every sample of every player asked
  its 16 tonal voices and 16 drum voices whether they sound, a load each from a
  struct of its own, and that was 23% of the snapshot's renders: 1,085 ms of one
  core, and 832 where a sample asks the sounding ones alone (`PatternPlayer.gather`).
  Those are added up in the pools' order, or the sum's last bits move.
- What a loop of butterflies costs beside its arithmetic is slicing: a pass of
  blocks of four through the general loop took a tenth of a transform more than
  one over `*[4]float64`, and a butterfly in a function of its own is not inlined
  (cost 151 of a budget of 80). `-gcflags=-d=ssa/check_bce/debug=1` says which
  bounds are still checked.
- A sum carried in one accumulator waits for each add: the resampler's 31 taps ran
  44.1 to 22.05 kHz nine times as fast on a fast core, twelve on a small one, with
  four samples out side by side and those a whole ratio passes over left out, each
  sum still tap by tap and so the same bits.
- A rip read the bank's cymbal anew for each recording, its takes rendered and its
  spectra taken: a fifth of a rip from kept frames, until one reading was kept a
  sound (`bankCymbals`). With the resampler, 17 minutes of recordings ripped from
  their frames take 16.6 s of a fast core where they took 21.5.
- A micro-benchmark that multiplies one buffer in place again and again reaches
  subnormals, and the modal loop ran 31 times slower on them: copy a fresh
  buffer each turn, or turn a phasor of length one. The bank's modal notes,
  held 8 s at every sixth key, reached none.

## The mixer

- A mixer holds every buffer from `NewMixer`, so a test steps it a period at a
  time with no goroutine and no clock (`handMixer`, then `renderTick`), on a
  nil kit's default voice. `PlayBuffer`'s command reads no clock where `Play`'s
  dampens by the wall time since the last, so a stepped score plays its sfx as
  buffers.
- The snapshot never reaches the mixer, so a change that must not move what it
  writes is held by a scratch test put in a worktree of main and in the branch:
  the instruments read from `bank/*.toml` and the stand-in from
  `bank/snapshot/testdata/*.toml`, a mixer stepped through music, sfx, a tier
  and a tempo change, a pause, a mute and a stop, and the sha256 printed of the
  stream, the music recording, a WAV sink's file, `RenderMusic`,
  `RenderTimeline`, `RenderBars` and `WriteWAV`. Only how each tree steps its
  mixer differs between the two copies; the engine's own loop is the same
  buffers every run while every command is queued before `Start`.
- The limiter holds a peak to `LimiterCeiling` over `limRel` to the look-ahead
  and one, 0.9167: the follower starts its release as the peak passes, may sit
  one step under a plateau, and the gain follows the rising target at once.
- A byte-for-byte test is proven by a mutation that moves bytes: 1e-12 off a
  gain moves no 16-bit sample in two seconds, 1e-3 does. `go test -overlay`
  compiles the mutated file in place of the tree's.
- Two tones of one level read one envelope, yet a limiter following one ear
  alone lets the other through once music plays under them, as the ears' peaks
  then fall on different samples: test the limiter's two ears over music.
- A drone repeats its take whole, so a test's tone holds whole cycles in the
  take (`droneTone`: a multiple of 4 Hz in a quarter second): 330 Hz read 2 Hz
  flat at two thirds its level, each repeat a half-cycle seam of the test's own.
- **A slowed sound is judged by finding its strikes again** (`findStrikes` over
  the deck's output): as many as in the sound, each on its time over the speed,
  the first 14 ms the recording's own to the sample at some lag, and the 30 ms
  before no louder than the sound's. A strike placed late by d is heard d over
  the speed early, so 30 frames of a coarse cell were 5 ms at an eighth. Measured
  over the bank's kit at 110 bpm with and without a piano: 56 of 56 at a half and
  an eighth. Its spectrogram shows noise that rings as level lines
  (`ffmpeg -lavfi showspectrumpic`).
- A bin at 0 Hz or half the rate turned by anything but a sign puts one ear in the
  other, where both are carried in one transform.
- On js Go hands its one thread to the page's event loop only while every
  goroutine waits: `runtime.Gosched` passes it among goroutines, never to the
  page, so a goroutine that renders without sleeping holds back a fetch's reply
  and every message from the page until it ends. A render behind `Start` sleeps
  a millisecond every `renderSlice`.

## vif's music

- A pattern of vif's bank names the model's five voices only: `LoadPatternsTOML` resolves
  each track's instrument as it parses, before any embedder registers the
  bank's voices, so one that names a voice `voices.toml` adds fails as an
  unknown instrument ([todo](todo.md#give-a-pattern-what-vifs-music-could-not-name)).
- The draw is rendered offline from a scratch test in the root package, as no
  exported call holds a group at a tier: the music read from a vif checkout's
  `internal/asset/audio/bank/music.toml` and the instruments from `bank/*.toml`
  on disk (the package cannot import `bank`), `NewSequencer` on a kit from
  `buildKit`, `arr = buildArrangement()`, `setGroup(g)`, `SetIntensity`, then
  `Generate` a bar at a time, the slots' `activeID` read after each. Four
  phrases is a group's whole hold; a slot alone is the same run with the
  others' `muted` and `quiet` set, which leaves the rng's draws where they were.
- The rhythm slot reaches the limiter's ceiling alone: a kick and a snare both
  peak in their first millisecond with the same sign and stay near it for 20
  ms, so a four-on-the-floor backbeat sums them. Read a mix change over every
  rhythm, melody and bass of a tier's pools together and under each fill, not
  over one draw; the parent bank's loudest set read +4.0 dBFS.
- A track masked out consumes none of the step rng, so a track rendered alone
  is humanized otherwise than in its pattern and its samples do not sum to
  the mix's: take a peak apart by slots (muted), not by tracks.
- An A-weighted RMS reads a sparse line at its rests: a piano tone a bar
  measured 5 dB under the pad it plainly sits over. Read a line against its
  layers at the level its loudest tenth of 50 ms frames reaches.
- Two moving parts in one register read as two melodies on top of each other,
  most at the high tiers' tempos, and a figure 5 dB under a line is one of
  them: a melody pattern holds one line, and what moves under it sits an octave
  below and some 12 dB down, read as the line is. A pitched fill does the same
  for a bar, since the melody rests under a fill only before a move.
- A uniform draw looks even across runs and uneven inside one. Read the draw
  by simulating a conductor over a few hundred seeds, not by a held tier: step
  the transport without rendering (the bar line's calls in `Generate`'s order,
  a retiring player's gain falling by the step) under a tier tracker and a
  tempo slew, and read each run's least and most heard group, the moves
  straight back, and the bars with no melody.
- A chord-following track is transposed whole, so the same steps sit a sixth
  higher on the VI than on the tonic: a pluck arpeggio that reads E4 to G5 on
  the tonic reached A6 on the VII. The bank writes a four-bar phrase's last two
  bars an octave down above the bass, and a glide on such a track must be an
  interval every chord shares: an octave, a fifth, a fourth, or the fourth up
  to the fifth, the one whole tone all three triads hold.
- A group plays at every tier's tempo, 115 to 188 bpm: a line read off a loop
  at 96 rolls at 174 and 188, its notes as little as 0.08 s apart. Hold a
  dense line to the tiers nearest its loop's tempo.
- A drum's velocity picks its layer as well as its gain: a beat's velocities
  times 0.7 lowered its RMS 4.0 to 4.3 dB, not the factor's 3.1, a hit at 0.9
  landing on the 0.65 layer.
- A save folds a lane to one `Drum` or `Line` and writes `late`, `bend`,
  `bend_at` and `prob` as arrays the lane's length when one step sets them: a
  bass line with one glide carries 48 zeros. It costs text, not the expansion
  budget (73,806 of 262,144 values for the bank).

## The save

- vif commits its bank's `music.toml` and `sfx.toml` as a save writes them
  (its `TestBankIsAsASaveWritesIt`, with `-resave`), so a save of either moves
  only what was edited; `bank`'s `drums.toml` and `voices.toml` define no macros
  and stay as written by hand. The stand-in's two are cut from vif's by a save,
  and no test here holds them to it.
- A save loses a comment inside an entry, the comment of an entry the session
  renamed or removed, and an entry's layout: keys come back sorted and each
  layer, filter and source a block (`sfx.toml` went from 304 lines to 645). An
  invocation that expands to several entries comes back as those entries, each
  folded alone, and the comment above it goes: a comment follows the one entry
  its table expands to, by name, and a table of several or none has no such.
- The check decodes before validation (`loadPatternSpecFile`,
  `decodeSpecFile`): a session may hold an entry no loader would keep, and it
  is saved as `Marshal` writes it. `LoadSoundsTOML` would refuse `include` and
  drop what does not validate.
- Each entry is folded alone, so its text follows from itself and the macros
  and an edit moves no other entry. One `Fold` of the whole tree gives the bank
  the same folds 3 ms sooner (12.3 for 15.4 ms on `music.toml`), but writes a
  run of entries an array macro expands to as one element, which no longer
  pairs with the entries.
- `Document.Bytes` is the caller's slice until an edit: the save appends to a
  clipped frame. `macro.Set.Define` leaves the tree it is given and keeps a
  copy of its `[macros]`, so the save defines from the document's own tree.
- A comment group is the side's that fewer blank lines part it from, the one
  below on a tie (toml's README), and a save writes one blank line above each
  entry. So of the comments that end what stays of a source under a blank line
  (`ending`), those that end the source too closed the file and go below the
  entries, where they stay the file's last; the others stand above the entries
  and are the first entry's from then on. Each run of blank lines above or
  among either is cut to one, which is what a later save would make of them,
  so the first save is a fixed point. A source of comments alone has a head
  and no close. toml has no multi-line strings, so a line that opens with `#`
  outside a statement is a comment.
- `PatternSpecFile.Pattern` has no `omitempty`, so songs alone marshal under
  `pattern = []`: the save sets it as it sets `include`, or a source with
  nothing of its own would not come back as `MarshalPatternFile` writes it.

## Voices and strings

- A string or modal voice ignores the ADSR's decay and sustain, yet the shipped
  ones keep `sustain = 1`: stapes' augmented corpus swaps a voice's wave a third of
  the time and keeps its genes, and an unset sustain reads as the gene's floor,
  so the swapped oscillator would fall silent within 5 ms.
- Levels re a note's peak and a mel distance are both blind to how loud a voice
  is: a bass fit went to a 50 Hz cutoff at Q 0.1, its notes 20 dB down, and
  scored best. Hold a fit's first half second RMS to main's (`RenderNote` over
  a few notes and velocities) before shipping it.
- Read a voice of detuned oscillators at several keys an octave: a beat of a hertz
  or less moves one note's level at one moment by 5 dB either way, more than a fit
  gains. Two sets of keys must share their middle, or a decay that tracks the key
  reads their distance as noise.
- Contact noise (`knock`) falls by only 6 dB an octave from 2 kHz: on the bass, whose
  low notes have no partial up there, it was heard as a hiss at every start at 0.15
  and still at 0.03. Judge one on a voice's lowest notes, not its middle ones.
- A voice's genes hold a `ring` of 4 s at most though a document may state 10: a
  longer one plays as written from the bank and as 4 wherever a voice passes through
  `Genes`.
- A modal voice's two strings cancel a partial when the beat leaves them half a
  cycle apart where the slower overtakes the faster: with the piano's genes
  that took the fundamental out of B4 to E5 within half a second, and a refit
  moved the band (D5 to A5) rather than closing it. `excite` now holds the
  hand-over to a quarter cycle. Iowa's notes have such dips (C5 -29 dB at 0.5
  s), one note at a time, never a band.
- Read a decay after a high-pass: a delay line's burst holds a mean that rings
  at the loop's loss alone, so the old string's RMS read a 1.45 s T60 at C7
  where its fundamental fell 60 dB in 0.24 s.
- `PatternPlayer.TriggerNoteMIDI` stamps a voice's serial after `Trigger`, so a
  note seeded by its serial in `Trigger` reads the slot's previous note's:
  still a replay's same, and different for two notes of one pitch.
- Audacity's Pluck is Nyquist's `snd-pluck` (`tran/pluck.alg`, after M4C's
  Pluck.t). GitHub outside the session's repositories is refused; the
  SourceForge Nyquist tree and `sources.debian.org` serve it.
- A string's glide retuned every 16 samples buzzed (14 dB more energy above
  10 kHz than one retuned every sample), and its all-pass's state carried over
  a whole-sample step of the line rang near Nyquist (a bend down an octave read
  15 dB brighter than the unbent note). The line retunes every sample and
  `rejoin` rebuilds its filters' state at each step, which reads the same as
  rebuilding it every sample. Read a glide's artifacts as each 5 ms frame's third
  difference over its energy, beside the unbent note's.
- **A voice-like trait that is not a gene rides beside the genes, not in them.**
  Vibrato and a vowel's formants went on `VoiceDef` as plain fields, kept by the
  augmentation after `VoiceFromGenes`, rather than as new genes: a gene changes
  the frame model's voice head and every shipped weight file's shape, and the
  fit would search a space the recording rarely needs. Add a gene when a corpus
  with the trait has trained and the fit wants it, not before.

## Recordings to measure against

- Real notes to measure a voice against reach a cloud container: the University
  of Iowa's MIS samples (`theremin.music.uiowa.edu`, free for any use) hold one
  piano note a file at pp, mf and ff, and runs of guitar and pizzicato double
  bass; `ffmpeg -ac 1 -c:a pcm_f32le` makes the WAV `ReadWAV` takes. Their mf
  piano falls 15 to 25 dB in a note's first second from C3 up.
- Iowa's pizzicato double bass comes as runs, one string a file, edited to
  digital silence between notes: cut a note at an onset whose peak is within
  22 dB of the run's (fainter ones are the string's buzz) and end it at its
  first 50 ms under an RMS of 1e-5, or its level reads -240 dB at 3 s.
- Recorded drum one-shots free for any use reach a cloud container: Freesound's
  sound pages serve an HQ MP3 preview without a login (`cdn.freesound.org/previews/
  .../<id>_<user>-hq.mp3`), each page naming its license by its "Go to the full
  license text" link (filter searches with `f=license:"Creative Commons 0"`); the
  CC0 Sonor kick set holds one head at six pressures, and Iowa's MIS has a hihat
  at pp, mf and ff by tip and shoulder. Previews stop near 16 kHz: read every
  figure under it, the kit's too.
- GuitarSet's JAMS files (beats, downbeats and notes of solo guitar) reach a
  cloud container as mirdata's test resource, one file cut short:
  `cdn.jsdelivr.net/gh/mir-dataset-loaders/mirdata@master/tests/resources/mir_datasets/guitarset/annotation/03_BN3-119-G_solo.jams`.
  Its `pitch_contour` holds its data as arrays by field, `beat_position` as a
  list of observations, so a reader decodes `data` by namespace.
- A spectrum of a one-shot under a Hann window reads its attack at nothing: the
  window is near zero where the hit starts, so a click or a stick vanished from
  the band shares. Start the segment a millisecond before the onset and taper
  only its end. Weigh a stroke-to-stroke spread by each band's energy, or a short
  noise's quiet bands differ by 10 dB between two takes alike to the ear.

## MIDI

- A MIDI note-off names no note: `ReadMIDI` ends the earliest sounding note of
  its channel and pitch, so a note nested inside a longer one of its pitch reads
  back with the two ends exchanged. A rip's line never holds such a pair; a file
  from a sequencer can. `pip install --user mido` reads a written file for a
  check from outside the package (`mido.MidiFile(path).tracks`).
- A score's notes quantize on its ticks, not its seconds: the grid's `place`
  sizes a note by the mean step over every bar, so under a tempo change a
  quarter in seconds read as eleven steps where the file holds eight.
  `MIDIScore.Rip` converts seconds back to ticks (`ticks`) for the grid and the
  beats to seconds after it.
- The MIDI writers cut a note where its key sounds again in the same track
  (`WriteSongMIDI`'s `held`), since the reader pairs a note-off with the earliest
  note: a long pattern note under a short one of its pitch would read back with
  the lengths exchanged. Changing the reader to pair the latest instead would
  move every transcript read so far (stapes' `truth` and `corpus <dir> from`).
- `readMIDITrack` keeps a channel's bend per track, so the reader cannot hear two
  tracks that share a channel's bend, as a player does: a test of the writers'
  channels reads them from `MIDIScore.parts`.
- `ReadMIDI`'s hits are the kick, snare and hihat only (`midiDrum(key,
  InstrClap)`), the drum channel's other keys `Struck`; `MIDIScore.Song` reads
  the clap too (`InstrClap+1`). A clap in a test file is a hit for a song, not
  for a transcript. `firstBar` reads a signature that holds exactly one bar
  before the next as a pickup, so a 3/4 bar ahead of 6/8 gives `Meter` 6/8.

## The analysis

- The rip's spectrogram frames are centered, so every onset reads about two frames
  (23 ms) early in every band alike; the beat grid and the events share the bias,
  and the sixteenth quantization cancels it. Do not correct one without the other.
- The default drum rules were set from the band shares a scratch test printed for
  the rendered loop's hits (a kick's rise under 100 Hz was 0.09 to 0.19 of its
  rise, a hat's above 5 kHz 0.45, a snare's noise above 5 kHz 0.15 to 0.21):
  print them again before moving a threshold, and expect a bass note's attack to
  read as a kick.
- A long analysis window reads an onset early by about a quarter of the
  window: the bass's notes from the 4×2048 window started a step before the
  grid said, and lagging its rows made them start late instead. Multiply the
  long window's salience by the short window's (their geometric mean) so the
  short one keeps the timing and the long one the pitch; and give a pinned
  grid the two-frame lead the beat tracker already has, or a note on the beat
  lands on the step before.
- A bass that wobbles between two semitones leaks its octave into the melody
  register on the frames the cancellation picks the other bin: cancel the
  partials of the strongest bass pitch and of a neighbor within two semitones
  at seventy per cent of it, and the ghosts go while a clean render's melody
  keeps its score.
- A sustained pad changes the key the chroma votes for, and a note the key
  lacks snaps to its neighbor: a melody score that falls when a pad is added
  may be the key, not the pitch paths. Read the rip's root before blaming the
  tracker.
- A second voice in a register is found by masking the first path's notes with
  their partials (the octave, the twelfth, the double octave and the seventeenth
  and nineteenth, a semitone either side) before the path runs again; masking
  the fundamental alone finds the octave ghost. The gate is relative to the first
  path's mean note strength, so a clean render's second pass yields nothing.
- A recording need not sit at A440, and one tuned between two semitones puts
  every pitch between two salience rows, which reads as semitone wobble (a note
  and its neighbor taking turns), chopped sustains and a wrong scale. Measure
  the tuning (a histogram of spectral peaks' offsets from the nearest semitone,
  what `tuning` does) before blaming the tracker; the front end reads it first,
  and since a render is in tune, a bench of renders cannot see this failure.
- The first full bar is not where the music starts: a grid from the first bar
  line drops a phrase that opens before it. A pickup bar is extrapolated when a
  note or a hit leads in by more than half a step; a render's silence before bar
  0 opens none, so the corpus reads the same. `Downbeat` is negative then,
  `progression` reads no frame before zero, and `CompareRips` skips the pickup
  bar against a truth without one.
- **What is heard at the start keeps its nearest step, stated at 0.** A pickup
  step before frame 0 can hold a note as well as a hit, the hit alone meeting
  `WriteMIDI`'s refusal. Moved to the first step after the start, an event can
  sit past half a step from where it was heard and a hit on the recording's
  first step go unmatched; stated at 0 (`stepAt`), the rip's bars do not change.
- **A step is stated up to half a frame off where `at` rounds onto it.** `at`
  cuts a bar's span evenly and `stepAt` reads its rounded beats, so an event can
  lie past half a step from its frame by up to half a frame: count a quantized
  event's distance with that slack.
- **The present decoder lays no pickup line a frame or two before the start.**
  Its tracker reaches back to within half a beat of frame 0 and the first line
  falls on that pulse; the joint path starts on the first beat heard, so heads
  that leave the first line unheard (`startFrames`) give it a pickup at -1 or -2.
  The present decoder meets the fault where a beat falls a frame before frame 0.
- **A step on the start between two beats sums a hair either side of 0.** A
  score's tempo map puts a sixteenth's pickup's first tick at -5.6e-17 s at 13 of
  121 tempos, which `WriteMIDI` refuses, where the decoders' whole-frame beats in
  the sequencer's range never do: the floor is in seconds, not in frames.
- **The grid's edges were where the bars lost what the heads heard.** A loop
  that ends part-way into a bar left its hits past the last line, which the joint
  path laid only within half a beat past the frames, and one that opens on a hit
  left it a frame or two before the first line, which that path centers on its
  beat. `pickup` and `closing` lay both ends, a beat the head marks heard as a hit
  is, and with trained models the bars read better so ([stapes' agent
  notes](https://github.com/lixenwraith/stapes/blob/main/doc/agent-notes.md#training-rounds)).
- **A recording cut mid-sound clicks on its last frames**, an onset the analysis
  hears there; a stream's joint path, whose last line fell three frames before
  the offline one's, opened a bar for it, so `closing` leaves the last half
  window out. A beat on the last line is the last bar's end and opens none.
- **The grid's edges move the bars and nothing else**: a digest of each rip's
  `Notes`, `Tuning` and `Strikes` alone holds through a change to them, where one
  of the whole rip moves.
- The pitch paths start late against the onsets the beats sit on: the median
  phase of the notes is taken out before quantizing. Under that sharper grid the
  second pass's fragments cost the pad test's melody two hundredths against the
  solo pass, so that guard allows five.
- The first and second pitch paths swap roles on a held dyad: the louder note
  changes hands from frame to frame, so each path hears a trill where the
  music holds a chord, and two fitted voices play it as two instruments
  alternating. Hence `streams` parts both paths' notes into lines anew.
- The sequencer's range is 80 to 200 bpm and the tempo decoder folds into it, so
  a piece played under 80 reads at twice its tempo while the same piece sped
  past 80 reads at its own: one piece on two metrical levels. A `Grid` with a
  negative downbeat pins the tempo alone, so two such rips can be put on one
  level.
- `RipNote.Bright` on the test loop's lead through its 2.5 kHz low-pass reads
  0.97 on a sine, 0.73 on a square and 0.49 on a saw (an unfiltered saw's six
  partials give 0.41). A melody note at the bass's octave, twelfth or double
  octave is `RipUnmeasured`: the loop's root and fifth over the bass's leave a
  quarter of its melody-register notes so. A concurrent note counts on a frame
  while it sounds anywhere under the window (eight frames either side); counted
  only on its own frames, the edge frames read the fifth's fundamental through
  the bass's partial and gave it a value up to 20% low.
- A `Ripper` of zero parameters hangs: zero costs let the pitch path jump every
  frame and the tempo prior degenerate. `Samples` and `Hear` take the defaults
  for the zero value now; a scratch tool that forgot `DefaultRipParams` ran
  for ten minutes on a twelve-second clip.
- The beat tracker can lock onto six sixteenths, reading a fast 4/4 render of
  the bank's patterns at two thirds of its tempo. Its eighths fall on the
  tracked beat's thirds, so the meter's `thirds` check reads those beats as
  dotted quarters and the 4/4 reading at three halves restores the tempo; rerun
  the bank's 4/4 renders after any change to how the thirds are weighed.
- A truth mapped into a recording through matched notes (`Agreement.At`) strays
  in a ritardando where matches are sparse when each map point takes the median
  offset of the matches around it: that is right only at the given's own tempo,
  and at another a point moves by the difference times the distance to its
  median match, furthest where matches are sparse and at the ends. The map lies
  on a steady tempo and follows a sparse line slowing to 0.7 within 70 ms; grade
  a bar decoder on a render whose bars it knows (`RenderBars` with a tempo per
  bar).
- A tracker whose tempo is a state (an interval scored against the one before)
  does not follow a ritardando in sixteenth runs: every sixteenth is as good a
  beat as every other, so bridging costs no onset, and on dense guitar it
  wanders toward the note rate. The fixed-period tracker stays; a bar of one
  or two pulses more or fewer in the bar path absorbs what it inserts.
- A chroma-change cue read over a candidate's own bar favors shorter bars,
  since adjacent short spans always differ more: 3/4 scored over 4/4 on every
  strummed 4/4 comp until the span was four tracked beats for every reading. A
  bass-accent cue (a bass note on the line against the bar's other sixteenths)
  peaks at wrong phases on guitar solos and comps, yet without it a played piano
  piece's lines can go; it rides at half weight.
- The bar line on a pulse grid finer than the beat may sit on an off-beat
  pulse; the beat-class cue (how much a pulse's class, a tracked beat apart,
  stands out in onset over the pulses around it) keeps it on the beat without
  forbidding a slip.
- A bass accent counted over two bars as well as one hears 3/4 in a half-note
  bass in 4/4: its notes fall on every line six beats apart as on every line
  eight apart, with fewer pulses between to dilute them. `accent` counts one bar.
- The repetition cue (`repeats`) compares each sixteenth's chroma and onset at a
  reading's lags, not the transcript's events: event matches favor the shorter
  bar's nearer lags on music that never repeats, and a bar's distance to its
  nearest other bar ties on a loop, whose bars in another meter repeat too,
  three bars on.
- `CompareRips` grades notes within the bar, so a rip read in the right meter
  but with its line a beat off loses its melody or bass, while a wrong meter
  whose line falls on the first beat keeps them. stapes' generated 3/4 beats
  (kick on one, snares on two and three) are heard as a kick on every beat and a
  snare on one, so a gain in their bars can come with a loss in their notes.
- A meter or grid change is held to 4/4 by hashing what it must not move, before
  and after: renders, the drawn music `Generate` plays with tiers and tempo
  moving, rips of the renders with their documents and MIDI bytes, and the
  project's recordings' rips. `%+v` of a struct holding pointers hashes
  addresses: hash `MarshalPatternFile`'s document instead. `Rip.Notes` is the
  transcript before the grid, so it hashes the same when only the bars move.

- **A tempo's lag under the search's bound is halved against its double.** The
  prior scores a lag under 21 frames at about half its double's, and a
  periodic signal repeats as much at both, so nothing steady is ever read
  there: a test of the bound needs a figure whose spacing repeats once or
  twice and stops, three notes on a slow pulse
  (`TestTempoReadsNoLagFasterThan240BPM`). `60/240/f.Hop` divided two integer
  constants first: write such a bound as `60/(240*f.Hop)`. The search from lag
  0 it replaced never returned on onsets farther apart than its slowest lag:
  lag 0 won and the fold doubled an infinite tempo.
- **A reading of heard beats counts the meter's own.** With the heads a bar is
  `Meter.Beats()` tracked beats of `Meter.Beat()` steps, so 6/8 is six eighths
  and parts from 3/4 by its lines; the cues' readings count quarters, where
  6/8 is only a name for 3/4's bar. A tempo the listener gives is a quarter's
  either way (`heardReadings`' `given`), and then 3/4 and 6/8 are one bar: a
  score averaged over 6/8's twice as many pulses took every waltz, so only the
  beat head, marking the quarters or their halves, parts them.
- **A head is read by its level, summed by place, beside the cues.** Ranks lose
  on trained heads: a rank within each bar counts a quiet bar's noise as a full
  vote, and ranks of the beat head's spans (`level`, gone) took eighths it marks
  lower than its quarters for the beat. Summed log-odds stay out too, as they
  read a quiet head as a word against its lines: the sum is of posteriors, as a
  ratio to the mean beat's, added to the cues' bar scores, and the meter takes
  the cues' margins, which keep a waltz from 6/8's every other line. A heard
  bar's score leaves the comb out (6/8's steps over heard beats are eighths,
  4/4's sixteenths, and a coarser grid's mean onset is higher) and counts the
  head at every line, the last bar's end too, or one bar reads 3/4 and 4/4
  alike; but not at a beat on the recording's last frames, which the head has
  not heard: on a four-bar loop that silent fifth line took a fifth off the
  right place's sum.
- **A trained downbeat head can mark the half bar as it marks the line**, so
  every line of a six-beat bar falls on a mark as every line of four does, and
  the longer bar, fewer lines and more places for them, has the higher best
  place by chance: six beats need the head at their lines over four's
  (`meter_head`). A test of it writes the half bar's marks too, and the marks
  six beats apart highest; a head marking every fourth beat alone never failed.
- **A longer reading's phase can leave out a low line.** Each reading takes
  the phase that scores best over the whole recording, and a longer bar has
  more phases and fewer lines: on a four-bar 6/8 whose head marks every line
  but the first (heard late), twelve eighths took a one-bar phase that skipped
  it and stood 1.6 mean beats over 6/8, which must keep it. Weigh a bar of two
  of the shorter's against the shorter's lines along the same stretch
  (`standsOver`), not each reading's own lines (`head`), which favor fewer.
- **Count a reading of more beats on loops of every meter.** Twelve heard
  eighths took 5/4 and 4/4 loops over their heard quarters, three bars of
  theirs to one of its, at half the tempo (5/4's tempo 17 of 19 to 6) while
  lifting 12/8's bars, so three or more of the best's bars are never read.
- **The cues' path leans on the recording's start, the heads' reading on
  nothing.** The path sums its bars, so one from the first pulse that fits a bar
  more wins, which gives it the bars of loops that start on a bar line where the
  heads' mean by place has no such lean. Do not read that gap as the head's, nor
  close it by a lean a live rip lacks.
- **A bar decoder is iterated on dumped frames.** A scratch program dumps a
  set's frames once (`ripmodels.Load`, `Ripper.Hear`, gob), and a scratch test
  in the package keeps each recording's events (`Ripper.events`: hits, key,
  notes) beside the fields the bars read (`Flux`, `Onset`, both chromas, the two
  heads): `Ripper.grid` over them grades the set without ripping it again, by
  `MatchBars`' `Same` and 0.8 of the downbeats, against a base that must
  reproduce the count the rips give.
- **A head written by hand marks every beat alike**, so its beat and its half
  tie on the comb and the prior parts them: a test's beats run 85 to 170 a
  minute, the eighths marked low (at 0.3 of the quarters 70 reads as 140). A
  rendered loop at 136 has a 38-frame beat, so `every`'s whole-frame step
  holds; at 120 a bar is 172.3 frames and twelve bars drift off it. Its marks
  sit `ripOnsetLead` frames early (`heardLoop`), so the first beat's falls
  before the recording and is not written: a place that needs the first
  line's mark to win does not.
- **A trained beat head marks strong beats over weak ones**, so its
  repetition peaks at the beat's pairs as often as at the beat, and only the
  prior parts them on guitar. Count a tempo change on the GuitarSet players
  the frame model trained on apart from those it did not: the first read
  right under nearly any decoder that follows the head. `finest` cuts by the head between the tracked
  beats; its halves stop at 240 a minute because past it a guitar's eighths,
  marked at about half its quarters, are taken.
- **A joint path's meters are told by the lines one has and another lacks, so
  a miss and a half-bar mark tip them both ways.** On four-bar loops a missed
  first line costs 4/4 more than a 12/8 at half its tempo, whose one line takes
  the best mark, and a half bar marked over `joint_line` gains 2/4 a line a bar.
  A margin over 4/4 (`joint_margin`) holds both; scaling the downbeat head's word
  against it moved the margin's meaning instead. Both were seen on labels spoiled
  to the trained F1s in the heads' place, so on the decoder alone.
- **Heads written as the trainer's targets are plateaus**, a frame either side
  at one, so a decoder that keeps the first of equal frames puts each beat a
  frame early, two where it reads the head's highest within a frame: the joint
  path centers each beat on the frames the head holds its peak on (`center`).
  The strikes and releases keep a plateau's last frame (`peaks`), a frame late,
  and `pickHits` a hit's first: inside the matchers' windows, but a sound gone
  from its first cell within two frames no longer sounds where its strike is read.
- **A tempo counted against a loop's `bpm` counts its drift.** Seven loops in
  ten of stapes' corpus drift, three in ten slowing or quickening to 3 to 8% by
  their end, and a label's `bpm` is the first bar's, so a rip right on the tempo
  its loop plays can read wrong against it. Count both, and the bar, which drift
  leaves alone.
- **A change that must not move the rip is held by a digest of rips.** A scratch
  program: every WAV of a rendered corpus (stapes' `corpus <dir> 48 8 aug
  meters`) ripped through the analysis and through random weights of `FrameSpec`
  cut to the heads before the change, offline and streamed, each rip's JSON
  hashed. Runs of its rips through the analysis give one digest each, as do runs
  through random weights of `FrameSpec` cut to ten heads (`NewRandom` seed 1),
  so a differing line is the change's.

## The matched kit

- A drum's tone picks the quarter of its hits with the least power before
  them. A zero-phase `eq` rings ahead of a hit into a render's silence, so the
  same hits rendered plain and through an eq can pick different hits, whose
  variants differ by 10 dB in the bands the drum barely fills: compare the
  bands within 15 dB of the drum's strongest, as `TestToneReadsBackAnEQ` does.
- The analysis front end places a drum hit about three frames early, and a tone
  read there takes the hit's attack as the sound before it (a bank beat ripped
  back read +8..+13 dB curves); `hitStarts` moves each hit to where the sound
  rises, on the recording and on the kit's render alike, the balance's renders
  too, since a zero-phase eq moves the rise.
- A level taken to dB and back is not the level: `x * 10^(-20*log10(x)/20)`
  is one for two norms in three, an ulp or two under for a fifth and over for
  a tenth, which a sound's check refuses. Divide by the norm itself.
- `aWeight` is the analog curve through the bilinear transform: at 44.1 kHz it
  reads 10 kHz at -4.0 dB where the standard has -2.5 (-22 at 22.05 kHz), and
  prewarping its poles is unstable under a 24.4 kHz rate. A matched kit's
  balance reads both sides through it, so the bias cancels; elsewhere read
  levels near Nyquist with that in mind.

## A cymbal as heard

- **A rule that takes a name back is counted by the stroke, on both sides.** The
  rip gave a repeated cymbal to the hihat unless it lay in a steady run of eight or
  rang over the sound before it. A ride does neither: swing and fills cut its runs
  to two or three hits, and it rings into its own next stroke. Over ten lists of
  mixes it took eleven cymbals for each false one it stopped, and no lighter brake
  of fifteen paid either; the heads named 0.93 of the strokes right all the while.
- **One hit of the hihat's line can be two drums'.** A ride is played with the foot
  on the hihat: where both heads stand over the bar, on one hit of the line in
  fifteen, both were struck four times in five, and choosing the surer lost one of
  the two each time.
- **A hit within half a step is found, however far off it plays.** On the bars'
  steps 0.6 of the found hits lay within 20 ms of the stroke and on the frames they
  were heard on 0.97, where the share found moved by 0.02: read the distance too.
- **What takes a rip's drums away takes `Rip.Drums` too.** An embedder that clears
  the bars' drums where no drum plays (stapes' `dropDrums`) leaves `Hits` full else.
- **A note's treble leaks past the lobe left out.** `ringReader` leaves out
  the bins within 44 Hz of every harmonic of a note sounding over its reads,
  up to 11 kHz, but a Hann window's sidelobes fall only 31 dB: a 440 Hz note
  swelling fivefold at a hit read 1.7 dB with them left out and 14 dB without
  (`TestANoteHeldThroughAHitDoesNotMakeItRing`). A test's note louder than that
  against the hit needs a quieter floor, not a wider lobe.
- **A head that names a cymbal is asked where the cymbal's own head found one.** It
  strikes nothing: of the hits it calls a crash four in five are one, the rest rides or
  no cymbal by halves. It clears no false cymbal either: at a false one the surest of the
  three is over 8/9 in 0.53 of the cases and at a true one in 0.94, so a bar there drops
  two true cymbals for a false one.
- **The loudness reads each cymbal's registered sound, rendered every rip.**
  `bankCymbal` renders the takes of the sound a rip's cymbal plays, so a test
  with none registered moves no velocity, one with a stand-in moves by its
  level, and stapes, which registers the bank, pays 39 ms of one core a rip that
  keeps a cymbal. The keep (`Renders`) is the embedder's, so the rip cannot read it.
- **A sound's label is a claim to measure.** The bank's one cymbal was called a ride
  and lay nearly twice as far from a recorded ride as from a crash.
- **Takes of one sound differ in length** (`length_walk`), so a file of several cut
  into equal parts reads the later strokes from their middle: pad each first.
- **A sine side by side beats one sample after the other.** The plain recurrence was
  slower than the table (5.6 ns a sample for 3.3), each sample waiting for the last;
  eight interleaved run in 0.8.
- **A norm holds a take's peak, so lowering what made it raises the rest.**
  The cymbal's partials at a fifth left its peak where it was and raised its
  wash 0.6 to 0.8 dB over the first half second, 1.9 dB re peak at 50 ms.
- **Of two cymbals on one step** the louder velocity and the longer length win,
  the whole sound (0) over any cut.
- **Main's bits are checked with a digest that skips `Length`.** `RipHit` and
  `Step` gained the field, so `%v` and `reflect.DeepEqual` against main's
  differ on every rip. A reflective digest built in both trees, skipping
  `Length`, and `Drums` for the rest, held equal on twelve hand-built rips the
  notes, the kick's, snare's and toms' lanes, the hihat's and cymbal's steps
  together, every rip with no cymbal named, a stream's bars and a MIDI file
  read back.
- **A new field of `RipFrames` moves every print of a model** unless it is left out where
  no head fills it (`printed`): `Print` sums the frames' `%v` form, and a folder of kept
  frames refuses a front end that prints otherwise, as another build's.
- **A bar on how far the crash's head stands over the ride's does not pay.** Tried on
  522 mixes with 1,369 crashes: over by 0.05 it loses 13 crashes for 10 false ones, by
  0.5 130 for 49, and as a margin in log-odds no better. The head's own height tells a
  little more (over 0.9, 19 for 37). Either gives a hit another name and takes none
  away: a false crash is mostly a false ride after it.

## Struck sounds

- The rip's `MelFrames` (log1p of a hundred times the energy, the peak at one)
  hear little 30 dB under a hit's loudest: the bank's snare without its crack,
  or without its wires, moved a fit's distance by under 1e-4. `HitFrames`
  reads each cell in dB under the hit's loudest, 60 dB deep.
- A distance over a whole render lets a fit add frames of near silence to lower
  its mean (a noise decay went to its top, 351 frames); `HitFrames` reads
  `toneReach` frames from the rise, whatever the sound's length.
- A struck sound's distance has many basins: compass walks from 16 spread starts
  left the kick between 2.2 and 13 floors, one a 41 Hz body under a drive near
  its top, and CMA-ES from eight 2.4, so the bank's fit walks from 24. An
  evaluation costs as the sound is long: a decay at its 1 s top renders 7 s for
  the 0.2 s the frames read.
- What holding a gene costs moves as others are held (the kick's cost of
  `bursts` fell from 1.14 floors to 0.30 a round later, then rose to 3.6), so
  the procedure holds one gene a round and fits the rest again. Its rounds end
  on near-ties: rounding each median to three places, a move under 0.0005, held
  `metal` in the fourth round where the exact median holds `fall`, and left
  `fall` told apart.
- What a procedure drops is what its pieces and its reach can hear: the bank's
  drums, heard over 93 ms, would have held the body's decay at 21 ms, so no
  struck sound could ring. The genome ships whole; their reading is pinned.

## Front ends and fidelity

- A corpus and a bench render one pattern a part (`RenderMusic`), so they never
  change a slot's pattern at a bar line; the cut a changed bar line once made to
  ringing notes showed in songs alone. Count a song render's silent runs (5 ms
  frames under -80 dBFS, four or more, none touching an end) before blaming the
  rip's models for a gap.

- The rip's front end is a seam: `analysis` and `ripmodels` both fill `RipFrames`,
  and the decoders read nothing else, so a front end is checked by the frames it
  makes and the rip they give, as `ripmodels`' test does with an untrained model.
- The harmonic stack (`stacked`) is the features' bands shifted, no
  arithmetic, so it is the trainer's `PitchNet.stack` bit for bit on the same
  features. Dump `model.stack(x)` beside the outputs to tell the stack from the
  notes model.
- numpy's `mean` sums pairwise and Go in order, so a plane's mean in dB, and
  every band less it, can differ from the trainer's `features` in the last
  bits. Compare planes to rounding, as `TestTheTrainersFixtureHoldsTheseFrames`
  and the trainer's test of the fixture do, never a whole frame for equality.
- The fixture the trainer pins its port on (`ripmodels/testdata/frames.bin`) is
  this code's: a change to the band frames, the features or the stack rewrites
  it (`go test ./ripmodels -run TestTheTrainersFixture -update`), and stapes'
  trainer test must pass on it in the same pair of PRs. **A change to the band
  frames takes a new `RipLayout`**, or every weight file and corpus of the old
  number is read wrongly: `TestALayoutIsBoundToItsFrames` holds the fixture's
  band frames' sha256 beside the layout's number and fails on new frames under
  the old one. `-update` keeps the band frames' bits while this code reads them
  to rounding, since a 386 build or `GOAMD64=v3`'s fused multiply-adds move
  their last bits with no change to the code.
- **A head read through the ear is the trainer's `validation` line on the same
  takes.** The trainer reads its `--validate` corpus in windows of 512 frames, a
  frame model's reach (284 frames with the convolution's blocks) cut at each
  edge and a hit's mark an edge cuts counted on both sides. Through the ear over
  whole recordings, E-GMD's test third read every line and the kit's pieces
  within 0.005 of that line but the cymbal (0.730, 0.718), and cut into its
  windows the hits counted are its own to the hit. Its `held-out` line is other
  takes, the last loops of the corpus it trains on.
- **The sharp plane counts a low band's energy many times over.** A band's
  triangle reaches a bin either side at least, so under about 270 Hz the sharp
  plane's bands share bins, about twenty a bin at A0: a sum of linear energies
  over the planes is those bins, and under a held note it read a struck A0 two
  frames late where the mel frames read it on time. Read a rise in dB over the
  bands, as the models do (`TestAStruckLowNoteRisesWhereTheMelFramesDo`).
- The tests of every key and semitone pair are 263 recordings of 3.2 s, so a
  few frames' every window lies within each tone: in parallel subtests about
  40 s of a core, 10 s on four. One key alone: `-run 'TestEveryKey/21'`.
- A head trained with a positive weight w (`bce(..., pos_weight)` in
  `train.py`) scores a posterior p as wp/(wp + 1 - p): the strike head's
  (w 20) half-sure is 0.95 and the pitch head's (w 12) 0.92. Sweep a
  decoder's threshold on that scale against the truths; 0.5 floods.
- **The struck head peaks on the strike's own frame.** Of 1,607 strikes that stand
  alone in E-GMD train takes its highest frame is the label's at 1,016 and one after
  at 389, three frames over 8/9 at 1,006 and four at 454, its score 0.9995 in the
  median: `pickHits` needs no floor on it, and the picks' F1 by instant moves by
  0.006 from a bar of 0.5 to one of 0.96. One pick an instant tops out at 0.775 each
  strike to its own, as 39% of the labels' strikes lie within `OnsetGap` of the one
  before: a ceiling on the labels, no result.
- Under a pedal the pitch head's output sits at its ceiling for every ringing
  note, and it rises a few frames before a strike: a "was it sounding" test on
  the frames before a strike reads nearly every note as ringing. Ask the
  decoder's own state (a note still open) instead, and print a window's strikes
  and salience per pitch from a scratch test before moving a strike rule.
- The rip-back cannot judge the rip's own errors: a note misheard in the
  recording is misheard the same way in the render, so a search on it polishes
  the wrong transcript. `Fidelity` compares the render's frames with the
  recording's through one front end; a render a semitone sharp scores 0.56 in
  pitch against 1.0 for itself, with its onsets still at 1.0.
- Silence past a recording's ends is the rip's models' right guess: mirroring
  the recording past each end loses notes at an attack and adds extras where a
  cut falls mid-sound. A gate on the high band's level misses a soft attack (a
  bossa thumb), so it cannot choose the edges to mirror either.
- A render at A440 beside a recording tuned flat of it is heard as the same
  notes sharpened, "a stretched string", before any note is judged: the ear
  reads a tuning offset as timbre. Render, play and fit at the recording's
  tuning (`SongDef.Tuning`, `SetTuning`, `RenderNoteAt`); the rip reads it.
- A notes model's head of values a pitch is priced by what the frames keep:
  what plays each pitch is 3,960 floats a frame of the model's output, of which
  the frames keep 552 bytes. `Hear` holds a step's outputs, half a second, and
  lets them go; state what a new head keeps, and read a wide one at the cells
  that need it, as `appendVoices` does.
- What plays each pitch is checked against PyTorch as bytes as well as scores,
  on a notes model of perturbed weights: the cells kept a frame against
  `torch.argsort(pitch, descending=True, stable=True)[:12]`, each byte within a
  half of 255 times its share, no cell nor byte off and the scores within
  rounding. The measure reads the same at every frame, its head's weights being
  zero.
- A notes file with a head this audio does not know must still load in the
  last tag: `git worktree add <dir> origin/main`, a scratch module that
  replaces audio by it, `ripmodels.Load` and `Hear` on a second of a sine.
- The package's tests write the weights they read, from `FrameSpec` and
  `NotesSpec` as they stand, so a head renamed there passes them while every
  trained file is refused. A change that must leave the files alone is held the
  other way round: random weights of both specs (the sure row zeroed, as
  `exported` writes it) saved by a scratch module on main, loaded on the branch,
  each `RipFrames` from `Hear` and from an `Ear` in 50 ms blocks hashed as JSON.
- `RipNote` is compared with `==` (stapes' `truth` skips a note itself that
  way), so a slice field breaks a caller's build: what a note carries beyond
  scalars hangs off a pointer, as `Voice` does.
- **Planes padded with silent pitches cannot see a range left as a constant.**
  A decoder that still read E1 to C7 ripped piano-wide frames of the same
  sound alike, as nothing sounds outside it; a plane indexed by the constants
  panicked. What shows a leftover bound is a note struck at each end of the
  frames' range, which `TestARipReadsThePitchesItsFramesSay` holds beside the
  padding. The accounting's templates are a MIDI key's (`accKeys`), so no
  range reaches them.
- **The own-pitch and steady-rise rules read the frames' tuning** as the
  accounting and `bright` do.
- **A rip reads no frame head of a notes model but the measure.** `heads`
  holds `voicing` in the notes' core, which `New` therefore asks of a model
  over the stack, and `readInto` never reads it; the onset, drums, wave and
  voice are the frame model's. So what a notes model's pooled regions hold
  moves no rip, only its trainer's loss.
- **`NewRandom` draws a transformer's output layer last**, so a config with a
  head appended is the same model with that head's rows after: a test's heads
  pass, whose other heads give the start's outputs (check it, as
  `TestAJudgeOutlivesAHeadsPassAndNotItsTrunk` does). A cell net's frame head
  appended is the same, its output layer drawn last; a cell head is not.
- **A head goes to a file of its own by renaming.** A saved file's head renamed
  to an unknown name of the same length, its checksum written again, is the same
  weights with a head no decoder reads (`renamed`); every head but one renamed
  gives a file that gives that head alone, beside a model whose own is renamed.
- A `Rip` carries its `RipParams`, so a digest of rips' JSON taken before and
  after a new parameter differs on every rip, a zeroed `Params` too, since it
  marshals the new keys: hash each rip's JSON with the `Params` key deleted.
  Each of its notes marshals `Part` since v0.40.0, empty for a note heard:
  across that version delete it from every note too, and `Stages` since
  v0.43.0, null unless asked, from the rip.
- A change that must leave the rips of files saved before it alone is held on
  such files: `NewRandom` of both specs saved by a scratch module on the last
  tag (the sure row zeroed), then on each build every exported field of the
  frames but `Range`, whole and from an ear in 50 ms blocks, and the rips' JSON
  without `Range`, offline with strikes and rows, each `Write`'s frames and
  strikes, the bars as they freeze, `Close` and `Final`, hashed. Random weights
  strike thousands of times, so such a rip is the accounting's cost, 3 to 5 s a
  second of sound, not a trained pair's: four loops a configuration is twenty
  minutes on a busy laptop.

## The accounting

- `lines` reports a bass note twice when the strike's short note and the bass
  path's long note of one pitch share a start, as the path note overlaps the
  struck one by under a quarter: `accDedup` merges such pairs.
- A note the rip misses often has a strike at its pitch near it, which the
  decoder's rules after the bar drop: a ringing pitch struck under `StrikeAgain`
  above all, then `sounds`, the partial rule and `ownPitch`. Candidates judged
  together with the reported notes let the strike head's partials of a bass note
  (an octave, a twelfth and two octaves up, at the same start) split its sound
  and the real note dropped; judged one by one against the notes kept, they are
  precise.
- `RipFrames.register` sorts the whole recording's salience peaks for one
  reference: called per note it took two thirds of the stage's time.
- The scores were calibrated by a logistic fit (Newton's method, a unit L2
  penalty, reported notes and candidates apart) on a dump of each note's
  `accInput` beside its odds, which a scratch test in the package writes from
  the notes model's saved heads; the weights are `accReported` and
  `accCandidate`.
- The scorer's truth map snaps each truth note to the reported note it matched,
  so where the decoder reports a partial shadow at a real note's pitch the map
  puts the real note at the shadow's time and squeezes its neighbors, and the
  restrike labels under it are wrong. A map by a local line over the matched
  notes' offsets (±0.7 s) leaves the notes where the recording has them.
- A soft restrike on a loud ring moves the fundamental by the phase it adds in:
  up in phase, down against it, little in quadrature. A ring misread as a strike
  moves it less, with a wobble from the unison strings' beating over the
  window's gap. So the memory reads the step between the lines fitted either
  side of the attack in the sound before, at the free partials, not a coherence
  or a residual's share, which barely part them, nor the fundamental alone.
- In the stage a partial another pitch's partial sits on is left out of the
  memory, so a soft note under its octave's ringing second partial reads as all
  new. Predicting such a partial through when its note rang from before reads
  the soft note's step, but the memory's wobble under other pitches' rings at
  the higher partials costs the restrike kind, so the exclusion stays.
- The engine's own tests never reach the accounting, as the analysis hears no
  strikes. `struck` (`account_test.go`) is the analysis with strike, release
  and velocity planes read off its salience, offline and as an ear. A change
  that must leave the rip with no judge the same is checked through it: a
  scratch test that dumps the loop's notes and bars, offline and from a
  stream, run in a worktree of main with the helper copied in and on the
  branch, the two files compared with `cmp`.
- The candidates' fit moves the floor it shares with the reported notes' fit
  (`accFit.against`; `settle` updates `b`). A second fit against the same kept
  notes starts from a clone taken before the first. The kept notes'
  activations and the templates do not move there, and `evidence` restores
  what `without` settles, so the second reads the state the first did.
- A verdict that changes a kept note is applied after every candidate's row is
  read. A row's `ringing` reads the kept notes' ends: cutting a kept note as
  each strike came back made a later strike's row depend on an earlier
  verdict, so the rows written with no judge could never be a judge's.
- `odds` stays as written beside `terms`, which scales the same inputs for a
  row: `s.rise*in.rise/10` is not `s.rise*(in.rise/10)` to the last bit, and
  the installed verdicts are held byte for byte.
- A candidate ends at the next strike peak of its pitch over its bar, a half for
  a judge's, which the strike head's own ripple a few frames on can be: a strike
  a judge brings back is then a note of the five-frame floor. The rows a judge
  is fitted on are those candidates', so the note's end is set after the verdict
  (`accRuns`, the decoder's `until`), never by moving the candidate.

## Decoders

- **A key is counted on loops cut part-way beside whole ones.** Stapes' generated
  loops open on their tonic chord far more often than a loop cut a bar or two in
  from each side does, as a recording cut from a longer piece is: a rule leaning
  on the opening or the close gains on whole loops and loses on cut ones, even as
  a tie-break beside the lean, so no rule weighs the first or the last bar ([stapes'
  rip training §11](https://github.com/lixenwraith/stapes/blob/main/doc/rip-training.md#the-key)).
- **A key rule is iterated on dumped features.** The bars do not move with the
  key, so a scratch test that dumps each loop's chroma, its bars' chromas and its
  lines after `grid` lets a script mirror `keyOver` and `MatchChords` over every
  variant at once; check the mirror gives the rip's key on every loop first.

- **The wide table never sees a bar line.** Its F1 matches notes through a
  fitted time map, so a bar path that moves every line by a beat scores the
  same; read the rip's bar lines against a truth that has them (GuitarSet's
  `beat_position` annotations, a score's bars) before calling a bar change
  neutral. A cue that needs context before the line, such as the chroma
  change over four beats, has none at a recording that starts at once; the
  time before the recording is silence and counts as such, not as missing.
- **Fix the cut, not the labels.** A stream assignment over the notes two
  passes had already cut, by pitch, timbre and level, made the two recordings
  of one piece agree less, not more: the first pass had cut the louder pitch
  of each frame into notes that belonged to neither line, and no relabeling
  mends a note cut across two lines. Decoding the two lines together, where
  the cut is made, did. Try the change at the stage the error is made.
- **A joint decoder is cheap when its transition cost is separable.** Pairs
  of forty-five states are two thousand; a step over them is two sweeps of a
  one-line distance transform, since the jump cost is linear in semitones, not
  a product over pairs, and backpointers kept a block at a time from
  checkpoints of the scores hold a twenty-minute recording in a few megabytes.
- **Weigh a cue on a scale you chose.** The first parting of the two lines
  followed loudness alone, whatever the other weights said, because a note's
  strength was the raw salience, a hundred times the other terms; against the
  register's reference it took its intended share. Check the magnitude of each
  term on real data before trusting a weighted sum.
- **The louder line is not the lead.** The lead a user hears can be the softer
  line, short notes at a steady cadence, under a counter line of held notes that
  the decoder follows as its first line and that the harmonic profile cannot
  tell apart from the lead. Which line is the melody is a listener's call with a
  default, not a rule the signal settles; make it a word the listener can give.
- **A register boundary cuts a line that crosses it.** A bass note transposed
  above the bass register's top surfaces as a low note of the melody with no
  bass note under it, which the stream parting then has to place. Let a decoder
  reach past its register's rows and settle the overlap by a rule.
- **Measure the lines, not the register.** The two-witness script matched any
  note of the same pitch within a window, whatever line held it, so it could
  not see the lines change hands; the agreement per line was an illusion.
  `MatchNotes` matches within a line and reports the register as one line
  beside it, so the two numbers show the parting's own error.
- **And grade the notes by pitch and onset.** A truth files its notes by its
  own rule (a guitar's MIDI has no bass line), so within lines a right note
  reads as an extra and a miss: `Agreement.All` counts every note as one line
  and is what picks a threshold set or a round. It shares the lines'
  transposition, found from the counts within lines, and their map, the
  register's unless the bass's places more notes by pitch and onset; where the
  truth's clock is the recording's, match it `timed` and no map is fitted, to
  its hits too: a groove matches as well, or better, a whole number of beats off.
- **The register as one line is the order the two sides share.** A map fitted on
  each line's pitches in order, then every note near its place, matches a line's
  order by chance: rip and truth part the register's notes by different rules.
  The register leads the map where it has the pairs.
- **A map that follows a drift follows a chance one.** The map keeps a run of
  matches whose offsets move one way, as a tempo off the given's does, and the
  pitches in order of unrelated music drift so too, so a count fitted against
  another piece in one key and density has a floor of chance matches, and an
  end's slope needs `mapMatches` pairs. Read a fitted count against that floor;
  a timed truth has none.
- **A rule that fits a synthetic case can be refuted by one recording.** A note
  cut where its salience rose again by a third after falling off its peak heard
  thirty-two of thirty-two repeated piano strikes in a test and, on a recording,
  cut plucked notes in two and held bass notes too, since those strings beat;
  the bench and the suite had not shown it. Measure a decoder change against a
  recording's own truth before it ships, and keep the test only when the rule
  stays.
- **An offline render changes tempo and meter quantized.** It sets them
  so (`SetBPM(bpm, true)`, `SetMeter(m, true)`): set at once at the
  bar line, the new step length is held against the sequencer's count of the
  old bar's last step, and a slower bar starts late by the difference, a
  delay a faster bar may never absorb. `TestARenderedBarStartsOnItsHead`.
- **Replay a fitted rule on its dump once implemented.** A decision fitted on a
  candidate dump is replayed on that dump before any set is regraded: the first
  implementation let 6/8 challenge 4/4 where the fit had only consulted it as a
  name.
- **Whether two cells name one sound has the grid's number and the head's, and no
  third.** Two readings are one frequency when they lie nearer than half a cell
  by more than their stated errors, a multiplier of one (`oneFrequency`). A
  margin swept until a set scores well is what the rule exists to avoid: an
  over-confident head shows in the trainer's held-out line, the share of readings
  within the stated error, and is mended there.
- **A stated error says how well a pitch is read, not how far it wanders.** It is
  1 to 3 cents over half a second and 10 to 20 over a tenth, so a rest held to it
  alone passed over a long sung note and took the tenth of a second on the next
  key: 136 of 1,225 sung notes over a guitar and a kit were lost so, a semitone
  off or in the note before. Hence `ripStill`, `ripSlide`, `ripStep` and `ripSure`,
  chosen on recordings no reading decides among the settings the glides' tests
  pass. With no speed limit, and every strike starting its note, a seventh more
  notes came right, but a slide the next strike cuts short was a note of its own.
- **A stage that reads a note's pitch off the recording reads a followed
  sound cell by cell.** The decoder may place a note at a pitch its sound only
  reaches later (a scoop), and the accounting dropped such a note for having
  no sound at its own pitch at its start: `accNotes` judges it as the note the
  strikes read in its first cell (`accNote.whole`). Fitted there alone, it left
  the octave over a glide's landing unexplained and that ghost stayed, so each
  later cell is fitted too and never judged (`accNote.of`). `bright` and
  stapes' `support` still read a note at its written pitch.
- **A note's last frames are its release, which no label asks the head
  about.** A bend read off the last frame alone came out a third of a semitone
  wide on a rendered glide; `glided` reads each end where the sound stands
  over `MinNote`, by the head's own errors, and the one frame only where it is
  still moving.
- **A notes model often marks one start by two sure strikes, 35 to 46 ms apart.**
  Of 2,111 such pairs on four lists of mixes 61 were nobody's note. A bass's first
  is the one on its label and the surer, a guitar's and a piano's the second: hence
  the surer of the two starts the note (`until`), and a strike that made no note
  bars none after it (`strikes`). With the first ended by the second, too short, and
  the second refused within `StrikeGap` of it, 591 notes were lost, half a bass's.
- **The strikes hold a struck note `MinNote` whether or not its cell sounds.**
  A scoop leaves its first cell inside that wait, so the follower treats a
  cell that does not sound there as lost, to hand over, and not as the note's
  end (`glides`' `wait`). So a longer least (`min_sung`) lengthens a struck note
  too short for it and drops none but where a surer strike or the recording's end
  falls inside it; what it drops is a judge's strikes, in `accRuns`.
- **A reading means something only where its cell sounds.** The head is taught
  where a pitch sounds within a semitone of the cell, so `named` is read at
  voiced frames alone, and a test's hand-built frames need the cell beside a
  sound over `StrikeHold` of the reference before the strikes make the note a
  smear test is about; at 0.6 that test passed with nothing to drop.
- **The parting ties by its costs' shape, and walks simultaneous notes in an
  order it is given.** Two pairings of a dyad onto the next cost the same in
  exact arithmetic where the level term is linear across them, the lengths' logs
  telescope and three semitones of jump buy the change of line (0.25); the
  floats then land on one bit pattern now and again. A Go map of up to eight
  keys iterates from a random slot, so two keys come in their slots' order seven
  times in eight: a test of a tie needs costs exact by construction (quarters,
  capped terms), its rival state made first and calls enough that a map's walk
  cannot pass by chance (`streams` on maps took the rule's parting in 22% of
  calls). Notes that start on one frame are walked as `streams`' unstable sort
  leaves the decoders' order, and the parting follows that order with no cost
  tied ([todo](todo.md#walk-the-notes-that-start-together-in-an-order-of-their-own)).
- **The parting keeps a cost a state and one back-pointer a note.** After note
  k every state but the newest came by k joining the line of the note before
  it, so only the newest says where it came from (`from`); a table of every
  state at every note was a state a pair of notes, 205 MB over 4,000 notes and
  1.8 GB over 12,000. A change to it is held by the old function kept beside it
  in a scratch test, over random notes of quantized lengths and strengths, whose
  costs tie.
- **The heads favor the grid that follows them.** The joint path's grid is
  the path that best fits the beat and downbeat heads, so where they mislead (a
  downbeat head marking beat three, a beat head a kit's eighths at half its
  quarters, a guitar's beats under `joint_beat`) its wrong grid agrees with them
  more than the tracked path's right one: of the fit side's recordings with
  drums where one path alone read every line and beat, the heads' means took
  the joint path's on 33 of its 40 and the tracked path's on 18 of its 26. A
  rank of the heads (`claims`, `above`), their log-odds summed at any two
  thresholds and a logistic fit over a dozen such terms chose no better, and
  grids at a ratio of either path's tempo, which raise the better of the
  candidates a recording (E-GMD's 18 of 40 right to 23), were chosen worse: so
  `grid_margin` is a kind of sound's.
- **A note's end has six rules and no fit.** `until`, the glides, the ring-on,
  a brought-back strike's cut, a candidate's own end and the bass path's cut
  each move it, up to three in turn on one note. With trained heads an end
  read right on a quarter to a half of the matched notes, and worse under
  thresholds searched for pitch and start than under the built-in ones
  (stapes' agent notes hold the figures). A change to any of them is read by
  the ends' reading, not by the notes'.
- **The bars read the registers, not the lines.** The meter's bass-accent cue
  reads the bass register's notes (`ripEvents.bass`), so `players` tells each
  note its line (`ripNote.line`) and moves none between the registers' lists:
  moved, a guitar's low strings left the cue and generated loops' bars read 0.008
  lower. A change to the lines is read by the bars too, which must not move.
- **A line by player is as good as the say in a mix.** On mixes of recorded
  takes a notes model taught single instruments names a sung note's family right
  about half the time over a guitar, a guitar's 0.7 to 0.9, though within a
  recording the voice's share still parts the two (area 0.9); one taught with
  mixes names nine in ten. On generated loops it names most engine voices, and
  NSynth's guitars, piano, so their melody, chords and pads share a line: read
  `players` on mixes and on generated loops apart, a singer apart from a guitar.
- **A rule on the lines' names is tried on what each note was said to be.** It
  moves no note, so `ripNote.said` written down once a rip, in `players`, lets a
  script try any rule with nothing ripped again; its row with no rule must first
  give the transcripts' own names. A vote of each note's neighbors, weighed by
  time and pitch, took more false names than `foldThin` where a guitar, a bass
  and a piano play, and robbed a wind among a guitar's notes of its own: read a
  rule on lists that hold every player.
- **A floor under a line's notes is read on a part that plays little.** On lists
  where every player plays throughout, a rule that takes a line's few notes looks
  free. On phrases of three to six notes in a band, where the notes model named 68
  of 100 of a wind's right, a floor of three notes or 3 % left 39; one of eight took
  more of such parts still, until it asked how surely the notes were named, which
  parts them from a player who is not there (`rareSure`).
- **A note refused where the notes are laid moves no other.** A note's
  brightness leaves out a partial another note under its window shares, the
  grid's cues and the notes' lag read every note, and a line's voice is its
  notes' mean, so a note dropped before `lay` moves the notes beside it; left
  out there (`highest_key`) it moves none. A parameter that is no gene rides
  beside the genes: `RipParamsFromGenes` starts from the defaults, so stapes'
  bench `tune` writes a set without it, where `tune ... truth` keeps the
  current set's.

## A live rip

- **A statistic over the whole recording is a window's in a live rip unless it
  is carried.** The register reference (the ninetieth percentile of a
  register's loudest row a frame), each drum's loudest onset and the onset
  bands' loudest are read over every frame offline; over the stream's window
  the reference moved enough to flip a marginal note in bar 8 of the 140 bpm
  loop. `RipStream.count` carries each over every frame heard: check a new
  decoder statistic the same way, the stream against `Ripper.Samples` bar by bar.
- **What an ear reads over "what has arrived" makes the rip depend on the
  blocks.** The analysis's tuning, read over the samples in by the first block
  past eight seconds, moved with the block size; it reads exactly the first
  eight seconds now, and the models' ear hears on a fixed frame grid against the
  loudest sample up to it. `TestRipStreamBarsAreTheSameWhateverTheBlocks` and
  `ripmodels`' ear test compare the rips and the frames in fixed and in random
  blocks; a new ear goes through both. The ear test feeds a hop a block and
  counts the frames given after each: at 50 ms a step given a hop late passed.
- **A recording heard whole is the ear with its loudest sample first.** `Hear`
  sets the ear's peak before the first sample, so the band frames and the PCEN
  average are scaled as `Forward`'s over the whole were: on the trained line's
  shapes every head came out the same to the bit, at one thread and at four,
  on five recordings of 7 to 250 s. A stream's ear scales a frame by the loudest
  sample heard when it came and rescales the PCEN average as that grows, which
  leaves the features' last bits off for the rest of the recording: its heads
  are `Hear`'s to rounding from a reach past the loudest sample, on most frames
  not to the bit. A test recording whose loudest sample falls near its end
  compares nothing, so `struck` drops its level after four and a half seconds.
- **A streaming resampler lets go of what it read while it waits.** One that
  returned on reaching the samples not yet filtered skipped its drop and held
  the recording's whole filtered copy, the frames heard the same: the ear's band
  halvings some 85 MB of a 250 s take, a live rip's input at 44.1 kHz 21 MB a
  minute. `TestABandStreamGivesBandFramesWhateverTheBlocks` holds the halvings
  to two filters' taps; `resample` writes a block at a time for the same reason.
- **The ear test's frame model is small, so its distances are not
  `FrameSpec`'s.** Two blocks of window 32 share a 46-frame wait as 23 and 23
  where `FrameSpec`'s four of 64 get 12, 12, 11 and 11. For the distances at the
  shapes in use, save random weights of `FrameSpec` and `NotesSpec`
  (`transformer.NewRandom`, `Save`) and pass them to the test's `-model`,
  `-notes` and `-wav`, the notes model's sure row zeroed first as `exported`
  writes it: `New` refuses a sure head with weights, which is what `NewRandom`
  makes.
- **A median taken as the notes come rounds at an edge the whole's does not.**
  The loop at 175 bpm reads at 88, where the notes' lag sat at 3.50 frames: in
  five early bars the stream placed one note a step later than `Ripper.Samples`.
  Before calling such a bar a stream bug, compare the shift the stream froze it
  with (`RipStream.lag` × `stepFrames`) with the offline grid's.
- **A line told by a count parts a stream from the whole where one hears a note
  more.** Through a trained pair, over eight mixes and two pieces of three and four
  minutes, 12 of the 3,801 notes both rips write stood under another name at
  `Close`: 8 that did so before thin lines were folded, told another player by
  what the stream heard, and 4 of a line one note over the count in one rip and
  not in the other. The deal is the same (`foldThin`), the notes it counts are not.
- **A test of a stream's end needs a note that freezes on another line than it
  ends on.** With every note frozen on its own,
  `TestRipStreamEndsOnTheOfflinePlayers` passed over a `Close` that deals nothing
  again, one that writes over the bars given before, and a read without the notes
  its window let go (`past`). A note alone in reach as its bar freezes, with one
  of its line to come, is such a scene.
- **The decoders read a frame's onset strength against the loudest heard, so
  they read a copy.** `decode` renormalizes the analysis's flux at every read
  (`RipStream.flux`); done in place, what `Frames` gives would depend on the
  blocks. The loop reaches its loudest onset in its first bar, which hides
  that: a test of what a stream gives ramps the recording's level.
- **A stream can hear a frame and let go of it within one `Write`.** The
  analysis's first eight seconds of frames arrive at once, and a block longer
  than about four bars freezes past its own start; `drop` keeps such frames in
  `late` until the next `Write`, or a view asking after every `Write` misses
  them. `TestRipStreamGivesEachFrameOnce` feeds six-second blocks to reach it.
- **A per-frame field is one line in `RipFrames.fields`, and `extend`'s list
  is sized for them.** A seventeenth field grew that list past its capacity at
  every extend: 423 allocations and 247 KB more a 20 s stream that read
  nothing. Run `BenchmarkRipStream/unread` before and after a new field.
- **The layout is the dear part of a read that freezes.** `lay` is 28% of the
  stream's time through the analysis in `bright` alone, so `Open` hands on the
  bars the freezing read laid out and no read lays out for it.
- **A strike freezes by the predicate its note would** (`frozen(frame -
  shift)`), and each read hears the last frozen bar again as context: a strike
  there is neither frozen again nor open. `Strikes` keeps a frozen strike
  until the `Write` after its frames went, as `Frames` keeps a late frame.
  The stream test holds the strikes kept to the notes frozen, one to one.
- **An ear's step that completes no frame still returns frames, empty, their
  scalars zero.** `extend` takes `Hop`, `Tuning` and `Sure` only from frames
  that hold some, or a stream's frames lost the measure after such a `Write`; a
  new scalar on `RipFrames` goes through it the same way.
- **`Final` rips the samples a stream kept, float32.** A test that compares it
  with `Samples` rounds the recording to float32 first.
- **Keeping the stages costs nothing a run can tell**: `BenchmarkRip`'s staged
  way sat within unjudged's spread over five runs (1,129 and 1,137 ms medians),
  114 allocations and 125 KB more.
- **`BenchmarkRip` and the stream's `struck` ways are mostly the analysis.**
  The accounting is a small share of the loop's rip there, so a judge loaded
  and the read on move them by a few percent; profile for the stage's own
  cost.
