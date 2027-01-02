# Audio

A pure-Go synthesis, sound effect, mixing and music-sequencing engine. It streams
raw PCM to a host process, a device, a WAV file or a writer its embedder hands
it; there is no cgo. The [README](../README.md) is the tour and the embedding
example; this document is the design.

Three words name what it plays, in code and documents alike:

- **audio** is everything: the engine, its backend, the channel mutes, the pause;
- **music** is what the sequencer plays: patterns (beats, melodies, basses and
  fills) on the music bus, arranged by group, tier and motif;
- **sfx**, a sound effect, is a sound played on a trigger outside the music, on
  the sfx bus.

A **sound** is the synthesized one-shot both draw on: an sfx plays one, and so
does each drum of the music's kit (§5, §7).

## 1. Layered design

```mermaid
flowchart TD
    Embedder["embedder: sfx, tempo, tier, harmony"] --> Engine["AudioEngine"]
    Engine --> Mixer["single mixer goroutine"]
    Mixer --> PCM["44.1 kHz stereo PCM"]
    PCM --> Backend["host process, OSS, WAV, Sink, or null"]
```

- `AudioEngine` is the thread-safe control surface: the sound and pattern
  registries and the backend's lifecycle and failover.
- `Mixer` owns every live voice and the sequencer, and renders the output
  buffers.
- The backend consumes signed 16-bit little-endian stereo frames.

The engine carries no game concept. Its embedder hands it the sfx levels and
sound shapes by sound name (`SfxLevels`, `SoundShapes`) and sets the tempo, the
tier and the harmony from whatever drives its music; vif's conductor reads them
off the player's actions a minute. Beside the standard library the root package
imports only `lixenwraith/toml` and its `macro` expander and `lixenwraith/vmath`,
whose sine table its renders read, and `ripmodels` adds `lixenwraith/transformer`. No file carries a build tag, so every package builds
wherever Go does. `model` holds the identifiers an embedder's protocol carries
(sound, instrument, pattern, scale and tier) with no mixer, backend or synthesis
dependency, for builds that leave the engine out. The root package ships no
sounds, voices or patterns; `bank` embeds the instruments, the drum kit and the
tonal voices, and an embedder hands the engine its sound effects and patterns
beside them, as vif does with the bank in its assets.

## 2. Stream contract

- 44,100 Hz, two channels, signed 16-bit little-endian PCM, four bytes a
  frame: the music and the sfx are one channel written to both, and the two
  differ by the binaural bed and by what the deck plays in two channels (§6);
- a 50 ms buffer (`AudioBufferDuration`) unless `AudioConfig.Buffer` names
  another, 441 frames per 10 ms (2,205 at 50).

Every mixer pass drains pending commands, renders music and sfx into separate
floating-point buses, the drones (§5) into the sfx's, sidechain-ducks music
under sfx, adds the bed's tone and the deck's sound to each ear, applies the pause gain ramp, holds the two ears under one peak limiter
(it follows the louder ear, sees each peak 64 samples ahead and ramps its gain
over that time, releasing over 80 ms, so stacked kicks duck without a click),
converts samples, and writes one PCM buffer. The release starts as a peak
passes, so the peak sounds up to 1.9% over the ceiling, at 0.917. The output
writer is the only backend-specific part of that path.

## 3. Backend detection and failover

Automatic candidates are tried in this order:

1. `pacat`, the PulseAudio protocol, also commonly available through PipeWire
   compatibility;
2. `pw-cat`, native PipeWire: with `--raw`, as 1.4 and later read raw samples,
   then without, as 1.2 and older do;
3. `aplay`, ALSA command-line playback;
4. `sox`, the SoX `play` executable;
5. `ffplay`, FFmpeg playback;
6. `oss`, `/dev/dsp`, considered only on FreeBSD.

Detection first checks executable/device availability. Attachment starts a
candidate, writes one silent buffer, and waits through a short survival window;
bad arguments, an unavailable daemon, or an immediate broken pipe fall through
to the next candidate. A process that accepts data but routes it nowhere cannot
be detected by this probe. The supervisor can move to an untried candidate if the
active process exits; the backend's lifecycle has its own mutex because failover
and shutdown can race, and a failover that `Stop` reached first attaches nothing.

`AudioConfig.ForceBackend` restricts selection to one backend by name, or to one
of two synthetic backends, never detected, that automation uses: `null` runs the
full mixer and discards samples, and `wav:<path>` captures the live stream into a
finalized WAV file. `RecordMusic` writes the music bus alone, before ducking, to a
WAV file, each ear with its tone of the bed: what plays, so a muted or paused
stretch adds nothing. It needs a running mixer, which `null` gives a machine
with no device.

If no backend survives, `Start` returns `ErrNoAudioBackend` and the engine stays
valid and silent: sound requests become no-ops with rejection telemetry, so the
absence of a device need not fail the embedder's start.

A host that has its own speakers skips detection: `AudioConfig.Sink` is a writer
the mixer streams to as the `host` backend, whatever name was forced. Unlike the
WAV and OSS sinks it is not closed with the engine: the host's speakers outlive a
run, and the next `Start` streams to the same writer.

## 4. Concurrency and command ownership

```mermaid
sequenceDiagram
    participant Caller
    participant Engine
    participant Queue
    participant Mixer
    Caller->>Engine: Play or control method
    Engine->>Queue: ordered audio command
    Mixer->>Queue: drain at buffer boundary
    Mixer->>Mixer: update sequencer and voices
    Mixer->>Mixer: render one PCM buffer
```

Playback, transport, tempo, patterns, harmony, and hot reload share one command
channel, preserving arrival order. Pause and music mute are flags the mixer
reads each pass, and sfx mute rejects a play before it is queued. The live
sequencer, pattern players, voices, sounding sfx, and buses are confined to
the mixer goroutine and need no inner locks.

Commands sent before `Start` are retained in a 64-entry ordered buffer. After
startup, the mixer channel holds 256 commands. A full queue rejects the command;
play rejections are categorized as not running, silent, paused, muted, bad ID,
or queue full, and `Stats` and `Rejections` report the played and dropped totals
and the categories.

The sounds a `Start` renders behind it reach the mixer in a slot it reads at the
top of a pass rather than through the queue, which can be full, and `Stop` ends
such a render between two takes.

Shutdown stops the mixer and backend with a bounded wait, so a wedged audio
process cannot hold up the embedder's own shutdown, such as restoring a
terminal's raw mode.

## 5. Sounds and sound effects

A sound is a declarative `SoundDef`: one or more layers, optional intermediate
buses, and processor chains. `Play` sounds one as an sfx; the drum kit plays
four as instruments (§7).

```mermaid
flowchart LR
    Source["oscillator, sweep, FM, noise, impulse, burst, ref"] --> Chain["filter and envelope chain"]
    Chain --> Bus["optional named bus"]
    Bus --> Master["master chain and normalize"]
    Master --> Variants["pre-rendered variants"]
```

Sources include oscillators, sweeps, FM, noise, impulses, burst trains,
references to earlier layers, and silence. Processors include filters,
envelopes/decay, modulation, shaping, clipping, gain, and an equalizer (`eq`):
a gain in dB at each of its bands' centers, smooth between them on a log axis
and flat past the outer ones, applied with no phase in one transform of the
whole buffer, the curve exact at every bin. Validation bounds
duration, frequencies/Nyquist behavior, topology, operation count, and authored
structure before rendering.

An oscillator's, an FM operator's, a vibrato's, a tremolo's and a ring's sine is
read from vmath's table between its bins (`SinLerp`, within 5e-6 of `math.Sin`),
save where what follows could raise that past a quarter of 1e-4 of the sound's
peak (`tabled`): a modulator's by 2π times its index, a vibrato's by 2π times
its depth and the turns it sways, a shaper's by its drive, and a clip's without
bound, as its knee jumps a third of its peak for the least shift across it, so a
sound clipped anywhere reads `math.Sin` throughout (`liftOf`). An oscillator's sine
that holds its frequency reads neither: it is carried from the samples eight and
sixteen before it, so eight are worked out side by side, and afresh from `math.Sin`
every 4,096 (`turn`), within 1e-8 of it at any frequency at a quarter of the table's
cost. A burst's and an exponential sweep's fall is a product carried from one sample
to the next and worked out afresh from `math.Exp` every 1,024 samples (`fall`), a
decay's the same falls over each block's own start, within 1e-12 of it over the
longest render a sound may make.

A sound may be rendered once a velocity (`velocities`, up to four), its variant
set a layer. A layer's gain follows the velocity to its `vel_gain` power; an
oscillator's or a sweep's start frequency, a filter's frequency, a decay's tau
and a shaper's drive to their `vel_track` power. Each variant is a stroke landing
at its own place in [-1, 1], spread over the set in a seeded order and the same
in every velocity layer, and `stroke` scales a gain or a parameter by it. A
sound that sets none of these renders once at full velocity, as every sfx does.

At startup the engine:

1. registers `AudioConfig.BaseSounds` and `BaseVoices`, which an embedder fills
   from `bank.Sounds` or from documents of its own; `bank.Sounds` leaves out the
   drums it is given the names of, which are then neither rendered nor heard, as
   an embedder that plays no cymbal and must start fast names `bank.Cymbals`;
2. loads the sound document `SoundFS` and `SoundFile` name, with its includes,
   its sounds and voices replacing same-name definitions and a new voice name
   adding an instrument;
3. freezes the name-to-ID registry of sounds;
4. resolves the embedder's sfx levels (`SfxLevels`) by stable sound name, a sound
   it gives none playing at `DefaultSfxLevel`;
5. registers `melody_gen`, `BasePatterns` and the `PatternTOML` document (same
   name replaces), and builds the group arrangement;
6. pre-renders the variant cache, under the embedder's sound shapes
   (`SoundShapes`), and the kit's drums' velocity layers, all one batch of takes
   over the machine's processors, the longest first, then probes backends.

With `RenderBehind` the batch renders on every processor but one, and `Start`
returns once it has begun. `Rendered` is the share done, a take weighed by its
samples times its stages, and `Ready` closes once the mixer has the sounds; until
then a `Play` is silent, and music asked for waits and fades in with them
(`MusicStartFadeIn`). A sound reloaded or a kit set meanwhile keeps what it put in
place. On js, where a fetch's reply or a key reaches Go only while every
goroutine waits, the render sleeps a moment every `renderSlice`.

A keep (`Renders`, named by `AudioConfig.Renders`) holds every take rendered
through it, found by its definition's encoding, its variance and its variant: an
engine takes a kept take rather than rendering it. Its renders run one at a time,
each once the one begun before it is done, so an engine started behind a
`Prepare` takes what that kept rather than racing it for the processors.
`Prepare` renders a config's sounds into it before any engine exists, as vif does
at launch while it fetches a linked scenario, and a process that keeps one starts
each later engine on the takes the first rendered.

The kit's takes render in 116 ms of one core, 70 of it the cymbals' (crash 31, ride
29, its bell 10; kick 8, snare 13, hihat 13, clap 5, tom 7), and an engine is in at
133 ms on one processor, at 55 without the cymbals. With one cymbal of 2 s in 18
takes, and every steady sine read from the table, the same core in the same minute
took 263 ms for the kit, 208 of it the cymbal's, and 318 for the engine. Carried
sines, one buffer a take for all its layers and decays by blocks halve a take's cost
and move no sample by over 1e-5 of its peak; the rest is six takes of the crash and
twelve of the ride, each as long as it is heard. Before that they
took 0.70 s, and 0.25 s once falls were carried and sines read from the table. Six
strokes at full strength took, before and after, in ms: kick 13.7 and 3.4, snare
16.4 and 5.8, hihat 6.0 and 5.0, clap 2.5 and 1.7, tom 11.5 and 2.6, cymbal 185
and 63. A voice's eight notes, C2 to C5 by the octave at 0.4 and 0.8, held half
a second with a second's tail: bass 25.9 and 10.8, piano 28.4 and 12.2, both in
their partials' loop, the default sine 4.5 and 2.7; the pad, the lead and the
pluck take what they took (15.4, 7.2 and 2.3 ms), as a table tanh for the drive
made them no faster and the filter's tan is about a twentieth of them. The
snapshot's stand-in sfx take 2.8 ms, 4.5 before. With them the instruments are
in at 0.11 s on four idle cores (0.23 s before), and behind `Start` (0.2 ms) at
0.15 s on three of the four (0.35 s), and a later engine on the keep has them at
its mixer's first pass, 51 ms at the default period. Each figure is the median
of five runs alternating the two builds, a run the median of five renders, on a
2.1 GHz Xeon. The bank's voices play the same samples but the default sine; of
every take, sound, note and pattern compared, none moved by more than 3.4e-5 of
its peak, nor its peak or its first half second's RMS by 1e-4 dB.

Each sound normally has three pre-rendered variants. The mixer rotates variants
to reduce repetition, allows at most two concurrent sfx per sound and 12 in all,
and steals according to its admission policy when needed. Rapid repeats within
250 ms attenuate toward a 0.25 floor and recover over 600 ms. Sounding sfx duck
the music bus to 70%, with fast attack and slower release; the sfx volume
(`SfxVolume`) scales every sfx and leaves the music alone.

`PlayAt` plays an sfx placed, under the same caps and dampening, for an embedder
that sounds where something is (`Placement`): `Pan` from -1, the left ear
alone, to 1, the right, by the square roots of 1 ∓ pan, so the two ears hold
the middle's power wherever it stands; `Pitch` in semitones, up to 24 either
way, the variant read that much faster or slower between its samples; `Cutoff`,
two one-pole low-passes at that frequency, nothing at 0; and `Gain` in dB, which
only attenuates. The zero `Placement` is `Play`, to the bit.

A drone is a sound held sounding until it is let go, for what lasts while
something is so: a hum, an engine, an alarm, a charge building. `SetDrone` holds
one in each of `DroneSlots` (8), a `Drone` of a sound, a level and a
`Placement`, and is called again whenever any of them moves:

- the sound repeats from its start as it ends, its first variant, read as a
  placed sfx is read, the take's first sample following its last;
- its level is the drone's `Level`, at most 1, of the sound's sfx level
  (`SfxLevels`) under the sfx volume as that stands, less the placement's gain;
