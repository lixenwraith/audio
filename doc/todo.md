# TODO

Where the library may grow. Each item states what remains and the smallest thing
that would close it. Delete an item when it lands; this file is not a changelog.
Source files do not carry TODO comments.

Priorities: P1 is wanted next, P2 is convenient follow-up, and P3 is an idea.

Work that changes the library and stapes together is planned in [stapes'
todo](https://github.com/lixenwraith/stapes/blob/main/doc/todo.md): tuning the
rip and closing its loop. What vif makes of the library is in [vif's
todo](https://github.com/lixenwraith/vif/blob/main/doc/todo.md#audio).

## The bank's instruments

### Bring the tonal voices nearer their recordings

- Priority: P2
- Affected files: `voice.go`, `bank/voices.toml`

The fit ([Audio §7](audio.md#7-music-sequencer)) took the piano and the bass to
Iowa's notes at pp, mf and ff by their level at 0.25 to 3 s, mel distance and
brightness. The piano's level by velocity stays the old law by the owner's
choice (pp 4 dB under mf, ff 2 dB over, where the recordings' spread is 14 and
12 dB): brightness carries the dynamic. What is left: the piano's lowest
octave still falls 4 to 6 dB faster than recorded by 3 s; its fundamental gains
the slow second string only from about C3 up (`bright`'s body rounds the first
paired partial), so f0's T60 steps from 5 s to 23 s across that semitone; the
bass's level error is 7 to 8 dB, against Iowa runs whose notes differ by as much;
and the pad and the lead are measured against main only, by their energy above
4·f0 and how alike two notes are, never against an instrument.

### Bring the drum kit nearer its recordings

- Priority: P2
- Affected files: `bank/drums.toml`, `kit.go`, `rip.go`

The kit ([Audio §7](audio.md#7-music-sequencer)) was measured against CC0 MP3
previews and Iowa's hihat, at three velocities each. What is left: an open hihat,
which the MIDI drum map's 46 reads as the closed one; a kick recorded several
times at one pressure, to set its strokes' spread (the Sonor set has one take a
pressure); and the analysis reading the natural kit's kick, ringing at 52 Hz, as
bass, which a model trained on the new corpus is to be benched against.

### Review the cymbal's takes for their render time

- Priority: P2
- Affected files: `bank/drums.toml`, `generator.go`, `sound_render.go`

The cymbal's 18 takes (six variants at three velocities, 2 s and 22 layers
each) are three quarters of a start's render: of 0.70 s of one core for vif's sfx
and the instruments, 0.26 s on four idle cores
([Audio §5](audio.md#5-sounds-and-sound-effects)). A start that renders behind
`Start` hides the wait but spends the time. To review: fewer variants or
velocity layers, and what of the strokes' spread each cut loses; and the
render's two costs, `math.Sin` in the partials' oscillators (28% of it) and
`math.Exp` in their decays (23%). One decay curve shared by a take's layers of
the same attack and tau (6 of the 22) keeps every sample, about 8% by the
profile's share, unmeasured; a recurrence in place of either call saves more but
moves every take's bits, so it goes with a change that moves what plays.

### Fit a struck sound nearer the bank's kick and snare

- Priority: P3
- Affected files: `struck.go`

The bank's fit leaves the kick 2.16 floors from its takes and the snare 4.12
([Audio §5](audio.md#5-sounds-and-sound-effects)). The bank tunes their modes
by hand (the kick's 1 : 2.07 : 3.26, the snare's 1 : 1.52 : 2.35 : 3.08 : 3.6),
off the line from membrane to plate the genome walks, and gives each mode its
own decay and gain: a decay slope over the modes and a gain tilt, as two genes
more, took the snare about a floor nearer and the kick none. The smallest
close: those two genes, once a corpus of struck sounds has trained and its fit
wants them.

### Cut the struck genome on hits that ring

- Priority: P3
- Affected files: `struck.go`, `bank/struck_test.go`

Every gene ships. The bank's four drums cannot tell seven of them apart
([Audio §5](audio.md#5-sounds-and-sound-effects)), but they ring 0.11 s at most
and the fit hears 93 ms, the matched kit's reach: held where those drums hold
them, the body would ring at 21 ms and the noise at 62 ms, and no struck sound
could be a tom, a conga or a cymbal. What would decide a cut: hits that ring, a
kit's toms and cymbals read in the lab, heard over a reach as long as their
ring; a gene those cannot tell apart either may then be held.

### Read a matched kit's weak bands

- Priority: P3
- Affected files: `kit.go`

A drum's tone reads a band 15 dB or more under its strongest through the frame
window's leakage from the strong ones and where its hits fall in the frames, so
a matched drum's eq moves such a band by chance (the stand-ins of
`TestToneReadsBackAnEQ` read 4 to 9 dB off there), and the clap is never
matched, as a rip hears none. The smallest close: leave a band the drum does not
fill at the eq's neighbouring value, once a recording shows it audible.

## The rip's notes

### Keep what the heads say

- Priority: P1
- Affected files: `account.go`, `rip.go`

What the decoders drop or move of what the heads say, found with the labels in
the models' place, a ceiling that says nothing of how much a trained model
loses there: each is counted by kind through trained models on recordings, by
the rip's own record (`Rip.Stages`, `ReadStages`, which stapes' `truth` and
`tune ... truth` print), before it is changed. Each with the smallest close:

- **The accounting** drops true notes, chord tones and octave doubles whose
  partials a lower note's fit explains, as the installed scores weigh a strike
  and a salience against the fit's share and span, and rings a kept note on
  through a dropped one, its end then late. Close: a note the heads are sure of
  kept, as one the fit cannot see is (`Held`).
- **`dynamics`** moves a velocity the head already says. Close: one of the two,
  the head taught the note's level over its passage or the move dropped.
- **The bass's own-pitch rule** drops true low notes whose fundamental stands
  more than 10 dB (`ripOwnPitch`) under its next partials. Close: the rule only
  where no sure strike of the pitch stands.
- **A plateau's peak** is read on its last frame (agent notes), so a note whose
  sound leaves its first cell starts none. Close: read a peak at the middle of
  equal frames, as `centre` does a beat.

### Hold more of the rip to the recording

- Priority: P2
- Affected files: `account.go`, `rip.go`

The accounting ([Audio §9](audio.md#9-ripping-a-recording)) judges each note by
its onset alone. What is left: a note's velocity and end from its fitted
activation, against the half-second level the velocity head is moved by and the
heads' release, which a listening sheet decides; on a clean piano partials
reported over a chord can still pass, as the template of the note under them is
learned from frames the partial shares; a difference tone under distortion has a
fundamental of its own, which no additive fit can rule out; and the decoder's
partial rule is judged again by the fit, so it may go once a run without it
holds the graded sets (`ownPitch` stays: notes under E3 need it). The memory
through a louder note reads a note's start; it does not yet follow a note past
its end: a kept note can end while the pitch head still hears the pitch, but
under the pedal the right ones end at or after the score's (the hold is the
pedal's ring), and where lines are held the sound after an end decays as the
piano's does, so nothing yet tells a sustained line cut by the release head from
a ring, and an extension would lengthen piano notes past the score. A candidate
on a pitch still sounding stays the decoder's: judged with the memory, a held
drone is cut by its pulse. The smallest close: the velocity from the fit on a
sheet beside `dynamics`; the ends on a sheet of held lines alone. The scorer's
truth map snaps each truth note to the reported note it matched, so a partial
shadow at a real note's pitch pulls the map and the restrike labels with it; the
stage was calibrated on maps by a local line over the matched notes' offsets
instead, which the scorer itself should write. A note struck softly under its
octave's ring is a candidate whose fit sees a small rise; its memory reads its
new sound only when a partial another pitch rang on from before is predicted
through rather than left out, which costs the restrike kind, and the candidate
score refuses it either way, its level far under the reference outweighing it;
candidates under a ring with new sound, a sure pitch head and a sure strike are
too often wrong for a rule to admit them yet.

### Close what a judge leaves open

- Priority: P1
- Affected files: `account.go`, `judge.go`, `ripstream.go`

A judge can rule the accounting's verdicts ([Audio
§9](audio.md#9-ripping-a-recording)): stapes fits one for every pair of models it
installs, and the installed scores rule where none is loaded. What the stage leaves
open:

- **A followed sound is not cut.** A strike that comes back in the cell a
  followed note was struck in starts a note beside it; ending the followed
  note there would part its cells, which is the glides' decoding.
- **Candidates never see each other.** Each is fitted against the kept notes
  alone, as the installed candidates are, so two partials of one missed note
  can both come back. Judged together, a bass note's partials took its sound.
- **The rows a fit takes are not the rows its judge reads.** With no judge a
  dropped strike is measured against the notes the installed scores kept,
  under a judge against those it kept. The smallest close: rows written again
  under the first judge, if a fit on them measures better.
- **In a stream a row ends at the newest frame.** A strike within eight frames
  of it reads zeros after it until the next read; frozen strikes are read two
  bars behind and are whole. The flux's level is binned as the registers'
  levels are, and counted as the ear gave it, which is not what the decoders
  read through a front end whose flux a stream scales again (the analysis,
  which hears no strikes).
- **The read with no judge fits every strike a second time**, apart from the
  installed candidates, whose fit moves the floor: 3% more of the loop's rip
  and a tenth more of its stream's. A judge's network is scalar float32, 0.16 M
  multiply-adds a strike: 5% more of the loop's rip, 8% of its stream's.

### Play what is struck

- Priority: P1
- Affected files: `rip.go` (`struck`, `RipBar`, `RipFrames`), `ripmodels/ripmodels.go`, `ripstream.go`, `kit.go`, `sequencer.go`

A rip keeps every strike of no pitch its front end hears (`Rip.Struck`, [Audio
§9](audio.md#9-ripping-a-recording)) and plays none of them: the bars' drums are the
three lines' hits. stapes' reading on recordings no fit saw decides whether it stays:
where it finds no more of E-GMD's instants than the lines' hits do, it goes with the
heads' loader, and it goes by 31 January 2027 where nothing below has come to read
it. What it leaves, in order:

- **Strikes into pieces**: a recording's strikes grouped into a kit's pieces by
  what they sound like, and one instant's strikes told apart, as one hit stands for
  all of them now; read on E-GMD's takes by the pairs of strikes told alike or apart
  as their keys are. A frame model may name a tom, a hat or a cymbal (`HeadTom`,
  `HeadHat`, `HeadCymbal`), and a rip writes a tom and a cymbal where the struck head
  strikes (`pieceHits`), read by stapes on E-GMD's test takes by the five drums and on
  every kind beside the three lines; they go with this item's date where not. Left:
  their bars (`tom`, `cymbal`) fitted by piece on truth and read back by kind.
- **A kit of pieces in the engine**: a tom and a cymbal are drums of the engine's
  (`InstrTom`, `InstrCymbal`), the bank's `tom` and `cymbal` their sounds, written on
  General MIDI's low-mid tom and ride and laid in a ripped song's beat. Left: their
  tone matched to a recording, as the three lines' is (`Song`'s kit), and a cymbal's
  ring past the 2 s a sound's render budget allows; read by a take's song rendered and
  scored against its recording beside the three lines' song.
- **The bars**: a strike of no line lies on no step, so it is in no pattern and no
  song, and a stream's bars carry none (`Final`'s rip does).
- **Its loudness against a recording**: the head is taught on rendered loops alone, and
  no truth in use states a recorded hit's velocity.

### Write no note over an instrument's highest key

- Priority: P2
- Affected files: `rip.go` (`lay`, `RipParams.HighestKey`), `ripstream.go`

A rip writes every key unless its set names a highest one (`highest_key`, [Audio
§9](audio.md#9-ripping-a-recording)), and only stapes' guitar set names one, A6 (93),
a high A string's twenty-fourth fret. stapes' reading decides whether it stays: on a
guitar no note over it and every other note as before, and on recordings no fit
saw no labelled note lost; it goes by 31 January 2027 where no installed set names
one. Left open: a rule by a note's own family inside a mix, where the recording's
kind says nothing of the line.

### Walk the notes that start together in an order of their own

- Priority: P2
- Affected files: `streams.go`

`streams` walks the melody register's notes by start, and those that start on
one frame as its unstable sort leaves the order the decoders hand them in; a
note joins the line of the note walked before it with no change of line, so the
parting follows that order where no cost ties. On stapes' `corpus <dir> 48 8
aug gen meters` through the analysis, offline and streamed, a walk by pitch at a
shared start parts many rips otherwise, and so does a stable sort. The smallest
close: an order the notes alone set, chosen by the lines' agreement with the
corpus labels (`MatchNotes`).

### Pair a tapped rhythm as the notes with pitches are

- Priority: P3
- Affected files: `match.go`

`onsets` gives each note given with no pitch, in time order, the nearest note
within its tolerance, so a fast rhythm loses a tap it could pair (taps 60 ms
apart against notes at -50 and +20 ms pair one of two); and where a transcript
mixes a tapped line with lines given with pitches, every note as one line pairs
the pitched first, so one can take across lines the note a tap took within its
line and `All` reads under the lines. The smallest close: the taps paired by
`nearPlace`'s alignment with pitch aside (a run is then every note within the
tolerance, long in a dense rip), the two kinds together where they meet.

### Take the map between two clocks from a transcript that states it

- Priority: P3
- Affected files: `match.go` (`MatchNotes`, `align`)

Untimed, `MatchNotes` fits the map between two transcripts' clocks from their
pitches in order, a line through the pairs and then the pairs near their
place. On played guitars it settles on a wrong map on some takes and counts
0.08 to 0.16 of the notes fewer than the same two transcripts matched timed
under one offset (a song's notes against its recording's labels: 0.844 where
0.927). A count's fault: no rip changes, and a song ripped back is scored by
`CompareRips`. The smallest close: a transcript that states its tempo map, as a
song's MIDI file does, is matched timed under the one offset that matches
most, and the fitted map stays for a score that states none.

### Write the motion a glide's note leaves out

- Priority: P2
- Affected files: `rip.go`, `voice.go`, `pattern.go`

The decoder follows a glide across pitch cells from a notes model's cents head
and writes one bent note ([Audio §9](audio.md#9-ripping-a-recording)). What a
step's bend cannot hold is heard and dropped:

- A scoop that settles before its note ends, and a fall after a held pitch
  that stops short of the note's end: a bend is one motion ending with the
  note. A step that glides to a share of its length, or a second segment.
- A vibrato: the note takes the pitch it sways about. A rate and a depth on
  the note, as a voice has them, read from the cents along it.
- A note struck again in its own cell: the cents say nothing there, so
  `StrikeAgain` judges it as before. Repeats inside a sung note, where the voice
  never leaves the cell, are of this kind.
- A sound is followed within the register its note was struck in: a glide
  across E3 reads the cells past it, but takes in no note the other register
  made there.
- `bright` measures a note's partials at its written pitch along its whole
  length, as stapes' `notes` reads its support: while a bent note moves, and
  through a scoop's rise, the sound is not there. The cells a followed sound
  passed are in `ripNote.cells`, where the accounting already reads them.

### Account for a note written beside the cell it sounds in

- Priority: P3
- Affected files: `account.go`

`glided` writes a sound that rests in one cell at the pitch beside it where the
cents say it sits nearer that pitch, and the note keeps that cell
(`ripNote.cells`), which `tell` reads its voice from. The accounting does not:
it measures a note of one cell at its written pitch (`accNotes`), and its
ringing check reads a glide's cells alone (`accInput`). So by the code a strike
in the cell such a note sounds in, the one that struck it included, is a
candidate apart from it, not the note ringing, and may come back as a second
note a semitone off. It was so before the note kept its cell, and is kept so
because reading the cell could move notes; not seen on data, as no notes model
of random weights wrote such a note. The smallest close: measure a one-cell
note in its cell and let the ringing check read it, then count the notes that
move on recordings through a notes model whose cents head writes such notes.

### Carry a note's voice further

- Priority: P2
- Affected files: `rip.go`, `ripstream.go`, `ripmodels/ripmodels.go`

A notes model with the heads says what plays each pitch, and a note carries its
voice ([Audio §9](audio.md#9-ripping-a-recording)). What is left:

- The lines are dealt by player (`players`), a player being a family and a line
  each: two players of one family (a lead and a chord guitar) share a line and
  its voice, and a family that names a few false notes is a line of their own. A
  player told by more than its family (its wave and genes) is the next step
  ([Stapes' rip design
  §7](https://github.com/lixenwraith/stapes/blob/main/doc/rip-design.md#7-plan)).
- A live rip's notes carry no voice: `freeze` lays them out without it. The
  smallest close: each frozen note's `RipNote.Voice` from its `ripNote.said`.
- The measure is one number for every family, written in the weight file as a
  frame head of no weights, and a measure a family fits the same head at eight
  values. A file states constants by name since `transformer`'s version 6, as
  it states its frames' layout (`ripmodels.Layout`), and the measure belongs
  there: it moves once the trainer's export writes the constant, `New` reading
  either.
- A note keeps the name and not the share: `RipVoice` has no field for how far
  past the measure its family was, or for the second family. A caller that
  ranks notes by sureness needs one.
- A frame's thirteenth most salient pitch and on are told nothing; a note is
  read on its other frames. How many notes of a dense recording are told on
  under half their frames is not counted yet.
- `voiceOf` returns the voice after `lasting` alone, so stapes' fit holds a
  line's decay time to the raised value. On generated loops whose labels state
  each voice (stapes' prompt BX, `rounds/bx` in the lab), the heads' own decay
  time is nearer the label on modal lines (RMS 0.167 against 0.282 clean, 0.210
  against 0.275 augmented) and on string lines; the fit held to it comes 0.186
  to 0.158 from the label clean and 0.235 to 0.227 augmented, no other gene and
  not the fit's measure moving. Ring is not: on string lines the raised ring is
  nearer (0.141 against 0.408). What closes it: the rip's voice keeps the heads'
  own decay time beside the raised one, every rip's bytes unchanged, and
  stapes' hold walks decay time to it.

### Read a score and the analysis over the piano's pitches

- Priority: P3
- Affected files: `midi.go` (`MIDIScore.Rip`), `rip.go` (`analysisEar`)

The models tell apart the piano's pitches, while a score's rip still drops a
note outside E1 to C7 and the analysis hears no other
([Audio §9](audio.md#9-ripping-a-recording)).

- `MIDIScore.Rip` keeps its bound because stapes' corpus draws its MIDI loops
  through it: a wider one changes every such corpus's bytes, so it goes with
  the next corpus rendered, as a range the caller gives.
- The analysis's bass is the strongest pitch of its register by its first
  partials, so more pitches under E1 move its rips; nothing is gained there
  until its long window reads them apart.

## Startup

### Bound the keep

- Priority: P2
- Affected files: `cache.go`, `sequencer.go`
- Guide: [Audio §5](audio.md#5-sounds-and-sound-effects)

A keep (`Renders`) holds every take rendered through it for the life of the
process: 31 MB for vif's sfx and the instruments (152 takes), the buffers its
engine's cache holds too, so nothing beside them today. A larger bank, or one
that is edited live, wants a bound: kept, the sounds of the group in play and
those its arrangement is likely to draw next; the rest rendered again when asked.
The smallest close: a cap in bytes, and an eviction that passes over the takes a
running engine's cache holds.

## vif's music

### Give a pattern what vif's music could not name

- Priority: P2
- Affected files: `pattern_spec.go`, `track.go`, `kit.go`, `sequencer.go`,
  `patternfile.go`
- Guide: [Audio §7](audio.md#7-music-sequencer)

What the phrases of vif's bank wanted and a pattern cannot say, a line each:

- a track that plays a struck sound of its own, a tom, a cymbal or an open
  hat: the kit is four drums, and `SetKit` binds them for the whole engine;
- a pattern of vif's bank that names a voice its own sound document adds (a
  bell, a bowed line, an acid voice): `LoadPatternsTOML` resolves instruments
  before those voices are registered, so that bank plays the model's five;
- a second line under a melody that the ear keeps apart from it: two moving
  parts in a mono mix's one register read as two melodies at once, so a
  pattern holds one line; a place in a stereo field would let one back in;
- a track's level apart from its velocities: a velocity also picks a drum's
  layer and opens a voice's filter, so the mix is set in the drums' norms and
  the voices' levels and reaches every pattern at once;
- a fill that takes the rhythm's bar: slot 2 plays over the beat, so no fill
  drops the kick or the backbeat it leads back into;
- a chord-following line that keeps its register: the chord's root lifts it a
  sixth on the VI, so vif's bank writes a phrase's third and fourth bars an
  octave down, right only while pattern and progression count bars together;
- swing as a track's own: a swung lane writes `late` on each offbeat step.

### Settle what a macro over a base does with a default that invokes

- Priority: P3
- Affected files: `lixenwraith/toml/macro`, vif's bank `music.toml`

A macro written over a base ([toml's
Macros](https://github.com/lixenwraith/toml#macros)) passes each parameter it
leaves open on to the base as an argument, its default when the invocation
gives none. A default that itself invokes a macro so expands in the macro over
the base and arrives as one value, where the base invoked alone expands it in
place, and in an array splices it: `["${p}", 9]` reads `[[1, 2], 9]` through
the one and `[1, 2, 9]` through the other. No macro `bank` or vif ships has a
default that invokes, so nothing reads differently today. The root is older
than the form: in toml v0.7.0 already, an invocation given as an argument is
one element where the same invocation as a default splices. Two ways settle it
when a document first needs such a default: refuse a macro over a base that
leaves the parameter open, or pass an open parameter on only when the
invocation gives it, so the base applies its own default. The second gives up
the form's definition as a body that could be written by hand. Either is the
TOML module's to change.

### Keep a comment inside an entry through a save

- Priority: P3
- Affected files: `sound_load.go`, `lixenwraith/toml`

A save ([README](../README.md#documents)) writes every entry anew, so a comment
inside one is lost: above a key or a sub-table's header, as the eight above
`[[sound.layer]]` in `bank/drums.toml`, at a line's end, or under its last key,
which by toml's rule takes in a comment below the last entry that stands nearer
it than what follows: commented-out entries a blank line under it and two above
a closing line. The comment above an entry's own header stays, and `desc` is
data. The smallest close: toml reads a table's inner comments by the key each
stands above, and the save writes each above that key where the entry still
holds it.

## Meters

### Read more meters

- Priority: P3
- Affected files: `rip.go`

The rip reads 4/4, 3/4 and 6/8, heard beats 12/8 too, and names them ([Audio
§9](audio.md#9-ripping-a-recording)): a 2-beat bar is 4/4 at double tempo, a
6- or 8-beat bar 3/4 or 4/4 at half, a triple bar of tracked triplets 3/4, so
a slow waltz, a slow 4/4 and a jazz waltz tracked on its swing read right. The
joint path reads 2/4, 5/4 and 7/8 over heard beats; 9/8, and 5/4 and 7/8 by
the cues, still read as whichever of those fits. Offered as readings
beside the three, they cost the margin chain 4/4 labels, and a linear score over
path score, repetition and a prior per meter held fewer than the chain. The
smallest close: 5/4 and 7/4 as readings taken only by the full margin, graded on
e-gmd's 5/4 and 5/8 performances (7 of each on disk, one performance under seven
kits) before the 4/4 sets.

### Hear the beat and the bar line on trained weights

- Priority: P1
- Affected files: `rip.go`, `ripstream.go`; stapes' `tool/rip-train`, `tune.go`

The frame model in use carries a trained beat and downbeat head, and the decoders
read both ([Audio §9](audio.md#9-ripping-a-recording)); what a round must change
in them is [stapes'
todo](https://github.com/lixenwraith/stapes/blob/main/doc/todo.md#teach-the-frame-model-the-beat-and-the-bar-line).
On recordings no fit saw (the `bars` of [a pair's
table](https://github.com/lixenwraith/stapes/blob/main/doc/rip-training.md#a-pairs-table))
the lines read under the beats on every kind: through the first round's frame
model 0.619 and 0.717 of a guitar's, 0.681 and 0.814 of generated loops', 0.632
and 0.943 of E-GMD's; trained on with E-GMD's hits 0.487 and 0.639, the guitar's
fallen, 0.673 and 0.812, 0.682 and 0.963. The first reads every line and beat
right on 37 of 138 GuitarSet recordings it did not train on and 114 of 160 it
did, on 223 of 399 generated loops and on 9 of 40 E-GMD takes. What is left here:

- **The heads left out.** The same weights read with their heads set aside (a
  `FrontEnd` whose frames have `Beat` nil), by kind beside the reading with them:
  nothing has told what the heads read that the onsets and the cues do not.
- **The place of the line.** A downbeat head can mark the half bar as it marks
  the line, and the drums' cues tie there; the cues' path sums its bars, so one
  that starts with the recording and fits a bar more wins, which every rendered
  loop rewards and a recording cut anywhere does not, where a place's mean leans
  on nothing. To settle on truth that starts off the bar line, not by a lean on
  the start.
- **The repetition under six bars** is not asked of a heard reading, and has not
  been read with trained heads.
- **The weights the heads are read by.** `bar_head` (1) puts the downbeat
  head's lines standing out over its mean beat on the cues' scale, the beat
  head's comb (`beat_comb_2` to `4`) is a plain tracker's, and `meter_head`
  (1) is the mean beat's own level, all set by reason; `tempo_prior` and
  `tempo_width` are tune's genes. One search through trained heads (stapes' `tune
  ... truth`), its bars those of generated loops and of one player's twenty guitar
  takes, lost the guitar's on recordings it did not see (0.664 to 0.622) and
  E-GMD's (0.784 to 0.779) for generated loops' (0.722 to 0.767), and none of it
  is installed. Left: a fit a kind, against truth of every meter.
- **A fast beat.** The beat is cut to the finest one the head marks
  (`finest`), so a fast beat whose weak beats the head marks seven tenths of
  the way to its strong ones is no longer halved by the prior. Where it marks
  them lower (a guitar's weak beats), the prior still parts a beat from its
  pairs: without it, through the first round's head, a half-note beat wins on one
  guitar recording in eleven. The prior's centre and width are tune's genes, its
  truths' bars scored with their beats.
- **A bar that slips.** A bar holds its beats exactly, so a beat the tracker
  adds or loses in a ritardando moves every line after it; the cues' path
  absorbs one at `bar_move`. A cost in the head's own units is to be fitted on
  played recordings, not set. The joint path's tempo moves instead, its
  beats a bar's exactly.
- **The stream** holds the phase of its first bars, as before: the downbeat
  head is not read again once they freeze. Reading it at every bar is the
  sections thread's; the joint path reads it at every bar, in its first bars'
  meter.
- **The grid's choice.** Under a kind's set whose `grid_margin` is under 2
  the joint path's grid is taken where the heads agree with it by that much more
  than with the tracked path's ([Audio §9](audio.md#9-ripping-a-recording)); only
  drums have one ([stapes'
  todo](https://github.com/lixenwraith/stapes/blob/main/doc/todo.md#a-set-a-kind-of-sound)).
  The heads favour the joint path's grid where they mislead, so on recordings
  no fit saw the choice reads every line and beat of 86 of 126 generated loops
  where the tracked path reads 74 and the better of the two a recording 94
  (the odd meters 10 of 20 where none), and of 15 of 40 E-GMD takes where 13
  and 18. Grids at a ratio of either path's tempo raise the better of the
  candidates (E-GMD's 18 to 23) and no measure of the heads tried picks among
  them better than the tracked path: the heads as trained do not tell a phase
  or a ratio. Left: the joint path's costs fitted by kind, and a real mix with
  its bars given.
- **Half and double bars** are not offered (2 and 8 heard beats), nor 5/4
  and 7/8, but on the joint path. 12/8 is, as two bars of 6/8 where the head stands at its lines
  over 6/8's along the same stretch: a 6/8 whose head marks every other line
  over the rest reads 12/8, and a 12/8 whose head marks its half bar as its
  line reads 6/8, the head's own reading either way. A 6/8 or 12/8 whose
  eighths the head marks under `beat_cut_3` of its dotted quarters keeps those
  as the beat and reads 4/4 or 6/4 over them, at two thirds of its tempo; one
  tracked on two eighths, which no meter holds, reads them as eighths at half
  its tempo, or halved where its eighths pass 240 a minute.

### Begin the first bar with the recording

- Priority: P2
- Affected files: `rip.go`

What is heard at a recording's start keeps its nearest step, stated at the start
where that lies before it, and what lies within half a step before the first line
lies on it ([Audio §9](audio.md#9-ripping-a-recording)). The pickup's own line can
still lie a frame or two before a recording that begins on it, as the joint path
extrapolates it a bar back (`Rip.Downbeat` and its first beat at -0.012 to -0.023
s). The smallest close: such a line laid at the start, its bar a frame or two
shorter, read on recordings first.

## The live rip

### Follow a recording on the phone

- Priority: P2
- Affected files: `ripstream.go`, `ripmodels/ripmodels.go`

`RipStream` ([Audio §9](audio.md#9-ripping-a-recording)) cost a desktop core
0.08 s a second of audio through the analysis and 0.34 s through a model of the
trainer's shapes (`FrameSpec`, and PitchNet with dilations 3, 9 and 27), 0.30 s
of it the models' ear, which ran `Forward` over a window around each half
second. The ear now runs each frame through each model once: `BenchmarkEar`,
30 s through those shapes on one core of a 4-vCPU Xeon with AVX2, medians of
five, in seconds a second of audio:

```
                                      heard    the ear waiting
                                      whole    the reach   half a second
transformer v0.5.0, windows           0.105        -          0.295
v0.6.0's streams, the GELU as it was  0.105      0.097        0.095
v0.6.0                                0.068      0.068        0.065
```

On four cores the ear takes 0.060 s where it took 0.186 and the whole 0.027
where it took 0.034: a stream's writes spread less over the cores than
`Forward` ([transformer's todo](https://github.com/lixenwraith/transformer/blob/main/doc/todo.md)).

What is left: the cost on the phone, where the NEON GELU is untimed; the frame
model's heads under the shorter wait (`FrontEnd.Ahead`), which on random
weights of `FrameSpec`'s shape lie from the whole's, as the rip reads them, by
0.09 rms for the onset (0.16 at worst), 0.04 for the drums (0.16), 0.19 for the
wave (0.69, of rms 1.45), 0.05 for the voice (0.20) and 0.03 for the family
(0.17), and on trained weights are unmeasured: `go test ./ripmodels -run
TestTheEarHearsAsTheWholeRecording -v -args -model <file> -notes <file> -wav
<file>` logs each head's under both waits; the tempo, meter and key held from
the first six bars, so a recording that changes meter or key reads on in the
first until `Final`; its bars name no kit's piece, as they keep no strike, until
`Final` (pieces in them want a reading of a live rip's drums against `Final`'s,
which stapes' `live` does not take); and the notes' lag, a median taken as they come, which
moved one note a bar a step in five early bars of the loop at 175 bpm. The
smallest close: measure on the phone, and score a trained model's stream at each
wait against its offline rip (`MatchBars`, `BarDistance`).

### Give each model's frames at its own reach

- Priority: P2
- Affected files: `rip.go` (`RipEar`, `RipFrames`), `ripstream.go`,
  `ripmodels/ripmodels.go` (`ear`)

The ear gives both models' frames in one step, so under the default wait the
notes model's heads (pitch, strike, release, velocity), complete 46 frames,
0.53 s, behind the sound, wait in the ear for the frame model's 256, 2.97 s:
they could come 210 frames, 2.44 s, sooner. What it takes:

- `RipEar.Hear` gives frames whose fields end at two frames: `RipFrames` holds
  one length for every field (`frames`, `extend`, `cut`), so either a count for
  the notes model's fields (`Salience`, `Chroma`, `BassChroma`, `Strike`,
  `Release`, `Velocity`) beside the others', or the two models' frames apart;
- `RipStream` reads up to one frame (`heard`, `next`, `decode`'s `upto`):
  `events` would read the pitched notes up to the notes model's front and the
  hits up to the frame model's, and `count` each register's level and each
  drum's loudest at its own;
- a bar still freezes at the frame model's front, since its line is tracked on
  the onset head and cued by the hits and the bass (`beats`, `lineCues`): what
  comes sooner is a view's, the notes' fields in `Frames`, and the open bars'
  notes if `Open` lays them on lines carried on at the beat held. Frozen bars
  come sooner only if those lines are then held.

### Wait an ear at least what its frame model's stream waits

- Priority: P3
- Affected files: `ripmodels/ripmodels.go` (`newEar`), transformer (`Stream`)

An ear asks its frame model's stream for a step's outputs `Ahead` frames after
their own, but a transformer's stream waits its convolutions' half kernels
whole, the input's and its blocks': under them the ear asks for outputs not yet
made and panics. Two blocks with convolutions of 31 frames wait 30 and panic
under an `Ahead` of 0.25 s; four of 15 wait 28, under half a second's 43, and
nothing sets `Ahead` today. The ear's wait wants to be at least its stream's,
which transformer could state.

### Hear again the frames a louder sample reaches

- Priority: P3
- Affected files: `ripmodels/ripmodels.go` (`ear`)

A frame is scaled by the loudest sample heard when it came and run once, so a
model's heads are the whole's, to rounding, from its reach past the recording's
loudest sample; the frames before were scaled by the loudest of their time, and those
within a reach of a new loudest sample read frames scaled by two levels. On the
trained line at the default wait a stream's heads lie 0.002 to 0.03 rms from
`Hear`'s, 0.57 at worst (the drums of a 250 s take whose loudest sample comes
late), and after the loudest sample still differ in the last bits on most
frames, the PCEN average rescaled as it grew; where it comes in the first five
seconds they are the same.
Hearing again, at each new loudest sample, the frames not yet given and the
reach before them would make every frame given from then on the whole's: at
the default wait each time runs the frame model over 555 frames again, 6.4 s
of them, and the notes model over 345. Not taken: each frame runs once.
Nor does a stream lift a passage far under the rest of its recording, as `Hear`
does (`RipLift`), which reads seconds ahead: such a passage after a louder one is
heard against it, as the whole once heard it.

### Read more of a stream from outside

- Priority: P2
- Affected files: `ripstream.go`, `rip.go`

A view reads a stream's frames with their spectrum (`Frames`), its open bars
(`Open`) and the strikes judged with what became of each (`Strikes`) ([Audio
§9](audio.md#9-ripping-a-recording)). The open bars and their strikes are
those of the last read that froze a bar, about a bar old, and none come before
the first bars freeze: laying them out at every half-second
read was not taken, since `lay`'s `bright` pass alone is 28% of the stream's
time through the analysis (a profile of the 140 bpm loop) and it would run
three to four times as often there. The smallest close: a layout of the bars
after the frozen ones alone, their brightness read over the notes not yet
frozen. Through a model the spectrum comes with its frames, three to three and
a half seconds behind, though its `MelStream` holds each band 46 ms after the
sound: a
view that wants it sooner needs the bands handed on before the frames they
belong to.

## The repository

### Retire the analysis

- Priority: P3
- Affected files: `rip.go` (`analysis`, `analysisEar`, `RipTestHarness`,
  `RipHarnessKeys`), the tests

The analysis is the tests' harness alone, reached by `RipTestHarness`: no rip a
person runs reaches it, a `Ripper` with no front end being refused. 31 of the
package's tests hear through it (22 of `rip_test.go`'s, 7 of
`ripstream_test.go`'s and one each of `account_test.go`'s and
`stages_test.go`'s, 5 of them through `struck` and `widened`, the front ends
built on it), as do two benchmarks and 19 of stapes' tests. Close: those tests
moved onto small fixture models or frames written by hand, then the analysis,
its ear, `RipTestHarness` and the keys only it reads deleted. What a root
without models does instead of refusing is to be designed later, on Lixen's
word.

### Rewrite the history without the third-party names

- Priority: P1
- Affected files: every commit

v0.27.2 took a game's name, a drum machine's and a song's out of the bank and
the docs, and gave the coin a cue of its own. Older trees, commit messages and
squash titles still carry them. A `git filter-repo` pass with
`--replace-message`, from the list of names kept in the project's files outside
the repository since it spells them, takes them out of every message. Whether
the same pass takes them out of the old trees too, with `--replace-text` from
the same list, is the choice to make first, since 44 of main's commits are
tagged versions:

- Messages only: every tree stays as it is, so each tag set again on its
  rewritten commit gives a module with the checksum `go` already holds. The old
  trees keep the names.
- Messages and trees: the names leave every branch and tag, but each published
  version's tree changes, and its re-set tag then fails `go`'s checksum check
  for anyone who fetches it directly.

Either way:

- Every hash changes: each clone re-clones, open branches are rebased by hand,
  every commit on main, each a squash merge GitHub signed, loses its signature,
  and every tag is set again on its rewritten commit.
- proxy.golang.org and sum.golang.org keep each published version as it was
  tagged, so the proxy keeps serving the old trees, names and all.
- GitHub keeps every PR's `refs/pull/<n>/head`, which no push deletes, so the
  old commits stay reachable there and by hash in cached views. GitHub Support
  removes only sensitive data that rotating a credential cannot make safe, so it
  will not purge them. PR titles and bodies are edited on GitHub by hand.