- a new level, pan, pitch or cutoff is glided to with a time constant of 60 ms
  (`DroneGlide`), so a caller may move them every tick of its own without a
  step, and a drone let go, by no sound or no level, fades the same way and is
  silent once under `DroneFloor`;
- another sound given to a slot waits for the one sounding to fade, then begins
  from its start: two sounds that should cross take two slots and their levels;
- a sound defined again fades out and comes back as defined;
- drones join the sfx bus and duck no music. The sfx mute silences them and
  they begin again as it lifts; a pause holds each where it stood.

A sound that sets `loop` is rendered for that: one take at the spec's own pitch
and length, whatever its variants, walks and shape, rendered on past its end by
`LoopSeam` (50 ms, at most half the sound), that tail crossed into its head, so
the sample after its last is its first. An oscillator, a vibrato or an `am`
whose rate fits the duration a whole number of times comes round exactly; one
that does not, and noise, cross over the seam. A drone of a sound without it
plays that sound again and again, its envelope with it, as an alarm repeats.

Sound IDs are process-local registration values: configuration and persistent
documents name sounds, and `SoundID` resolves a name once `Start` has frozen the
registry. A name an embedder resolves only as it plays skips the resolution of
its levels at startup, so a mistyped one is silent and counts only as a bad-ID
rejection.

A struck sound is a sound made from genes, as a voice is (§7):
`StruckFromGenes` reads `StruckGeneCount` values in [0, 1], in the order
`StruckGeneNames` gives, each over its row of `struckGenes` on a linear or a
log scale, into a `SoundDef` of the layers and processors above, each part
following the velocity and the stroke as the bank drums' like part does, in the
snare's three layers of six takes. It registers as any sound, a kit binds it
(`SetKit`), and `RenderHit` plays one hit of any sound alone at a velocity, and
cut to a length, as the drum's voice does. Its level is no gene: it is its norm, set after, as the
matched kit sets a drum's (§9). The genes, and where each range ends:

- body: six sine modes on one decay, the share the noise leaves
  - `pitch`, 30 to 2800 Hz, log: where the modes start. 30 Hz is where the
    hit's frames and the kit's tone bands start; at 2800 Hz a plate's top mode,
    walked up, ends under the frames' top, 11025 Hz.
  - `fall`, 0.25 to 1, log: the ratio the modes fall to, 1 none and 0.25 two
    octaves, a synthesized kick's widest; the softest layer starts a fifth of
    the glide over its end, as the kick does.
  - `fall_rate`, 1 to 9, log: how many times faster than the ring the glide
    falls, at 9 the sweep's `curve_k` (seven a rate) at the engine's 64.
  - `decay`, 0.01 to 1 s, log: the ring's time constant, seven of them
    rendered. A ring under a frame (11.6 ms) is the attack's; at 1 s the
    costliest sound stays within the engine's render budget.
  - `metal`, 0 to 1: from the ideal membrane's first six modes (Bessel
    zeros), their gains falling as one over the mode, to the bank hihat's six
    partials at even gains, the ratios between them geometric and the gains
    linear.
- noise: a band the click shares
  - `noise`, 0 to 1: its share of the sound against the body's.
  - `noise_hz`, 30 to 10000 Hz, log: the band's center, at its top under the
    frames' top when its stroke raises it a tenth.
  - `noise_width`, 0.5 to 8.5 octaves, log: between its half-power points;
    half an octave the narrowest whose level the engine's gain bound (64) holds
    at 30 Hz, 8.5 the frames' whole span.
  - `noise_decay`, 0.01 to 1 s, log: as `decay`.
- attack: noise bursts of 8 ms falling at 2 ms, the clap's and the kick's
  felt's, through the band
  - `click`, 0 to 4: their level over the body's, at most the kick's felt's
    over its head.
  - `bursts`, 1 to 5, rounded: one strike, or a few hands' clap.
  - `gap`, 2 to 15 ms, log: between bursts; under 2 ms the ear hears none, and
    at 15 ms the fifth still starts within the hit's frames.
- `drive`, 0 to 4: the master shaper's, the voice gene's range.

A fit hears a hit as its frames (`HitFrames`): from where its sound rises, as
the matched kit reads a hit (`hitStart`), the `toneReach` frames the kit reads
its tone over, in the rip's mel bands, each in dB over 60 under the hit's
loudest, so silence is zero and the level is no part of it; two hits are their
frames' `MelDistance` apart, and a hit's floor is the mean distance between two
of its takes. `go test ./bank -run TestStruckGenesReachTheBankDrums -fit
-timeout 2h`, half an hour on four cores, fits each bank drum as a point in the
genes, a preview's mean distance to its six takes at full velocity. Then, round
by round, it holds the gene whose hold costs the drums least at its median over
the four fits, and fits the rest again, while the genes held cost each drum less
than its floor over that first fit. The genes it holds are those the drums
cannot tell apart, `fall`, `fall_rate`, `decay`, `metal`, `noise_width`,
`noise_decay` and `gap`, and it pins them as a reading, not a cut: drums that
ring 0.11 s at most, heard over 93 ms, cannot say what a tom or a cymbal needs
(doc/todo.md). Each drum's distance and floor, and its distance in floors in
all the genes, with those held and from the bank's own preview:

    drum    distance  floor  genes   held  preview
    kick       27.77  12.84   2.16   2.50     0.77
    snare      51.57  12.51   4.12   5.01     0.82
    hihat      23.34  24.48   0.95   1.67     0.94
    clap       26.27  20.77   1.26   1.59     0.92

## 6. Mixer buses, mute, and pause

Sfx and music have independent mute bits (`SetSfxMuted`, `SetMusicMuted`). Pause
(`SetPaused`) is an output state: it ramps the master gain over 250 ms, and music
and the drones (§5) play out the ramp, then freeze with their position kept for
resume. `FadeOut` fades the same way and waits it out before a `Stop`, so a run
that ends does not cut its sound off mid-note; where nobody would hear the fade,
on the null backend, or with both channels muted once a pass wrote silence, it
returns at once.

`PlayBuffer` auditions a buffer the caller rendered on the sfx bus, under the
sfx volume, mute and pause, two auditions at once. `StopBuffers` ends them all,
each faded over the declick floor (`MinCrossfadeSamples`), and leaves the music,
the drones and the sounds played by name playing: a caller that plays takes by
turns stops one before it plays the next.

A sequencer slot mutes alone (`SetSlotMuted`): its pattern plays on in time,
silent, so it comes back on the step it has reached, and the mute outlasts a
change of pattern. A track mask (`SetTrackMask`, a bit a track, which the reveal
also drives) silences tracks of one pattern: the slot holds it for that pattern
and sets it whenever the pattern begins there, so a mask set while the slot waits
for its bar line lands with it, and another pattern begins whole.

The binaural bed (`SetBinaural`, a `Binaural` of carrier, beat and level) is a
tone under the music that the mixer makes itself: a sine at the carrier less
half the beat in the left ear and at the carrier plus half in the right, each
at the level, which headphones give as one tone beating at the beat. Through
speakers both ears hear both tones, a fainter beat in the air. A level of zero,
where an engine starts, is no bed, and both ears are then the one mix to the
bit while no sfx is placed off the middle (§5). It joins the mix after the
duck:

    left  = music·duck + bed left  + sfx left  + drones left  + deck left
    right = music·duck + bed right + sfx right + drones right + deck right      each × pause, then the limiter

- It sounds while the music does: under the music's mute, its stop and its
  pause, with no mute of its own, and a sounding sfx does not duck it. A mute
  or a stop cuts it as it cuts the music.
- Nothing before the mix knows of it: voices, tracks and the sequencer stay
  one channel, and so does every offline render (`RenderMusic`,
  `RenderTimeline`, `RenderBars`), which holds no bed whatever the engine
  plays.
- A change never steps the wave: each ear's phase runs on through a new
  carrier or beat, glided to with a time constant of 250 ms (`BinauralGlide`),
  so a carrier following a key glides on a key change; a new level is crossed
  to over the music's own fade-in (`MusicStartFadeIn`), a bed set off fading on
  the tones it played, and the bed rises from silence with the music when that
  starts.
- It takes a carrier of 60 Hz to 1 kHz and a beat up to 40 Hz
  (`MinBinauralCarrier`, `MaxBinauralCarrier`, `MaxBinauralBeat`): a beat is
  heard best on carriers of a few hundred hertz, fades over about 1 kHz and
  blurs into roughness over about 30 Hz.

### The deck

`Deck` is a player for sounds that share one timeline: a recording, the notes
heard in it, another reading of them (`deck.go`). Its embedder hands it the
samples at the engine's rate (`Load`), and it plays them under one clock counted
in frames, so which of them is heard changes and the moment does not.

- A sound is tracks added up, a track clips laid at their frames, each of one
  channel or two. A sound, a track and the whole deck have a level each
  (`SetLevel`, `SetTrackLevel`, `SetVolume`), moved to over six milliseconds as
  they play; a sound at 0 costs nothing. `SetBand` lets one band through.
- `Play`, `Pause`, `Seek`, `SetSpeed`, `SetLoop` and a `Load` under what plays
  cross over in the same six milliseconds. What fades in begins that much before
  the frame asked for, so the frame is heard whole, a strike on it too. A loop
  turns so as well, and its turns are its length apart to the frame.
- `State` says the frame handed to the speakers' buffer at that moment; a
  device's own wait is in no figure of it.
- It plays under the sfx volume and mute, ducks nothing, holds through a pause
  and takes no command: it locks itself, the mixer once a period, so what a call
  sets the next call reads.

**Slowed**, to an eighth at the least, every pitch is kept and every strike is
heard once (`stretch.go`):

- The strikes are found first, a third of a second at a time, by the rise of a
  12 ms window's bins over the loudest of their neighbors two hops before, so a
  glide is none. Steady noise rises by 0.7 dB over its median, a soft hat under a
  snare's tail by 2, and a strike is one from 1.2 on. Its first frame is the
  first the steps between samples grow at: within 0.3 ms of a kit's own.
- A strike falls on its time over the speed and plays as it was recorded, from
  3 ms before it until a window past its attack holds nothing of it. No window
  drawn out ever reaches a strike, so none is heard twice, ahead or smeared.
  Strikes under 45 ms apart play along as one.
- What lies between is a phase vocoder's: a window (4,096 frames, down to 512
  between close strikes) is laid every quarter of itself, each peak of its
  spectrum turned on from the last by what the sound itself turns there in that
  time, its neighbors with it and both ears alike. Noise, told by a turn the one
  before does not foretell, is turned by chance, or it would ring.
- So the sound runs ahead of the clock past a strike and falls back on it within
  a quarter of a second, and two sounds slowed together keep their strikes'
  distance to the clock's measure.
- A sound may bring takes made ahead at a speed (`Slowed`), played in its place.

A period of 50 ms of two sounds slowed takes 1.1 ms of a 2.1 GHz core at an
eighth and 1.8 at a half, and 0.07 as recorded (a kit struck eight times a
second).

## 7. Music sequencer

The sequencer uses a 16th-note grid (`4` steps per beat) and four crossfading
slots: 0 rhythm or drums, 1 melody or a harmony-following layer, 2 a free layer
or the automatic phrase fill, 3 the bass, the group's anchor.

A bar is its meter's (`Meter`, `SetMusicMeter`), 4/4 unless set. A step is a
sixteenth in every meter and the tempo counts quarters, so a bar of n/d holds
16n/d steps: 3/8 six, 3/4 and 6/8 twelve, 12/8 twenty-four, and a song in 6/8
at 140 is felt in dotted quarters at 93. The patterns count their steps from the
bar the meter took effect on, the next bar line when it is set while the music
runs, and each plays that count modulo its length, so a pattern of whole bars
starts each on a line; `Transport` reports the bar and the count, `MusicMeter`
the meter. A pattern or a song names its meter in its document (`meter =
"6/8"`, left out for 4/4): a song's is the bar its timeline plays in, a
pattern's the bar its editor and its MIDI file show. A song's bar may name a
meter or a tempo of its own at the head of its list (`["2/8", "72bpm",
"fe_melody_c", ...]`), each holding until a later bar names another
(`SongDef.Heads`, `BarHead`): a bar a score cuts short, or a tempo a rip's song
takes to keep its recording's time (§9); the sequencer takes them at the bar line
as it takes the slots (`RenderBars`, and stapes' `song play`), and the MIDI file
carries them as events there. An offline render's head may give each beat a tempo
(`BarHead.Beats`), which `RenderBars` sets as the beat's first step fires: a
tempo that drifts. The fraction of a sample a step leaves is the next one's, across a
change of tempo too, so a song keeps its time at any length, and `BeatStarts` is the
sample each beat starts on. The tempo a player reads is the beat the meter is felt in
(`Meter.FeltTempo`): a 3/8 at 73 is eighth 147, a 6/8 at 140 dotted quarter
93. The music vif ships is 4/4.

A pattern has up to 64 steps, 32 tracks, and 512 events per track. A track sets
its instrument, chord-following, and humanization; its events set step position,
velocity, scale degree, octave, an accidental (`acc`, the semitones off the
degree, so a note outside the key is written exactly), duration, probability,
and `late`, the share of a step its onset sounds after its position: a note
behind the beat, a swung or a triplet one, a strum's later strings. It waits in
its player's ring of 16 and fires within its own step, so a step holds at most
16 late onsets, every track's. A drum's step may set `length`, the seconds its
hit sounds (below), none its whole sound. A step may glide: `bend` is the semitones its pitch reaches by the
end of its duration, up to 24 either way, from `bend_at`, the share of the
duration before it moves (0 the whole note, 0.75 a scoop at its end), linear in
semitones on top of the pitch the harmony resolves, and every voice follows it:
an oscillator's frequency, a string's line with its all-pass, retuned every
sample, and a modal voice's partials. The tonal voices are data: a `[[voice]]` of the sound document
names an instrument and its synthesis, an oscillator stage (sine, saw or square),
with a vibrato and a vowel's formants if a voice has them, through a resonant
low-pass under a filter envelope into an ADSR, or a string, as a delay line or as
its partials (`VoiceDef`). The five `bank` ships are `bank/voices.toml`; a
document's voice of a shipped name retunes that instrument in place and a new
name adds an instrument, which patterns name as they name any. `DefineVoice`
hot-swaps one: the next note plays the new voice while a sounding one finishes
on its own, and an instrument no voice defines plays a plain sine. A voice's
sines, its oscillators', an FM modulator's and the sub's, are read from vmath's
table as a sound's are, save where the drive, and for the modulator its index
too, could raise their miss past a quarter of 1e-4; the vibrato's and the
drift's, whose miss would add up in the phase for as long as a note is held,
keep `math.Sin`.

Of the shipped voices, the pad and the lead are band-limited saws. An oscillator
voice's unison runs free: each oscillator of a stack starts at its own phase (a
lone one at 0), seeded by the note and its trigger order so a replay plays the
same, and a detuned one wanders about its place in the spread by up to three
tenths of the detune, over 3 to 14 s; the filter envelope (`env_amount` at full
velocity) opens as far as the velocity takes it, and `drive` rounds the pad's
edge as it does the lead's. A string is never held at a sustain: it fades as it
rings, a held note ends on its own, and the note-off is its damper (`release`);
the ADSR's decay and sustain shape the oscillators alone.

The pluck is a delay line after Karplus and Strong with Jaffe and Smith's
extensions: a seeded noise burst, through the comb of where it is plucked
(`strike_pos`) and a low-pass that darkens a soft note (`hammer_hz` at full
velocity), with its mean taken out, rings in a line of the period's whole samples
and a first-order all-pass for its fraction, so every note is in tune; the loop's
two-point low-pass (`bright` its stretch) and a loss per period derived from
`ring`, the fundamental's T60 at middle C, set that decay, the low-pass lessened
where its loss alone would cut a high note short. As in the modal voices,
`decay_track` shortens it above middle C and lengthens it below (none keeps
`ring` at every pitch); the pluck's 4 s, the most a voice's gene holds, and 0.57
set it halfway between a recorded acoustic guitar and an electric one.

The bass and the piano are modal voices: a string as its partials, each a
decaying phasor at `k·f0` stretched by the string's inharmonicity, at the
amplitude the strike position's comb, the spectral tilt (1/k struck, 1/k²
plucked), the body and the hammer leave it, decaying faster the higher it sits.
The body is a third-order high-pass at `bright` kHz: a soundboard radiates the
partials under it weakly, as a piano does its bass fundamentals. The hammer is a
low-pass at `hammer_hz` times the velocity to the 1.5, so a soft note is darker
as well as quieter, a recorded piano's pp a third of an octave darker than its
mf. The lowest partials the body sounds carry a second, slightly detuned string
whose slower aftersound gives the double decay; both start in phase, and a beat
that would leave them over a quarter cycle apart where the second overtakes the
first moves to a quarter, so the hand-over never cancels the partial. A few
milliseconds of filtered noise (`knock`) are the hammer's contact. The piano has a
grand's stretch, its brightness and dynamics fitted to a recorded piano's notes at
pp, mf and ff (the University of Iowa samples, C1 to C7); the bass has the color
of a pizzicato double bass fitted the same way to Iowa's and an electric bass's
fall, its note-off a 45 ms damper.

How each voice falls while its key is held is fitted to recorded single notes
(NSynth, CC BY 4.0, struck at 75 and more, and for the bass six CC0 electric basses
besides), the middle over their instruments an octave: the bass to electric
basses, the pluck halfway between acoustic and electric guitars, the piano to
grands, the lead halfway between winds and synth leads; the pad starts and ends as
bowed strings and singers do. dB under a note's loudest 30 ms at 0.1/0.5/1/2.8 s,
the middle of six keys an octave at a velocity of 0.8, before the fit, now, and
recorded:

```
            before           now              recorded
bass   F#2  -3/-15/-22/-40   -2/-8/-12/-18    -2/-6/-9/-18
bass   F#3  -4/-17/-24/-44   -3/-10/-14/-25   -2/-7/-11/-30
pluck  F#2  -1/-7/-13/-32    -1/-6/-11/-28    -2/-8/-12/-27
pluck  F#4  -6/-29/-54/-103  -4/-16/-28/-65   -3/-12/-20/-39
piano  F#3  -1/-10/-15/-23   -1/-9/-13/-25    -1/-8/-12/-27
piano  F#6  -5/-21/-26/-48   -5/-23/-30/-62   -6/-23/-34/-55
lead   F#4  -2/-5/-5/-8      -2/-4/-6/-12     -3/-5/-6/-9
pad    F#4  -15/-2/-5/-4     -4/-4/-5/-4      -9/-7/-6/-6
```

Over every octave a voice plays and seven times to 2.8 s, in the mean of |dB|, the
bass came from 11.4 off to 1.6, the pluck from 14.4 to 6.4, the piano from 2.4 to
1.3 and the lead from 2.1 to 1.5. Peaks stand within 0.7 dB of what they were (the
pad's within 1.7) and, but for the pad, the first 10 ms within about 1 up to a
guitar's last fret; the first half second's RMS, C2 to C5 at 0.8, rose as the notes
stay: bass -18/-18/-18/-18 to -15/-16/-17/-18 dB, pluck -21/-21/-27/-29 to
-21/-21/-25/-26, lead -17/-19/-19/-18 to -14/-16/-17/-16, the piano and the pad by 1
at most but the pad's C5 by 2. The bass has no contact noise: its lowest notes sound
nothing over 2 kHz to cover one, and it was heard as a hiss at every start, 30 dB
over a recorded line's from 3 kHz up.

The drum kit plays cached sounds: a hit takes the next stroke of the velocity
layer nearest its velocity and plays it at that velocity, so a harder hit is
brighter as well as louder. The shipped pieces follow published methods. The
kick's fundamental falls from 92 to 52 Hz as the head's tension settles, from
higher the harder it is struck, with two upper modes, the beater's pulse and its
felt. The snare is its (0,1) mode split in two by the coupled heads and three
upper modes under the stick's crack and the wires, a soft stroke ringing
shorter. The hihat is six square partials and noise through the plates' band,
choked as they close, the clap four noise bursts a few milliseconds apart and
then the room. The crash is four bands of noise, the higher the shorter, the
stick's tick, and 17 partials at unrelated pitches, three pairs beating, a
few dB over the wash, as a recorded cymbal's stand over it at no fixed pitch and
louder ones at the same pitches every hit whistle; it rings two seconds and fades
over the last third of one. The ride is a stick's click 20 dB over a thin wash gone
within a second, and its bell a few clear partials that ring half of one. A hit its step cuts (`length`)
keeps its first 20 ms whole, then falls 40 dB more over its length than over its
sound's own, so it rings its length as the sound rings its own (`hitCut`). A drum plays the sound of its own name unless `SetKit` binds it
to another, a struck sound (§5) as any, live and in `RenderLines` alike, as a
song plays the kit its rip matched (`SongDef.Kit`, §9). Strokes differ where
they land (center or edge, a hat's tip or shoulder), not in pitch. Against
recordings free for any use (Freesound CC0 kits, Iowa's hihat), levels re peak
at 50/100/250 ms and the centroid of the first 100 ms, soft to hard:

```
        kit                                   recordings
kick    -10/-20/-36 .. -9/-17/-35   80..337   Sonor p1..p6 -10/-10/-25 .. -8/-19/-27   86..311
snare   -14/-25/-45 .. -7/-14/-35  430..417   Pearl light, hard -14/-23/-41, -6/-15/-35 301, 318
hihat   -12/-22/-41 .. -10/-20/-40 6250..7540 Iowa mf, ff -10/-26/-38, -9/-24/-26      7855, 7813
clap     -6/-16/-46               2280..2530  four players' claps -1..-14/-14..-31     1480..2650
```

The three cymbals stand against E-GMD's (CC BY 4.0, 43 electronic kits), strokes
that stand clear: the levels of eight bands from 400 Hz to 18 kHz at the stroke and
50 to 600 ms after it, the median of 26 crashes, 100 rides and 79 bells. The sound
here called the crash was the bank's one cymbal and called a ride: it misses a
recorded crash by 5.8 dB in the mean, a ride by 10.6 and a bell by 10.1. The ride
misses a ride by 2.4 (a crash by 5.3) and the bell a bell by 2.0 (a ride by 5.3).
4 to 14 kHz, dB under the stroke's peak, bank and recorded:

```
           250 ms      400 ms      800 ms      1.2 s       1.8 s
crash       5 / 8       7 / 7      14 / 16     19 / 22     31 / 31
ride       19 / 17     24 / 21     38 / 36
bell       20 / 22     29 / 27
```

Beside a hihat struck as hard a recorded crash's first 100 ms stand 4.7 dB higher, a
ride's 2.2 and a bell's 1.5, the median over 37, 144 and 51 takes; the bank's 2.9,
1.5 and 1.5. Levels re peak at 50/100/250 ms and the first half second's RMS at full
velocity: crash -13/-14/-16 and -26 dB (-12/-13/-15 and -25 as the one cymbal, six
strokes for three), ride -22/-24/-30 and -30, bell -22/-25/-33 and -31. The crash's
partials stand 2 to 8 dB over the wash about them and the ride's 5 to 8 (46 ms from
30 ms after the stroke, a partial's bin over the median bin within 250 Hz, the mean
of its strokes).

Tempo is clamped to 40–200 BPM, the floor low enough for a 3/8 or a slow 4/4
at its own tempo (the rip tracks beats in 80–200 and names a bar's tempo
within the wider range). Tempo changes can wait for the next beat;
patterns can transition immediately or quantized to the bar. The incoming
pattern plays at full level from its first trigger while the outgoing one's
ringing tails fade out, over at least 256 samples so none is hard-cut; a slot
holds three players, so a transition arriving while the last one still fades
retires a second tail rather than cutting the first. A change with no fade,
as a song makes at its bar lines, fades nothing: the incoming pattern plays on
the outgoing one's player, under the notes it still rings. A reveal builds a
rising tier up from as many tracks as the outgoing pattern sounded, adding one a
bar, so a build-up never starts thinner than what it replaces. Slot 2 substitutes a
seeded fill on the last bar of each eight-bar phrase and restores the previous
pattern on the downbeat. The fill is on by default; `SetAutoFill(false)` turns
it off.

Drawn music comes from groups. A pattern's `role` (rhythm, melody, fill or
bass), `groups` and `tiers` place it; `Start` builds each group's pool per tier
and role from the registry. A group's bass patterns are its anchor: a tier change
keeps the bass that still covers the tier and redraws rhythm and melody, so what
the group plays follows what it played before. The sequencer holds one group,
moving only when it does not cover the tier; each phrase downbeat swaps one drawn
slot, melody, rhythm and bass in turn, to another member of its pool, once four
bars have passed since any drawn slot changed; and after four phrases every drawn
slot moves to another group behind the phrase's fill: the group this run has
moved into least, and not straight back to the one before, so every group plays
before one returns. A draw takes the theme played least this run, a motif's
members in the pool or a pattern that names none, then that theme's member
played least: a held tier works through its ideas before one repeats, however
many patterns each has.

Three ideas organize the drawing, from the outside in:

- **group**, a style: one bass figure and kick feel, with its own rhythms,
  melodies, basses and fills (`groups`); every drawn slot moves to another
  together after four phrases;
- **tier**, how much is going on, calm to peak (`tiers`), which the embedder sets
  (`SetIntensity`), as vif's conductor does from the action under hysteresis;
- **motif**, one melodic idea at five weights, one per tier, within a group
  (`motif`): the ladder a melody climbs and descends as the tier moves; a phrase
  variation moves to another motif, after a rest bar.

So a tier change keeps the melody's motif and takes its member at the new tier,
which for the shipped themes is the line stated alone, then varied over a
layer, then over a fuller one, and only a phrase variation changes the idea: the
melody then fades out through the fill bar and the new motif enters alone on the
downbeat, while a downbeat the four-bar rest holds still moves nothing and the
melody plays on into it. A melody change quantized to the bar lands on the end of
the pattern's own cycle, so a four-bar theme is heard through. Fills come from
the same group and tier. A slot placed explicitly is left alone.

Harmony holds root note, scale, and chord progression. Pattern degrees resolve
through the current harmony at trigger time. Setting the key, or the progression
already held, mid-run keeps the chord the bar is on, so the chords stay in step
with a phrase written across them; another progression starts from its first
chord. With the same seed (`SetMusicSeed`) and identical bar-aligned command
schedule, generated music is reproducible; wall-clock arrival relative to bars
is not a replay contract, but draws and steps roll on separate streams of the
seed, so a bar of skew between two runs moves no later draw: the arrangement
holds where the notes under it differ.

## 8. MIDI files

MIDI goes through one table, `midiInstruments` in `midi.go`, a row a shipped
instrument: a kit piece's General MIDI keys on the drum channel, the first the
one written, and a voice's program with the families of eight programs read back
as it (pianos, chromatic and pitched percussion the piano, basses the bass,
guitars and plucked strings the pluck, organs, strings, ensembles, pads and
effects the pad, brass, reeds, pipes and synth leads the lead), so a program no
row writes plays on its family's voice. A tom is written on the low-mid tom (47)
and read from General MIDI's six, a crash on 49 and read from both crashes, the
splash and the china, a ride on 51 and read from both rides, its bell on 53; a ride
and its bell stay in the hihat's row too, so read as the three lines
(`MIDIScore.Hits`) they are the hihat's, the line the frame model hears them on, and
over every drum (`MIDIScore.Song`) their own, the later row winning (`midiDrum`). A
voice a document added is written on
the program of the shipped voice nearest it, its wave first, then its genes
(`midiProgram`). A transcript's line is written on the program of the family that
names it (`midiFamilies`): a piano's the grand piano, a guitar's the nylon guitar,
a singer's voice oohs, strings' the string ensemble, winds' the clarinet, a
synthesizer's the sawtooth lead and the bass's the acoustic bass; a line of no
family, the melody and the under among them, the lead's.

- Writing (`WriteSongMIDI`, `WritePatternMIDI`): a type-1 file whose first track
  holds the tempo, the key signature and the song's meter as its time signature,
  then a track a pattern track by slot, instrument and order, each note its steps
  long at its velocity, resolved through the song's harmony as the sequencer
  resolves it; a drum a sixteenth on channel 10. A pattern is a song in its meter
  that plays it once through. Probability, humanize and tuning are not written.
- Glides: a step's `bend` is pitch bend across its note, its channel's range
  set by RPN 0 to the least of 2, 12 or 24 semitones that holds the lane's
  largest bend and a lane that glides on a channel of its own, as a channel
  bends every note it sounds; `MIDIScore` reads a note's bend back as `bend` and
  `bend_at`, to the hundredth, where it moves a quarter tone or more. `WriteMIDI`
  writes a transcript's the same way, a line a channel.
- Reading (`MIDIScore.Song`): the file's parts quantized on its ticks, a step its
  sixteenth at its first tempo folded by octaves into the sequencer's range, as
  `MIDIScore.Rip` folds; a pattern a part a bar, named and shared between bars as
  `Rip.Song` names them (§9), the drum channel the beat, a part on a bass
  program the bass and the rest the melody, a track a line, each note at its
  velocity and length; and the song that plays them, in the meter its music
  starts in and the key signed or the key the notes hold. A signature is read at
  the folded tempo (`foldMeter`) when the file's falls outside 40–200: 3/8 at
  30 is 3/4 at 60, as a bar is the same time and a step a sixteenth at the
  tempo played; one no bar of the grid holds is read in 4/4. A bar of another
  meter, or cut short by the next signature, names its meter at its head, and
  a bar the tempo map changes names its tempo, so the song plays the file's
  changes (§7). It returns what it could not keep, a line each: a meter no bar
  holds, a program played on its family's voice, a key the kit lacks, notes
  merged, cut or left out.
- `ReadMIDI`'s transcript (§9) is the same with or without the programs, keys
  and signatures the reader takes for a song
  (`TestReadMIDIReadsTheSameTranscript`), but that each note carries the program
  its channel was set to at its start (`RipNote.Program`, -1 where the file sets
  none), so an ensemble's parts stay apart after the lines fold them.

## 9. Ripping a recording

A `Ripper` listens to a recording (`WAV`, `Samples`) and estimates what the
sequencer would need to play it: the tempo, the meter and where the bars fall,
the key, the chord root each bar leans on, and per bar the kick, snare and hihat
hits and each line's notes, a line a player heard, the melody first, and the bass,
as steps of the sixteenth grid (`Rip`), a line holding every pitch struck at a
step, so a chord keeps its notes. A front
end (`RipFrontEnd`), `ripmodels`' frame model and any notes model beside it,
hears the recording into frames (`RipFrames`): per frame the onset strengths,
each pitch's salience and the chroma, and what else the models' heads say. The
decoders read the frames alone into the grid, the hits and the notes; where the
front end hears strikes, the accounting holds the notes to the recording under
the installed scores or a judge (`Ripper.Judge`), and where the notes model says
what plays each pitch, each note is told its voice. A stream (`RipStream`) does
the same as the recording plays. A caller compresses a rip into patterns and a
song, fits voices to its transcript through the engine's renders and hears a
render against the recording (`Fidelity`). The whole is drawn, with the searches
stapes runs over it, in stapes' [rip design
§2](https://github.com/lixenwraith/stapes/blob/main/doc/rip-design.md#2-stages).

A front end tells apart the pitches of a range (`RipRange`) and its frames say
which (`RipFrames.Range`, `Pitches`): the analysis E1 to C7 (`RipMinMIDI`,
`RipMaxMIDI`), the models the piano's, A0 to C8 (`RipPiano`). The decoders, the
accounting, a judge's rows, the stream and `Fidelity` take the pitches from the
frames and from no constant, and a rip says its own (`Rip.Range`). The analysis
keeps E1 to C7 and its windows of 2,048 and 8,192 samples: its bass is the
strongest pitch of its register, so more pitches there would move its rips.

`Patterns` writes a rip as patterns of up to four bars, named `<name>_beat_<n>`,
`<name>_melody_<n>` and `<name>_bass_<n>` in a group of their own and no tier.
`ReadWAV` reads the file, any PCM or float width. A `Ripper` with a `Grid` pins
the tempo and the downbeat, as a render's are known, in bars of its `Meter` or
4/4; a grid with a negative downbeat pins the tempo alone, the beats tracked at
it and the bar line decoded, for a recording whose tempo the listener knows or
wants on another metrical level. `Ripper.Meter` alone pins the meter and leaves
the rest to decode.

The analysis is the tests' harness alone, reached by `RipTestHarness`: no rip a
person runs reaches it, a `Ripper` with no front end being refused at every entry
(`WAV`, `Samples`, `Hear`, `Sound`, `NewRipStream`), and it is to be removed
([todo](todo.md#retire-the-analysis)). `RipHarnessKeys` are the parameters only
it reads (`kick_share`, `snare_share`, `snare_noise`, `hat_share`, `harmonics`,
`harmonic_decay`, `compress`, `second_voice`, `cross`): a set that names one
loads, and no rip with models reads it.

The analysis runs at 22.05 kHz over 93 ms frames every 11.6 ms, each split into
a harmonic and a percussive part by the medians across time and across frequency
around it. It reads the recording's tuning first (`Rip.Tuning`): over windows
four times longer, every spectral peak votes its offset from the nearest
semitone, and the pitch table is read on the mean offset, so a clip tuned forty
cents flat, where every note sits between two semitone rows and wobbles between
them, reads as one in tune. The percussive onsets, each drum's band against its
own peak with the kick's counting double, give the tempo (autocorrelation from
240 BPM to 60 under a log-Gaussian prior centered on 120, the peak placed
between its neighbors, the first lag's too where the lag under it scores no
higher, folded into 80–200) and the pulses
the bars are read over (a dynamic program loose enough to follow a tempo that
moves). A figure whose only repetition within the search is a pair of notes
nearer than 240 BPM (two eighths at 128 opening a bar of 3/4) is read by
another lag: a narrow class given up for a search that holds no lag near zero,
where one never returned on onsets farther apart than its slowest. The tatum,
three pulses a beat when the beats hold onsets on both their thirds (a swung
beat sounds near its second third alone), else the finer of two or four whose
lag is a peak of the onset autocorrelation at least half the beat's, each
spanning 140 ms at least, else the beat itself (`tatum`). A hit is a kick by
its rise under 100 Hz, a hihat by its rise above 5 kHz, a snare by the middle
with some noise above 5 kHz, and may be two drums at once. The bars are a path
over the pulses (`barPath`): each a whole bar's pulses, or within two of them
where the tracker added or lost one, at a cost per pulse (`bar_move`) that only
the bar's own cues pay, since a slipped bar moves every line after it, scored for the time
it covers by its comb, the mean onset on its sixteenths read as fractions of
its span, and its line's cues, a kick and no snare on it, the snare on the
felt backbeats, the key's root in the bass over the first beat, the change of
chroma over four beats from the line against the four before (silence, before
the recording began), how much its pulse stands out as a beat against the
pulses around it, and how much more
often a bass note starts on it than on the bar's other sixteenths. So a
played take's ritardando stretches the pulses, not the count, and the line
keeps its place through it. The bars reach what the recording holds: a note, a
hit or a beat the beat head marks over a half more than half a step before the
first bar line opens a pickup bar before it, as long as the first, as often as
it takes, into the time before the recording when it begins inside that bar
(`Rip.Downbeat` is negative then), and one within half a step of it lies on it;
over a whole recording, a note or a hit past the last line, or a beat more than
half a step past it, lays a bar after it, as long as the last (`closing`), but on
the last half window of frames, which runs off the recording's end and clicks
where it was cut. So what it begins and ends with is laid with its beats and its
chords, a stream's last bars at its end. What is heard on its first frames keeps
its nearest step, which can lie a frame or two before the start, and a step is
stated at the start where it lies before it (`Rip.stepAt`, as `Stages` reads it,
and `Hits` where a rip has only its bars), so of what a rip states only the pickup's
line and beats lie before 0. What the front end hears before the recording first comes
within 80 dB of its loudest block, a model's hits in the silence, is dropped first.

The key is named once the bars are (`keyOver`). Its scale is the one whose tones
hold the most of the chroma summed over the recording, less what lies outside
them (`scaleFit`), which a minor and its relative major, or a mode and its
others, share. Of the keys that fit best, it is the one whose tonic chord, as
`chordOf` names a bar's chord in that key, the most of the music's bars rest on
(`key_bars`), a bar of the music holding half a bar's at least, the upper
median of the bars' (`key_bar`); then the chroma's lean to the tonic, its share,
half its fifth's and the bass register's (`tonicLean`), then the table's order.
The first and the last of those bars weigh as any other, since a recording cut
from a longer piece opens and closes anywhere
(stapes' [rip training §11](https://github.com/lixenwraith/stapes/blob/main/doc/rip-training.md#the-key)).
The bar lines' cue reads the chroma's key before the bars are known (`keyOf`,
the fit and the lean summed). Nothing pitched reads C major, as it did.

The meter is a choice among readings of the pulses (`readings`), each a bar
of so many pulses decoded as above, the snare's backbeats on its felt beats (a
compound bar's dotted quarters). Pulses two or four a beat read 4/4 then
3/4; three a beat, the beat a dotted quarter, read them at three halves of
the tempo (the pulses sixteenths at three quarters when that passes 200);
6/8 is read beside 3/4 as a name for its bar, never as a bar of its own. The
first reading holds unless another's path scores over it by `meter_margin`
(0.35), or by twice that for a bar a whole number of the best's. Within that
margin, a reading at the best's tempo whose bar is no whole number of the
best's takes it when the music repeats more at its own bars (`repeats`): one
minus the cosine of each sixteenth's chroma and onset with the one a bar, two
and four bars on, averaged, lower by `repeat_margin` (0.03); or when its bars
lie nearer their nearest other bar by the share `near_margin` (7%; `nearest`:
each bar's `BarDistance` to its nearest, over the notes and hits quantized on
the reading's bars, averaged) and it repeats more by `near_repeat` (0.015).
Music repeats at its bar and the bar's doubles, where another meter's bars fall
out of step, so a waltz whose kick and bass strike every quarter, which leaves
its lines no cue, still reads 3/4. The path's weights (`bar_line`, its line's
cues beside its comb; `bar_beat`, its pulse standing out as a beat;
`bar_accent`, the bass on it; `bar_move`) and these margins are parameters,
their defaults the values the decoders were written with, for a search over
truth of every meter to set (stapes' `tune ... truth`). A bar read as 3/4 is
named 6/8 when the 6/8 reading of the same bar scores higher once the onsets on
its other felt beats are added, its second dotted quarter against the waltz's
second and third beat (a cue kept out of the path's score, where it read
strummed 4/4 as 6/8). Under six bars of 4/4 (`ripMeterBars`) a clip reads 4/4 as
tracked. A pinned meter is read alone.

The bars are then named (`name`), the bar the audio's and the name a
convention, since a 6-pulse bar at 1.2 s is one sound as 3/4 at 147, 3/8 at
73 and 6/8 at 147: a bar of 6 or 8 tracked beats halves the tempo (3/4, 4/4),
of 2 beats or 3 eighths doubles it where that fits (4/4, 3/4), a compound bar
of tracked triplets at a fast tempo is the simple meter at two thirds (a jazz
waltz tracked on its swing), and a bar with no drum part (a snare every other
bar or a hat every bar at least; kicks alone may be a bass's attacks) whose notes start on no sixteenth of the beat, once
their median lag is out, is named in eighths at half the tempo, 3/4, 5/4 and
7/4 as 3/8, 5/8 and 7/8 and 6/8 as 3/8, so the name is the same
whichever pulse the tracker locked on; a bar of 2 or 4 beats keeps its
quarter. A waltz whose notes are eighths and quarters reads 3/8 at half tempo,
the tempo a player reads being the eighth's (`FeltTempo`, §7), one with
sixteenth runs 3/4, and the pin overrides either.

Where the frames carry a beat and a downbeat head (`RipFrames.Beat`,
`Downbeat`: a frame model's posterior that a beat of the meter, and a bar line,
falls within a frame; `heard`), the beat is read from the beat head and the
line from the downbeat head weighed beside the cues, each read as a plain
tracker reads it, by its level. With one head alone, or neither, or a head that
is no posterior at some frame (a NaN), every decision is the above's, and so is
the grid where the heads give no reading, as a pinned bar longer than the beats
heard: offline the rip is that of the frames without them.

- **The tempo and the beats.** The tempo is how the beat head repeats: its
  autocorrelation over a lag's first four multiples, weighed 1, 0.8, 0.5 and
  0.6 as a plain tracker weighs them (`beat_comb_2` to `beat_comb_4`; the
  onsets' double is `tempo_comb`, 0.5), under the same prior, over
  the head on the onsets' scale (above its local mean, at unit deviation, so
  `tightness` weighs it as it weighs them). Half the beat's lag, whose odd
  multiples fall between the beats, scores under half the beat's, and no fold
  follows. The lag found is then cut to the finest beat the head marks
  (`finest`): beats tracked at it, their spans cut in two or in three, and the
  cuts taken as beats where the head on them stands from its level between
  them toward its level on the beats by `beat_cut_2` (0.7) or `beat_cut_3`
  (0.33), again from the cut lag. So the recording, not the prior, parts a
  beat from the pairs a head marking strong beats over weak ones repeats at
  most, and a compound meter's eighths, which the head marks as its beat, from
  their dotted quarter. Halves stop at 240 a minute, a quarter's bound: past it
  a guitar's eighths, which the head marks at half its quarters, would be
  taken. Thirds reach 480, a fast 6/8's eighths. The beats are tracked on the
  head. Tracked beats it ranks over the frames between no
  more often than chance (`claims`, `above`) are no beat it marks, and the
  onsets and the cues read the clip. A tempo the listener gives (`RipGrid`)
  stands, a quarter's.
- **The pulses** inside a beat are the beats' spans cut in the count `tatum`
  reads from the onsets. No decision reads them where the beat is heard, the
  five beats a first bar needs included: a line falls on a tracked beat, and
  the grid cuts each bar in its meter's steps.
- **A beat is the meter's own note**, as `Rip.Beats` lists it: a quarter in
  4/4 and 3/4, an eighth in 6/8 and 12/8, never the felt dotted quarter. So a
  reading is a bar of its meter's beats (`heardReadings`): four heard beats
  4/4 and three 3/4 at the beats' tempo, six 6/8 and twelve 12/8 at half of it;
  where that tempo is outside the sequencer's range the note moves by octaves
  (four beats at 352 are 4/8 at 176). A pinned meter keeps its name and moves
  the beat instead: a heard beat is its note moved by octaves into the range,
  cut into the pin's notes where longer (3/4 pinned over beats at 215 takes
  them as eighths, 3/4 at 108). Under a tempo given the beats are its
  quarters, where 3/4 and 6/8 are one bar the downbeat head cannot part, so the
  meters read are the note's the beat head marks: 4/4 and 3/4, or 6/8 over the
  quarters cut in two where it marks their halves surer (`claims`).
- **The bar lines** (`heardLines`) fall every bar's beats from the place that
  scores best over the whole reading: its bars' line cues as the path scores
  them (`bar`: the kick, the snare on the backbeats, the key's root in the bass,
  the chroma's change, the bass's accent) and the downbeat head summed by
  place, how far its mean at the place's lines stands over its mean at every
  beat (`bar_head`), each beat read at the head's highest within three frames
  (`ripHeadReach`). A beat on the recording's last frames is read at none: the
  head has not heard it, and counted as a line it sinks the place that tiles
  the recording. Where its margin between two places is small the cues
  decide, and a stretch where it is quiet adds little to any place. The comb
  is left out, its steps finer in one meter than another over the same beats.
- **The meter** is chosen as the cues' readings choose it, 4/4 first and
  another taken by `meter_margin` over it, twice for whole bars of the best's,
  so a waltz read 3/4 keeps it over 6/8's every other line; six heard beats
  are a bar of their own, not a name for 3/4's, and twelve one of their own,
  not two of 6/8's. Two rules are the heads' own. A longer bar is read only
  where the head at its lines stands over the head at the best's by
  `meter_head` (1, in its mean beat's level): a longer bar has fewer lines and
  more places for them, so its best place scores higher by chance, and a head
  that marks the half bar as it marks the line marks every line of six beats
  as of four, of twelve as of six. A bar that is no whole number of the
  best's, six beats against four, is weighed so; a bar of two of the best's
  against the best's lines along its own stretch (`standsOver`), since its
  phase can leave out a line the head marks low, a recording's first, which
  the best must keep; and three or more of the best's bars are never read,
  twelve heard quarters being three bars of 4/4. And how a reading repeats
  (`repeats`, `nearest`) says nothing under six bars of 4/4, where the cues
  read no other meter at all: there the score alone takes a meter.
- **A bar holds its beats**, no more and no fewer: the path's slack of a pulse
  or two is not taken here, since what a slipped bar should cost against a
  head's posterior is a number nothing fits yet
  ([todo](todo.md#hear-the-beat-and-the-bar-line-on-trained-weights)).
- **The name.** The tempo and the meter are the heard beats', so `name`'s
  rules that undo the tracker's half, double and triplets have nothing to
  undo, and six heard beats stay 6/8, three 3/4 and five 5/4, drums or none:
  the head marks the meter's own beat, and a guess from the notes that the
  beat is an eighth halved the tempo of a drumless waltz it had read right.
- **The stream** holds its first bars once its heard beats fill six bars of
  4/4, read as offline, and counts each later bar on from the last frozen line
  on beats tracked on the head, or by the cues where its first bars' heads gave
  no reading: it consults the downbeat head for its first bars alone.

**The joint path** (`jointGrid`) decides the tempo, the bar line and the meter
as one path over the heads, beside the readings above, where the frames carry
them and the beat head ranks its beats over chance; frames without the heads are
the cues'. A state is a beat's place in its bar and its tempo, a quarter among 55
from 40 to 200 a minute 3% apart, the beat any whole frames within half that
of its tempo's, so the tempo moves within a recording. A beat on a frame scores
the beat head's log-odds there, at its highest within a frame, less those of
`joint_beat` (0.3), a line the downbeat head's within three frames (`lineHead`)
less `joint_line`'s (0.3), a frame the heads have not heard nothing, and a beat
in another tempo than the one before pays `joint_move` (100) for the log of
their ratio (`jointRun`: a byte a state a frame, the cells two sweeps a frame).
A path starts and ends on any frame, in one of the seven meters stapes' corpus
states, 4/4, 3/4, 2/4, 5/4, 6/8, 12/8 and 7/8, each beat its meter's own; the
best path's meter is read, one other than 4/4 only by `joint_margin` (3) over
4/4's, as a downbeat head that marks the half bar reads 4/4 as 2/4 and one that
misses a line a longer bar by chance. Its lines are the beats on a bar's first
place, each at the middle of the frames the beat head holds its peak on, the
last bar's end on at the last bar's beat where it falls within half a beat past
the frames; its tempo is the bars' median in quarters. A pinned meter is read
alone, a tempo given holds the path within 6% of it. Three minutes of 4/4
decode in 0.45 s and 7.6 MB.

**The grid is the one the heads agree with** (`grid`). At `grid_margin` 2, the
default, the joint path is not run and the grid is the readings' (the tracked
path), as before it. Under 2 the joint path's grid is decoded too, each laid
over what is heard (`reach`), and taken where the beat head's mean at its beats
and the downbeat head's at its lines (`heads`) pass the tracked one's by the
margin (-2 wherever it gives one), either where the other gives no bar, the
cues' where neither does; a rip says which (`Rip.Path`: `tracked`, `joint`,
`cues`, `pinned`). The heads favor the joint path's grid, which follows them
where they mislead (a downbeat head marking the half bar, a beat head an
eighth), so a kind of sound's set turns the choice on (stapes' sets a kind).
A stream holds its first bars' path and meter and, where they are the joint
path's, goes on from each frozen line on that path in that meter, its tempo
starting at the last frozen bar's, the downbeat head read at every bar.

Pitch salience sums a candidate's partials, the bass register's from its first
three, read from a window four times longer as well as the rip's own, the two
combined by their geometric mean so the long window tells the semitones apart at
110 Hz, where the short window's main lobe spans two, and the short window says
when a note starts and ends; the melody's salience has the bass's partials
canceled, and those of a neighbor nearly as strong, the other bin of a wobble,
so a bass's octave does not read as a melody note. A hidden path through the
frames, scored against the costs of moving and of starting or ending a note, is
cut into notes, which land on the key's nearest degree with the semitones left as
an accidental, the notes' median lag against the beats taken out first, since a
pitch path starts a few frames after the attack the beats sit on. Where the
frames hear no strikes, as the analysis's, the melody register is decoded as two
lines at once, a path over pairs of pitches where each
line pays its own costs of moving and of starting or ending, no pair a unison, a
semitone or a harmonic interval apart, and the first line paying `cross` a frame
to be the quieter, so it is the line the ear follows and the second the one under
it through a crossing or a short rest; the second line's notes are kept where
they reach `second_voice` of the first's strength, so a slow line under a pluck
is heard too, on a line of its own (`RipBar.Lines`, `Rip.Lines`), a track of its
own in the pattern and a voice of its own. The decoder follows the louder line,
and the lead is often the softer, so where the front end says nothing of who
plays, the two lines' notes are then parted again by what a line keeps, its pitch
from note to note, the length of its notes, their strength and no two at once
(`streams`); where it does, every note goes to its player's line (below). Two
partings that cost the same are compared from the last note back by the last note
so far of the line each note is not on: at the first note where that differs, the
earlier in time order wins, a line not yet begun before any, so one input gives
one parting every run. The lead is the line a rule names (`Ripper.Lead`): by
default the singer's where the front end hears one, else the busier, the one with
the most notes for its sounding time; or the busier, higher, lower, louder,
softer, longer or shorter in its notes. The bass line is decoded up to A3, over
the melody's lowest rows: a reached note the bass line does not continue is not the
bass's, and a note both registers hear goes to the line it continues, the one
whose nearest other note is nearer in pitch, so a bass line that climbs over E3
is not cut and a melody that dips keeps its note.

Two transcripts of one piece are compared by `MatchNotes`: the pitches in order,
under the transposition that matches most, find a time map, the melody
register's as one line unless the bass's places more notes by pitch and onset,
so a register of a few pairs leads no map, each point the median of the matches
around it with as many either side, so it lies on any steady tempo and follows
one that drifts, and each line's notes then pair with notes of their pitch
within 0.1 s of their place, the most pairs there are and of those the nearest,
so a note far from its place does not count, the melody register's also as one
line (`Agreement.Register`), and every note as one line (`Agreement.All`), of
notes given with a pitch never fewer than the lines, the count by pitch and
onset: a guitar's or an ensemble's truth files its notes by another rule than
the rip does, so a note right in pitch and place counts there whatever line
either side filed it on, and a number that picks anything reads that count. A
truth annotated on the recording itself is on the recording's own clock and is
matched `timed`: no map fitted, no transposition tried, its seconds compared as
given, since a map fitted from the pairs within lines misplaces what the lines
part. A transcript against notes given as text a listener corrects by hand
(`ParseTranscript`: `at N bpm`, then a note a line), or as a rhythm tapped out
without pitches (`unit eighth`, `start 0.34s`, `melody (1-2-3---4-56---)x3
...`), matched by when the notes start among the notes those with a pitch leave,
so the lines given with pitches still match by pitch, or as a Standard MIDI File
(`ReadMIDI`): the ground truth the
numbers above lack. `ReadMIDI` reads type 0 or 1 under its tempo map, each note as
played: a sustain pedal's ring is the sound's, not the note's, as a score writes
it and as the corpus labels the loops it rings on. A track
named melody, under or bass is that line, and of the other parts (a track's notes
on one channel) the lowest is the bass when its notes center under E3, kept whole
as the bass decoder settles a line that climbs over it, the rest the melody then
the under in file order; a further part's notes are the transcript's too, of no
line (`RipNote.Further`), matched in the melody register as one line or, under
E3, in the bass's, and left out of the score's rip; the drum channel's kicks,
snares and hats are hits (`RipHit`), a ride, tambourine or shaker a hat, and its
other strikes (a tom, a crash) onsets of no line (`MIDIScore.Struck`), each
with the key it was struck on (`RipHit.Key`).

`ParseTranscript` compiles its patterns on its first call, not as the package
loads: a probe importing the package read the package's init at 130 to 180 µs and
628 allocations, then 11 to 20 µs and 12 (`GODEBUG=inittrace=1`, medians of 15
alternating runs), and links no regexp unless it parses, 301 KB less.

`MatchHits` lays the hits on the rip's own (`Rip.Hits`, each where it was heard, or
a step placed on its beats where a rip has only its bars) under the stretch and
offset that match most, each within half a step, or timed as they stand: a groove
matches as well a whole number of beats off.
`MatchStruck` lays strikes so by their time alone, whatever drum either side names,
over instants (`Instants`): a strike and those within a gap of an instant's first are
one, so what is struck together counts once and a roll does not.
`MatchBars` scores the rip's bar lines, which no note's map sees and on whose
phase every pattern the rip compresses into turns, against a truth's beats and
downbeats in the recording's seconds (`BarScore`): its median bar over the
truth's (`Ratio`, `Same` within a tenth), the share of downbeats with a line
within an eighth of a bar when the bars are the same, the median offset of the
nearest line in bars (`Phase`), and the share of beats with a rip beat within a
quarter of a beat, with the beats before the first downbeat and after the last,
the grid's edges, and those of them it lacks (`Before`, `After`). A score gives its beats and bars under its time signatures
and tempo map, placed on the recording by the agreement's map (`MIDIScore.Beats`,
downbeats from the first full bar), and a JAMS file its `beat_position`
annotation in the recording's own clock (`ReadJAMSBeats`, as GuitarSet's,
position 1 a downbeat).
An agreement keeps the pairs it matched (`LineAgreement.Pairs`,
`HitLine.Pairs`), and what a truth says past pitch and onset is read over those
matched by pitch and onset, each a reading of its own. `Ends`: a note's end is
right within a fifth of the given note's length or 50 ms, the more of the two,
as MIREX's note tracking takes offsets, the given's placed by the map, and each
end's offset is kept in the given's lengths; read against a recording that ends
(`Agreement.Until`), a given end past it is read at it, as nothing heard there
ends later, and counted with those of them wrong as given (`Past`, `PastWrong`),
which the stages read alike. `Levels`: a velocity's dB over the
given's, less the median of its group's, right within 3 dB, half the step
between two dynamics; the group is the recording for notes, whose front end
reads it at its peak, and each drum for hits (`HitsAgreement.Levels`), which a
rip reads against its drum's loudest. `Parts`: the lines, melody, under and
bass, against the parts a truth names (`RipNote.Part`) as BCubed reads a
clustering against classes, each note's share of its line's notes that are of
its part and of its part's notes that are on its line, so neither side's names
nor how many lines it has enter. `MatchKey` reads the tonic by its pitch class
and the scale, and a miss by its kind (`KeyMiss`): the tonic in a scale that
holds the truth's or is held by it, as a minor holds its pentatonic, the
truth's tones under another tonic, as its relative major's, or else.
`MatchChords` reads a second of the chords given (`RipChord`) right where a bar
of the rip's names its root, its `Progression` degree's in the rip's key, which
is all a rip says of a chord, and wrong where no bar lies.
A rhythm's note gives no end and no velocity, nor does a given velocity of zero
or under.
A rip asked (`Ripper.Stages`) keeps what each stage of the decoders made,
dropped or moved of its notes and hits (`Rip.Stages`, a `RipChange` each, in
the order they ran): the strikes, with each strike surer than a half they
started no note at and why (`RipWhy`), the glides, the path,
the bass's own-pitch and steady-rise rules, the settling, the accounting, the
music's start and the highest key, then each drum's picks and the bars they are
laid on; offline only, and what it decodes is the same. `ReadStages` reads it against an
agreement (`StageReading`, a count by stage): a note given that the rip lacks
at the first stage after which no note of its pitch starts within the
matcher's window of it, counted from the first stage that made a note, with
why the strikes refused the strike nearest it where they lost it, and a twin's
where a note of its pitch stood there to the end; an added note at the stage
that last made it; a wrong end of those matched at the first stage that left it
wrong; a lost hit by what became of the picked hit nearest it within the hits'
tolerance, dropped at the music's start, named a cymbal or a clap or none picked, and in a
rip that has only its bars outside them, on a step another holds or laid more than
the tolerance off.
`NoteLevels` reads how loud the recording plays each note given, its first
harmonics' peak around its onset placed by the agreement's map (`Agreement.At`,
through the notes the line leading it matched), so the notes heard can be counted by
level as well. A file read is a rip of its own too (`MIDIScore.Rip`): its notes
quantized on its ticks, its first tempo folded by octaves into the sequencer's
range, bars of its first time signature read at that tempo (§8) from where it
starts, the key named as the analysis names it (`keyOver`) over its notes'
pitch classes, the bars' too, and a note outside
E1 to C7 dropped; each line plays on the shipped voice its program plays on
(`MIDIScore.Voices`, through §8's table). `WriteMIDI` writes a transcript the
other way, a track a line that holds a note on its family's program and the drums
on the drum channel at the rip's tempo, a hit on its key or its line's first, a note's glide
as pitch bend (§8), and a key its line still holds ended where it is struck again, as a
song's (a note-off names no note), to correct in a sequencer. The song a rip
compresses into carries the recording's tuning (`SongDef.Tuning`), and the
engine plays or renders it there (`AudioEngine.SetTuning`), as a voice fit
renders its candidate notes there (`RenderNoteAt`), so a render stands beside
the recording at its own pitch.

`RipParams` holds every threshold, each with a range (`RipGeneRanges`) and a
place in a gene vector (`Genes`, `RipParamsFromGenes`); a `[rip]` table in a
TOML document carries a set (`LoadRipParams`, `MarshalRipParams`), each key in
its range: `onset_min`'s reaches 0.9, as a frame model sure of its drum hits
wants its bar far above the analysis's 0.1, and `struck`'s 0.999. The bars' weights and
margins are among them (`tempo_comb`, `beat_comb_2` to `4`, `beat_cut_2`, `beat_cut_3`, `bar_line`,
`bar_beat`, `bar_accent`, `bar_head`, `bar_move`, `meter_margin`, `meter_head`,
`repeat_margin`, `near_margin`, `near_repeat`), each at the value the decoders
were written with, so a document that names none leaves a rip without the
heads as it was, the joint path's (`joint_move`, `joint_beat`, `joint_line`,
`joint_margin`) and the grid's choice (`grid_margin`), and the key's
(`key_bars`, `key_bar`), and a document that names no shortest note of a piano's
or a singer's (`min_piano`, `min_sung`, below) holds both to `min_note`. One is no
gene, so no search moves it: `highest_key`, the highest MIDI key a note is written
at, an instrument's top that a kind of sound's set names, none by default. A note
over it is heard by every stage, its brightness and its line's voice measured with
it, and left out where the notes are laid on the grid and written, so no other
note, step or voice moves.
`DefaultRipParams` is the hand-set start.

`min_note` is the shortest a struck note lasts, whoever plays it, but for a piano's
and a singer's where a set names their own (`min_piano`, `min_sung`; 0, the default,
names none): one figure held a piano's short notes on past their ends and let a
singer's false ones, shorter than sung notes are, stand. The player is the
family of the highest share the notes model says of the pitch over `min_note` of
frames from its strike, each weighed by the pitch's salience there (`least`,
`playedBy`); a note told of on none of them is held to `min_note`. What a strike
starts is written that long at least, and a strike a judge brings back whose pitch
sounds no longer is none. Through trained models on 29 lists of held-out recordings
and mixes of them, `min_piano` 0.0383 s and `min_sung` 0.1312 s beside a `min_note`
of 0.085 s under a kit and 0.074 s without, against the same sets naming neither,
each difference over the same recordings (`all`: every player's notes):

```
                                             recordings  neither   both   difference
a piano alone                    ends right          29    0.601  0.705  +0.103 ± 0.049
                                 found               29    0.826  0.832  +0.006 ± 0.002
a piano, a bass and a kit, all   ends right          57    0.647  0.722  +0.075 ± 0.032
a singer in a band               ends right         153    0.586  0.642  +0.056 ± 0.018
                                 found              153    0.446  0.432  -0.014 ± 0.009
a piano under strings            ends right           24    0.443  0.366  -0.077 ± 0.024
```

The last is the one row of 2,114 worse by over twice its interval, on a set whose
labels take a note's length from the score; 14 are better, and no other player's
notes and no drum moves.

The engine grades a set itself:
`RenderMusic` plays registered patterns offline in a meter, `ExpectedRip` is the
rip a perfect listener would make of them (`ExpectedRipBars` of a timeline under
its heads, each note at the step sounding nearest its onset, from `ExpectedEvents`,
every note and hit with the sample it sounds on and the samples it is held, the
truth a rendered loop is labeled with), and `CompareRips` scores a rip against it, tempo within two BPM, the bar lines it shares, and the drums, melody and bass
as the harmonic mean of recall and precision per step and pitch, the steps
counted from each one's first bar, so a rip in another meter is graded on where
its notes sound. `Fidelity` grades a render
against the recording itself rather than against its rip, which cannot see its
own mistakes: both are heard through one front end into a `RipSound`
(`Ripper.Sound`: the frames, the log-mel bands and the beats, a rip's or a pinned
grid's), paired bar by bar on each one's own beats, and the cosine of their pitch
salience, of their mel bands and of their onset strength over each beat is
averaged, each one where they sound alike.

The other front end, `ripmodels`, hears with a frame model: a transformer over
the band frames (`BandFrames`, below), whose heads say per frame what struck,
what sounds, which pitch is struck or let go and how hard (`RipFrames.Strike`,
`Release`, `Velocity`), the wave and voice genes (`VoiceDef.Genes`) the note is
played with, so a rip through it also names the voices its registers were played
with (`Rip.Voices`), the family playing the highest note (`RipFrames.Family`,
shares over `RipFamilies`: piano, guitar, voice, bass, strings, winds, synth,
drums or unknown), which no decoder reads and stapes reads for a recording's
kind, and the beat and the bar line (`ripmodels.HeadBeat`, `HeadDownbeat`). A
head is read by its name wherever a
file lays it: a file without one of `FrameSpec`'s twelve, or with one of another
size, is refused by the head's name, and a head no decoder reads is ignored.
Every head added since those twelve is optional, its decoder running without it,
as the two of what is struck of no pitch are (`HeadStruck`, `HeadStruckVel`,
which a model gives both of or neither) and the three of a kit's pieces, a tom, a
hat and a cymbal, named as the trainer names them (`HeadTom`, `HeadHat`,
`HeadCymbal`, all three or none; `RipFrames.Pieces`, in `RipPieces`' order), and
which cymbal it is, a crash, a ride or the ride's bell (`HeadCrash`, `HeadRide`,
`HeadBell`, all three or none; `RipFrames.Cymbals`, in `RipCymbals`' order), and a clap
(`HeadClap`, alone; `RipFrames.Clap`).
`FrontEnd.Gives` says whether a head is read, as frames kept before it was lack it.
From strikes both registers' notes start where a pitch is struck, as hard
as it was, and last while
it sounds or until it is let go (`Release`, the pitch ringing on as far as a new
strike goes), any number at once, in place of the two-line path, which stays on
the notes a pedal leaves ringing; a low note's strike must clear the surer
`StrikeLow`, as every attack rings a body's or a room's low mode (a guitar's at
about 104 Hz, whatever the note); a strike starts none when its pitch never
sounds, when it is a stronger strike's partial in the register, or within
`StrikeGap` of the start of the pitch's last note, and one under `StrikeAgain`, or
under a strike a tone either side, leaves the pitch's sounding note ringing. A
pitch surely struck twice within `MinNote`, as a notes model often marks one start,
is one note, from the surer strike. The bass line's own
notes stay only where no strike sounds, for 0.15 s at least and at 0.8 of the
register's reference (`lines`), as a plain bass is struck softly. A note's velocity
is the head's moved by the loudness of the second around it against the recording's
median, up to 12 dB (`dynamics`), as the heads hear each frame over its own level
and so a soft passage's notes as hard as a loud one's. A low note whose
own pitch sits more than 10 dB (`ripOwnPitch`) under its next partials, read at the
frames' tuning as the partials below are, goes (`ownPitch`): a harmonic
stack hears a shadow a fifth or an octave under a real note, which shares its
partials and not its fundamental. So does one that rises under 6 dB over its
pitch's steady level at each of its first three partials, the level a fifth of
the recording's quarter seconds sit under (`steadyRise`): a tone that never
stops, as the mains hum under a phone's recording, reads as a held low note,
while a bass note the phone thins rises at its second or third. The registers'
notes are then held to the recording (`account`): each note's harmonics, sixteen
under 6 kHz, are read off
the rip's frames from before its start to its end, and one template a pitch,
the share of each harmonic in its sound, with one activation a note, free to
rise through its attack and only to swell slowly after, and a floor a frame,
are fitted to them all together by multiplicative updates of the
Kullback-Leibler fit, a template shared with its neighbors within two
semitones where a pitch's notes are few. What the fit says of a note over its
first eight frames, the share of its points that are its own sound, what of
its fundamental and of its odd harmonics the others leave unexplained, the
rise of the sound at its harmonics over the frames before, its share over its
whole span and its level against the loudest notes, and the memory a listener
keeps through a louder note (`memStep`): the sound at each of its first six
partials no other pitch's partial sits on, read as a complex amplitude on the
eight frames before the attack's smear and the eight after it with the other
reported pitches' partials within the window's lobe fitted out of it, a line
through each side in level and in phase, and the step between the lines at
the attack in the sound before, so a pitch struck again under its own ring
reads a step as large as the new sound in whatever phase it adds, and a ring
that only sounds on reads none, is
weighed with the heads' sureness in a logistic score set on graded recordings,
and a note under the bar goes: a pitch struck again that its ring explains, a
partial of the note under it, a shadow without a fundamental of its own; a kept
note sounds on through a dropped restrike that started where it ended. A note
held a second or more, seven tenths of whose harmonics the fit cannot see as its
own, under the floor or a third of them another pitch's, is a soft line under a
chord and stays on the heads' word. Two notes of one pitch at one start are one, as the strike and the bass
line's path can both report a note. Then every strike over the bar the decoder dropped, a stronger
strike's partial, a pitch it heard not sounding or a ringing pitch struck under
`StrikeAgain`, is judged the same way against the notes kept, with an
activation of its own alone, and comes back where its sound is its own, unless
its pitch still sounds, which is the decoder's `StrikeAgain` to judge, as neither
the fit nor the memory tells a drone's pulse from a soft restrike, and
candidates admitted on one cut it; the decoder's rules stay,
since they sort the strikes into two populations the score weighs apart, and
strikes judged all together let a bass note's partials take its sound. A front end's drum strength is how sure it is, so a
drum it never grows sure of stays silent, where a bar set against its own loudest
would raise its doubts to hits, and one striking under four times a minute is no
part (`drumHits`). Where it says what is struck of no pitch and how hard
(`RipFrames.Struck`, `StruckVel`), a rip keeps every such strike, a drum's or no
drum's (`Rip.Struck`, a `RipHit` each): the peaks over `struck`, which starts where
the trainer's weight on a strike puts one at even odds, the surer of two within
`onset_gap`, as hard as is said there and of the drum a hit of which lies within a
frame, the surest, or of none (`Drum` -1). No bar holds one, so what a song plays
stays the drums' hits, and a stream's bars carry none. Where it names a kit's pieces
(`RipFrames.Pieces`), a piece names a strike and never strikes: a hit of the hihat's
line is a cymbal's where, within two frames, the cymbal's head is over `cymbal`, and
a hihat's and a cymbal's, struck at once, where the hat's is over it too (each on the
line's velocity), and a tom, and a cymbal the line leaves, is its head's peak over
`tom` or `cymbal` where the struck head's peak over `struck` lies within two frames,
as hard as `StruckVel` says; the hat's head alone writes nothing, and the kick's and
the snare's lines are as they were (`pieceHits`).
Where it says a clap is struck (`RipFrames.Clap`) and the set names a bar for one
(`clap`, unset at first, and then no clap is written), a clap is its head's peak over
that bar, where and as hard as a tom is. A model taught no clap hears one as a snare or
as nothing of the kit's, so a hit of the snare's or the kick's line within two frames of a
clap is the same stroke and leaves its line, but where both were struck: the kick's stays
where its head is over the clap's bar too, the snare's where its head is surer than the
clap's. At a clap of E-GMD's train split the kick's head is over 8/9 at 0.96 of those
struck with a kick and at 0.01 of the rest, the snare's at every one struck with a snare
and still at 0.23 of the rest. Over 1,455 claps in mixes those two rules took 417 false
snares for 4 struck and 40 false kicks for 9; a snare held to the bar alone 363 for 1, one
that always leaves 504 for 16, and a kick asked to be the surer 41 for 16.
A cymbal keeps the name its head gave it, and is then heard for how it plays
(`hearCymbals`). Its ring is the power from 2.5 to 11 kHz 30 to 90 ms after it,
from where its sound rises (`hitStart`), over the 45 ms ending 10 ms before it,
read in the bins no harmonic of a note sounding over the three windows lies within
44 Hz of (the shorter window's lobe), and in every bin where under a sixth are free
(`ringReader`): a note's treble is not the cymbal's. The harmonics are left out
rather than taken off, as the accounting's levels stop at 16 harmonics under
6 kHz on 93 ms frames. Every hit keeps its time. A cymbal's hit plays whole
where its ring stands over the sound before it at all, and is otherwise a short
strike, its sound cut to 0.2 s (`RipHit.Length`, a step's
`length`); and as loud as heard, its velocity moved down 12 dB at most and never
up: a ringing hit's by the power it adds at 30 to 90 ms as a share of the
recording's mean power, against what the registered cymbal adds there at its
velocity as a share of a song's a rip plays at 16 dB under full scale; a short
hit's by the same over its first 20 ms, the median over those no other drum lands
within 45 ms of, where there are four, else none moves, nor any whose drum has no
sound registered. Reading the registered ride's twelve takes costs 39 ms of one core a
rip that keeps a cymbal, where the one cymbal's 18 of 2 s cost 204, and the crash's six
as much again where one is named.
Which cymbal it is written as, the surest of the three heads that say so within two
frames says: a crash, else a ride, its bell with it; a ride, as nineteen in twenty are,
where no head says. On E-GMD's test players, under a guitar, a singer or a band, three
rows learned on a trained frame model, every other weight held, named 0.77 of 871
crashes one, and 0.81 of what they called a crash was one, the rest a ride or, as often,
no cymbal; a bell they called a ride in 0.96, so none is written as a bell.
`tom` and `cymbal` start at the trainer's half-sure, as `struck` does, until a fit
sets them; a bar holds the toms and cymbals beside the three (`RipBar.Drums`, a lane
a drum, `DrumCount`), a rip's beat lays them as tracks (`Rip.Pattern`), the bank's
`tom` and `ride` play them, and `MatchHits` reads hits drum by drum over every drum. A
stream's bars name no piece, as its rip keeps no strike: its hihat's line keeps
every hit the line's head heard and no tom or cymbal is laid; its `Final` names and
hears them as the file's rip does. A register's voice is the mean of the frames' genes over its
notes, one voice over the melody's two lines, on a modal bank whatever wave the
head names, as it names saw through a phone's narrow band; where a notes model
says what plays each pitch (below), a line's voice is its own notes' instead.
Either plays with one oscillator, as that mean of two would beat, and a fade
that keeps the line's long notes within 12 dB to their end (`lasting`).

`ripmodels.Load` reads the frame model's weight file into a front end, then any
number of others, each head read from the one model that gives it and two that
give one head refused by its name. A second file may give the notes (rip-train,
stapes' trainer, writes both): a notes model (`ripmodels.NotesSpec`, the
trainer's PitchNet), a cell net
(`transformer.Cells`) of convolutions alone with the same weights at every
pitch, gives the pitch, voicing, strike, release and velocity heads, and the
frame model the onsets, the drums, the wave and voice genes, the family, the
beat, the bar line and what is struck. It reads the harmonic stack (`stacked`): each of the four
planes of the features (below) a channel for each harmonic of a half and one to
seven, the bands shifted so a pitch's harmonics lie at its own bin, 32 channels
of 270 bins, bin k band k, from the semitone under A0 to the one over C8, each
ending in its plane's scalar, the cell of key 21+i at bin 3+3i. Without it the
frame model gives those five heads too.

A notes model trained with one has a cents head too (`ripmodels.HeadCents`, two
values a pitch): how far each pitch's sound sits from its cell's center, and the
error the head states for that reading, both in cents (`RipFrames.Cents`,
`CentsError`; nil from a model without the head, a probe's, and nothing below
runs then).
The decoder reads a glide from them (`glides`). The strikes' notes stand as
above, and each note's sound is then followed frame by frame:

- **One frequency.** Two neighboring cells are one sound where they name one
  frequency as it passes from one to the other, cell k at +50 cents being cell
  k+1 at -50: the two readings must lie nearer than half a cell by more than
  the errors stated for them (`oneFrequency`). The rule's only numbers are the
  grid's half cell and the head's own error, so an unsure head joins nothing
  and the notes are the strikes'.
- **Handing over.** A sound goes to the cell beside when its own stops
  sounding, or when its reading sits surely outside the cell and the next
  names the same frequency. It ends at a release, where its reading surely
  jumped, at a cell another sound holds, and at a sure strike in the cell it
  enters: one over `StrikeAgain` and no weaker than its neighbors', or one over
  0.92 whatever is struck beside it (`ripSure`).
- **What it takes in.** A note the strikes made along its way that no sure
  strike started is the sound itself and goes into it, as does a note in a
  neighboring cell whose reading names the frequency the sound's cell names.
  So a note struck again a cell over with its frequency unbroken is one note.
- **A rest.** `MinNote` of frames or more in one cell rest where their halves lie
  nearer each other than a slide puts them: within 45 cents (`ripStill`), under
  the half cell a slide straight across one leaves between them, moving under 400
  cents a second (`ripSlide`); or where they agree within their stated errors. A
  note sung or bowed wanders by more than those, 1 to 3 cents over half a second,
  and rests all the same.
- **A step that lands.** The followed sound is cut where it rests 80 cents or more
  from where it last rested, the errors stated for both counted in (`parted`,
  `ripStep`): under the semitone a step sung or bowed loosely moves, over what one
  note leans and sways. A legato step is two notes; a glide that runs on through
  the boundary is one.
- **The note.** It takes the pitch of its longest rest, or of its first cell
  where it never rests, and `Bend` and `BendAt` say how far it ends from that
  pitch and from where it last stood on it. Its start and its end are read
  where the sound stands over `MinNote` of frames, its first or last frame's
  reading where it is moving there.

A step's bend holds one motion that ends with the note. A scoop that settles
before its note ends and a vibrato are heard, the note at the pitch it settles
on, and not written. A note struck again inside itself in its own cell is
`StrikeAgain`'s to judge as before, since its frequency holds either way.

The accounting measures a note at one pitch's harmonics, where a moving sound
is not. It fits a followed sound in every cell it visits, from its first entry
to its last leaving, so what sounds over the pitch a glide lands on is held
against the glide. Its verdict is read in the cell it was struck in, as the
note the strikes read, and keeps or drops the whole; and no strike comes back
in a cell a glide passed.

A judge can rule in the installed scores' place (`Ripper.Judge`): a trained
network a stage, the reported notes' and the dropped strikes', over a strike's
row. The row (`RipRowVersion` 1, `RipRowSize` 544 values) is built in one
place, for the decoder and for whoever writes rows to fit:

```
values  what
    11  the terms the scores weigh, scaled as they scale them: share, unF0,
        unOdd, rise, strike, support, low, level, ringing, span, step
   247  the strike plane, 13 frames from 4 before the strike's to 8 after, a
        frame at a time, at 19 pitches: its own, then 24, 19, 12, 7, 5, 4, 3, 2
        and 1 semitones under and 1, 2, 3, 4, 5, 7, 12, 19 and 24 over
   247  the salience at the same cells, over the reference loudness of the
        strike's register, the one its support is read against
    13  the release plane at its pitch over those frames
    13  the velocity plane there
    13  the flux over the recording's 95th percentile
```

A cell outside the frames or the pitches is 0, and for a dropped strike the
ringing term means a kept note of its pitch sounds at its start, never another
candidate. A stage standardizes the row by its fit's mean and spread and reads
it through two hidden layers with ReLU and one output through a sigmoid. A
judge loads from a file of its own (`LoadRipJudge`), which names the row and
what it was read through, `RipWeights`: the digests of the heads the row reads
(`transformer`'s `Model.Digest`), of the notes model (pitch, strike, release,
velocity and cents, from whichever gives them) and of the frame model (the onset),
which `ripmodels.FrontEnd.Weights` holds. So a judge outlives a pass that grows
or trains other heads alone on either model, and is refused through another
trunk, naming the model, or with a row this package does not build. A file of
version 1 names the checksum the notes weights' file ends in instead, and loads
with those weights alone:

```
"VIFJ"  u32 version (2)  u32 row version  u32 row size  u32 hidden 1  u32 hidden 2  u64 notes digest  u64 frame digest
the reported notes' stage, then the dropped strikes':
  mean[row] spread[row]  w1[h1 x row] b1[h1]  w2[h2 x h1] b2[h2]  w3[h2] b3[1]
u64 FNV-1a 64 of all before it; little-endian, float32, an output's inputs together
```

With a judge loaded a reported note stays when its odds reach a half, and the
covered, held note still stays on the heads' word. Every strike over a half that
starts no reported note is a candidate, in both registers, the strongest of its
pitch within `StrikeGap` standing, a pitch still sounding included. It is
measured against the kept notes as before and comes back when its odds reach a
half, as the note the decoder reads from a strike there (`until`): to its
release, a sure renewal or its salience falling under `voicing`, where the
candidate it was measured as ends at the head's next ripple over a half; one
whose pitch sounds no longer than `min_note` is no note and is listed as not
kept. One that comes back on a pitch still sounding ends the kept note
before it at its start. A followed note is judged once, by the row at its
strike, and the strikes in the cells it moved on to are no candidates; the row
does not read the cents. With none loaded nothing changes: the candidates, the
scores and the bars are the installed ones, and the rip the same byte for byte.
The module ships no judge: stapes writes the rows, fits one and loads it.

The strikes judged can be read (`Ripper.Strikes`, `Rip.Strikes`): each a
`RipStrike`, its start in frames, its pitch, whether the decoder reported it,
whether it is held, its odds, the verdict, and under `Ripper.Rows` its row.
With no judge loaded the read still lists every strike over a half, each with
the installed verdict, a strike the installed scores never weigh dropped at
odds of zero; a candidate they weighed is the strike of its pitch nearest it
within `StrikeGap`, or, where a decoder's bar under a half leaves it none,
listed itself, so every note the scores keep is a strike read. Its row is then
fitted against the kept notes apart, from its activation as measured, on the
floor as it stood before the installed candidates' fit, so it is the row a
judge that kept the same notes would read, and asking changes no note.

A notes model may also say what plays each pitch, where the frame model's wave,
voice and family heads say one thing a frame: three more heads of values a pitch
(`ripmodels.HeadPitchFamily`, a score for each of `RipFamilies` but unknown,
which is the absence of a name and no class; `HeadPitchWave`, one for each of
`VoiceWaves`; `HeadPitchVoice`, the genes). Their planes are 45 values a pitch,
3,960 a frame over the piano's keys, so the front end keeps them at each frame's twelve most salient
pitches alone (`RipVoiceCells`; `RipFrames.VoiceAt` names them, most salient
first), a byte a value (`RipFrames.Voices`, `RipVoiceSize` a pitch, 255 a
whole): each family's and each wave's share, a softmax over its head's scores
at the pitch, and each gene. That is 552 bytes a frame, against the salience
plane's 352: a three-minute recording's 15,504 frames keep 8.6 MB of them
beside the 39 MB of their other fields.

Each note of the registers is then told its voice (`tell`, `RipNote.Voice`):
the mean of its pitch's values over the frames it sounds and is among the
twelve, each weighed by its salience there, and over every cell a note that
moved sounded in, the cell beside its pitch where one is written there from the
cents. Its wave is the one of the highest mean share and its genes are a voice
`VoiceFromGenes` plays, whatever instrument made the sound. Its family is the
one of the highest mean share where that share, less the half of a byte a share
is kept to, so no more than the head's could be, passes the measure the weight
file carries (`RipFrames.Sure`, the head `ripmodels.HeadSure`: the share the
notes of a family the trainer was told no name of reach at their surest, its
row of weights zero and its bias the measure, so a file whose head says another
number as what it hears changes is refused at load), and none otherwise; a file
that carries no measure names no note. The notes of both registers are then
dealt to the lines by who plays them (`players`), the registers, which the bars'
cues read, left as they are: a note's player is the family of its highest share,
sure or not, and each player heard a line, as many as there are; a note told
nothing goes to the line of the told note that starts nearest it. A name given now
and then to notes another plays makes no line (`foldThin`). Of the notes told that
start within 10 s of one, either side, a line is thin there where it holds one, or
1 %. It is thin too where it holds eight at most, or 8 %, if those take no more than
8 % of all the notes' time and were said to be its player's by less than 0.7 of their
sound on average: a part that plays little is named surely, a player who is not there
is not. The note then goes to the player it was said to be next of those not thin
there, or, said to be none of them, to their nearest note's, a second counting as an
octave. A singer's notes stay, as little of a sung
line is found, and so does a note about which every line is thin. A bass's line is
the bass, empty where none is heard; every other is a line over it (`Rip.Lines`,
named by its family), the one the lead rule names first, the melody (by default the
singer's, else the one of the most notes, as a few short notes are busy and no
melody), and the rest by how long each is heard. So a guitar's chords and its low
strings are one line, and a singer beside it another. A line's voice
(`RipLine.Voice`, `Rip.BassVoice`) is then its own notes' mean voice by length, on
the wave of the highest mean share. A live rip's lines are its reads' by name, a
player first heard later added with no steps in the bars before, and who plays a
note is read over the notes heard as its bar freezes, those of the 10 s before its
window with them; `Close` deals every note again over the whole recording, as the
offline rip does. Each line takes its own notes' mean voice, and a live rip's notes
carry no voice yet.

The models hear the band frames (`BandStream`, a recording's samples as they
come, or `BandFrames` at once), the layout `RipLayout` names: 315 bands three a semitone (`RipBands`),
band k at MIDI 20 + k/3 (`BandHz`), from G♯0 under the piano's lowest key to
10.96 kHz, in two planes on the rip's frame grid. The fine plane hears each band
through the shortest of six windows of 2,048 samples whose bins fall three a
semitone there, three of the window's bins over the semitone up from the band's
center: at 22,050 Hz, bins 10.77 Hz apart, from band 158 (544 Hz) up, and at
half the rate for each 36 bands under it, down to 689 Hz, a window of 2.97 s,
under band 14 (34 Hz). The sharp plane hears every band through the analysis's
window, 2,048 samples at 22,050 Hz, so a strike reads where it reads in the
analysis and the mel frames. A band's weights are a triangle from the band
under to the band over, a bin either side at least, over a transform twice the
window's length,
scaled so a unit cosine at its center reads one; a level's samples are the
level above's halved through `Resample`'s low-pass, and two levels share a
transform, one its real part and one its imaginary. A value is log1p of a
hundred times a band's energy, the recording's peak at one. A stream gives
frame t once sample t·256 + 33,233 is in (`RipBandsAhead`, 1.51 s past its
center, the last its longest window reads), the whole's frames bit for bit.

A transform reads a plan the first of its length makes (`fftPlan`, some 20
bytes a point): the pairs its bit reversal swaps, and its stages' twiddles, the
recurrence's own values. The stages run two at a time, so a value is read and
written once for both, by the products and sums of one stage after another: the
bits are the same, but where a build fuses a product into a sum (arm64,
`GOAMD64=v3`), whose last ones move, by 1.5e-15 of the transform's rms at most.
On one 5.5 GHz core, one stage at a time and two, a transform of 4,096 points
takes 29.5 and 20.0 µs, `BandFrames` of 8 s 101 and 78 ms, an ear through both
models 48 and 46 ms a second heard, and `BenchmarkRip`'s unjudged rip 462 and 413
ms (the least of 6 runs, then the middle of 7, the builds by turns).

What they resolve, as tests on sines and a saw voice pin it: a steady tone at
each key from A0 to C8 reads its stack's fundamental channel highest at its own
bin; two keys a semitone apart read two peaks there, at every pair, the bins
between at least 3.81 dB under the lower (the shallowest at C4 and C♯4, where a
level's lowest bands lie); and a low string struck off the grid, A0 to E2, from
silence or under a note held a fourth over it, rises most, in dB over both
planes, within a frame of where the mel frames do. A weight file states the
layout it was built for (`ripmodels.Layout`, a constant of the file), as stapes'
corpus manifest states its frames', and a file of another layout, or of none,
is refused by name.

The models' input (`features`) is each plane's bands in dB less the plane's
mean, over 80, and the mean, so the bands are level-free and loudness is one
input: two planes of 316 values, fine then sharp. A frame model of four
channels (`transformer.Config.Channels`) reads two more: each band's PCEN,
per-channel energy normalization (Wang et al. 2017), and their mean, fine then
sharp; a notes model reads all four. No band looks at another: PCEN divides a
band's energy e by its own leaky average M of about the last 0.4 s,
M(t) = (1 - s)·M(t-1) + s·e(t) with
s = 1 - exp(-11.6 ms / 400 ms), and compresses it, (e / (ε + M)^α + δ)^r - δ^r
with α 0.98, δ 2, r 0.5 and ε 1e-6, librosa's values. A steady band reads 0.31
at -6 dB and 0.25 at -46 dB, while a strike multiplies it, 0.29 to 0.90 for one
6 dB over a band already sounding and 0.27 to 3.5 for one from -40 to -20 dB: a
fan or a room's hum holds near 0.3 and a note over it still stands out. It is a
second plane, not a replacement, because a note still ringing fades towards zero
in it (a band falling 60 dB over 5 s reads 0.08 after a second), so PCEN alone
cannot say what is sounding; the first convolution reads every plane at once. M
only looks back, from the first frame's energy, so a live rip computes it as the
sound arrives.

A rip also keeps its transcript, every note and every drum's hit heard in seconds of
the recording before the grid (`Rip.Notes`, `Rip.Drums`), so a hit written as MIDI or
played on recorded sounds stands against the notes as it was struck, where the bars
lay both on their steps; a stream's bars keep no hits. Each note of the melody
register has its brightness (`RipNote.Bright`): its fundamental's share of its first
six partials' magnitudes, each partial the peak within 3% of k times the note's
frequency at the rip's tuning under a 4096-point window, averaged over the
note's frames on which no partial of a note under that window, melody or bass,
falls within that 3%; one is a pure tone and a saw reads about a half. A note
whose fundamental is covered on every frame, as over the bass's octave or
double octave, is unmeasured (`RipUnmeasured`, -1), never read through the
covering partial, as are bass notes and notes given as text; nothing decides on
it yet. The transcript is what a voice is fitted to: `RenderNote` plays a voice
at a note's pitch, loudness and length offline, and `MelFrames` of the render and
of the recording around the note meet in `MelDistance`; the search over a
voice's genes and wave is the caller's. The bars of a rip compress into a
dictionary: `BarDistance` is the steps two bars do not share over the steps
either has, `Cluster` groups items within a threshold by their mean distance,
each group's medoid standing for it, `Rip.Cluster` does that for one part, and
`Rip.Song` writes the result as one-bar patterns, `<name>_<part>_a`, `_b`, ...
(a first bar that starts partway first takes the beat of the bar most like it
over the steps it holds, `Rip.MendPickup`, so its false hits leave the song),
and a `SongDef`: the patterns each slot plays bar by bar at a tempo and in a
key, a `[[song]]` in the pattern document (`LoadPatternFile`,
`MarshalPatternFile`, `SavePatternFile`, `ValidateSong`), resolved to a timeline of pattern IDs
(`Timeline`) that `RenderTimeline` plays offline, the patterns changed at the
bar lines under the notes still ringing, or one line of it alone (`RenderLines`).

The song keeps the recording's time (`tempos`). Its tempos are whole beats a minute,
so a bar names one where its own lies 3 % or more from the last named
(`ripSongTempo`), and where its end would lie more than 30 ms from the recording's bar
line (`ripSongStray`): the next whole tempo on the other side of the recording's own,
read over the last eight bars (`ripSongBack`), kept until the song strays the other
way. So a record between two whole tempos names one in about one bar of ten, and one
at a whole tempo none. Where a bar's end would still lie past 60 ms it takes the tempo
that brings that end nearest, and one past the sequencer's 40 to 200 the bound. So the
song's MIDI file keeps the recording's time at any length, save where no whole tempo
can: a bar slower than 40 or faster than 200, or one so long that a beat a minute is
over 0.12 s of it, as of a 12/8 at 48. The engine plays it in the file's time.

The song plays the drums matched to the recording's. The rip reads each drum's
tone (`Rip.Tone`) over the quarter of its hits with the least sounding before
them, four at the fewest, each hit moved to the frame within four where the
sound rises most, as a front end places hits a frame or two early: the median power a hit adds in twelve bands from 30
Hz to 11 kHz (1024-point frames at 22.05 kHz, its first eight frames less the
five ending four before it), and the median A-weighted level over 60 ms from a
hit, a hihat's only where no other drum lands within 60 ms. `Rip.Kit` reads the
same of the registered drums played on the rip's hits; a drum's difference,
under its rules (a kick's top over 630 Hz held to +8 dB, a snare's bands under
100 Hz at its 100 Hz band's value and the whole at seven eighths, a hihat moved
from 1 kHz up only, every band within -24 and +30 dB), is the `eq` its matched
sound `<name>_<drum>` adds to the drum's master chain. The matched sounds' norms
then put the snare and the hihat against the kick as the recording does, held
to -2..+5 dB and -20..-8 dB, read twice since a drum's level holds the others'
tails, the loudest brought to a norm of one where it passes it, the others by
as much. `Rip.Song` names them in the song's
`kit`, so the song document and the sound document holding them play it again;
a rip of a score reads no tone and its song plays the kit as it is.

A rip can also follow a recording as it plays (`RipStream`). Blocks of mono
samples at any rate go in (`Write`), resampled as `Resample` would and heard
through the front end's ear (`RipLiveFrontEnd`, a `RipEar`), each frame once and
the same frames whatever the blocks. The analysis's ear gives the whole's frames
but for the tuning, read over the first eight seconds and held, and the onset
strength, against the loudest onsets heard so far. `ripmodels`' runs each frame
through each model once (`transformer`'s `Stream`), its band frames
(`BandStream`) and their PCEN average against the loudest sample heard when the
frame came, and gives the frames in half-second steps once the frames a model
reads after them are in. The wait, and whose heads are then the whole's:

```
                                frames  seconds
the default: the frame model's reach, read from its shapes
  the frame model (FrameSpec)     256     2.97   the whole's
  the notes model                 256     2.97   the whole's; its reach is 46
FrontEnd.Ahead of 0.5: each frame still once
  the frame model                  46     0.53   not the whole's
  the notes model                  46     0.53   the whole's
```

A step's first frame waits 42 frames, 0.49 s, more, and each 1.51 s for its
longest window (`RipBandsAhead`). The notes model's reach, 46 frames, 0.53 s, is the trainer's with long
convolutions (11, 0.13 s, without), and no wait is under it; both models'
frames come in one step, so under the default the notes model's wait for the
frame model's ([todo](todo.md#the-live-rip)). A frame is not heard again when a
louder sample comes: a model's heads are the whole's, to rounding, from its
reach past the recording's loudest sample, and before it as the loudest by
then scaled them. Under the shorter wait the frame model's blocks share it
evenly, the first taking what does not divide: `FrameSpec`'s four attend 12, 12,
11 and 11 frames past a frame where the whole's attend 64.

A recording in hand is heard through the same ear (`FrontEnd.Hear`), its loudest
sample set before the first goes in, so every frame is scaled as the whole
recording's, and each model waiting its reach whatever `FrontEnd.Ahead` says, so
each head is what the model gives over the whole at once (`transformer`'s
`Forward`), on the trained line to the bit. Each step's heads are read into the
frames and let go: a rip holds its frames, 16 MB a minute of sound, and never the
harmonic stack (179 MB a minute) or a model's outputs over the whole recording
(the notes model's 93 MB a minute). Where more than one goroutine may run at
once, the models hear a step side by side while the band frames of the next are
made, and on one in turn; the frames are the same either way.

A field of the frames is one model's alone (`fields`), so where two pairs share a
model, what it gave of a recording serves both: `FrontEnd.HearHalf` hears with the
other model alone and takes the rest from the frames kept, the same to the bit,
a lifted recording's too. What says that two front ends hear alike through one
model is `FrontEnd.Print`, a digest of what it gives of a fixed second of sound: a
weight file's checksum names neither the band frames nor the arithmetic.

The models learned each loop scaled to its own loudest sample, so `Hear` hears a
passage far under the rest of its recording at its own level (`RipLift`): a frame
whose loudest sample within 4 s either side, falling 10 dB a second past them,
stands 12 dB or more under the recording's loudest is lifted to it, 30 dB at most,
the lift rising and falling 10 dB a second so no frame's scale jumps, and the PCEN
average follows the frame's scale. A recording that never drops 12 dB under its
loudest for 8 s is lifted nowhere and heard as before, to the bit. A quiet passage
is heard against a louder one for 4 s at their meeting and part of the way for the
next seconds, 2 s more for every 20 dB between them past the first 12. `dynamics`
reads the recording's own levels, so a lifted passage's notes still move by its
loudness against the rest. Its drums are heard at the recording's own level: a
recording the ear lifts is heard twice, the drums' heads, a kit's pieces and what
is struck of no pitch (`Onset`, `Pieces`, `Clap`, `Struck`, `StruckVel`) from a hearing
with no lift by the frame model alone, beside the lifted one where more than one
goroutine may run, as a kit plays
under the rest, so a quiet guitar lifted writes no hit the whole did not. A
stream's ear lifts nothing.

Every half second of frames the decoders read what is held. Once six bars
of 4/4 are tracked, as the other meters need, the grid is decoded as offline and
its beat, reading, tempo, meter and key hold, the key its first bars name, their
last no close unless the recording has ended; each later bar is decoded on from
the last frozen one's line at that beat and reading, the notes' lag the median
of the frozen notes' and the open bars'. A bar freezes once two follow it, laid
out as `Samples` lays it out (`Bars`), under a second past those two through
the analysis and four and a half to five seconds more through a model, two to
two and a half at the shorter wait. The decoders read the open
bars and the two before them, against each drum's loudest onset and each
register's reference loudness over all the recording heard, and the frames
before go, half a minute at most staying until the first bars freeze: a stream
holds five bars of frames, its rip and, for `Final`, the recording as float32 at
its own rate (10.6 MB a minute at 44.1 kHz). `Close` freezes the bars left, deals
the notes to their lines again by all that was heard (`deal`) and adds the voices
and the drums' tone, read off each hit as it froze; `Final` rips
the whole recording offline, as a whole decodes better, under the stream's
judge when it has one. The engine's loops at
100 and 140 bpm, a waltz and a jig, fed in 50 ms blocks, freeze `Samples`'
bars from the third on, note for note; a lag taken as the notes come can round a
note to the next step where the whole's does not (one note a bar in the third to
seventh bars of a loop at 175 bpm, read at 88).

A stream is read from outside too, for a view of the rip at work. `Frames`
gives the frames heard from a frame on, as the ear gave them, and the index of
the first given: they stay while the decoders read them, and one a `Write`
hears stays until the next, so a caller that asks after every `Write` gets each
frame once, whatever the blocks. Under `Ripper.Spectrum` each frame carries the
recording's mel bands there (`RipFrames.Spectrum`), `MelStream`'s of the
samples as they are, the same through either ear: the analysis reduces the
transform it makes and a model's ear runs a `MelStream` beside its band frames,
and neither makes or holds them unasked. The frames come as the ear finishes
them: through the analysis a third of a second behind the sound, none before
the eight seconds its tuning reads; through a model four and a half to five
seconds behind, in its half-second steps, two to two and a half at the shorter
wait. `Open` gives the bars after the frozen ones,
each on the frames it spans (`RipOpenBar`), as they were laid out when the last
bar froze, since the read that freezes a bar lays out those after it:
provisional, renewed about once a bar, and on the engine's loop each is the bar
that then freezes, note for note, its velocities settling. `Strikes` gives the
strikes judged from a frame on, under `Ripper.Strikes`: first those frozen with
their bars, of the frames the stream holds or let go since the last `Write`
began, then the open bars' as the read that froze the last bar judged them,
with how many are frozen. A row's two levels over the whole recording, its
register's reference and the flux's, are read over what the stream has heard,
as the accounting's references are, the flux's as the ear gave it.

What it does not yet tell apart: a bass note's attack from a kick, a plucked
chord's attack from a snare, more voices in a register than it has lines, a note
off the key from a change of key, and one meter from another within a recording.
It writes the engine's grid and scale: an estimate to edit, not a transcription.

## 10. Extension checklist

For a new sound:

1. author and validate a named sound definition;
2. add it to an embedder's tested document, a kit's piece to `bank/drums.toml`;
3. an embedder that plays it as an sfx gives it a level and a shape by name
   (`SfxLevels`, `SoundShapes`);
4. verify rapid-fire, polyphony, mute, pause, silent-backend, and 256-command
   saturation behavior.

For a sound to hold as a drone, set `loop`, give it no envelope and choose its
duration so that every rate in it (oscillators, vibrato, `am`) fits a whole
number of times; an embedder gives it a slot of its own among `DroneSlots`.

For a new instrument, author a `[[voice]]` in `bank/voices.toml` or in an
embedder's sound document and name it in a pattern's track. Keep the sequencer
unaware of what drives it: tempo, tier and harmony arrive as commands.

## 11. Source map

- Engine and backend lifecycle: `engine.go`, `detector.go`, `wav.go`
- Mixer, sfx admission and drones: `mixer.go`, `cache.go`, `kit.go`,
  `sound_render.go`; the deck `deck.go`, its slowing `stretch.go`
- Sound and voice schema, loading and registries: `sound_spec.go`,
  `sound_valid.go`, `sound_load.go`, `sound_registry.go`, `voice_spec.go`; a
  struck sound from genes, a hit alone and its frames: `struck.go`
- Sequencer and patterns: `sequencer.go`, `pattern*.go`, `harmony.go`,
  `motif.go`, `track.go`, `voice.go`
- Ripping a recording: `rip.go`, `dsp.go`, `streams.go`, `fidelity.go`,
  `song.go`, `wav.go`, its notes held to the recording `account.go`, by a
  trained judge `judge.go`, and as it plays `ripstream.go`; its transcripts compared
  and read or written, and patterns and songs as MIDI files: `match.go`,
  `midi.go`; its learned front end `ripmodels`, over `lixenwraith/transformer`
- Shared protocol identifiers: `model`
- The instruments: `bank`
