This is a contract, not a suggestion.

This file holds what agents need to know of audio alone. The rules every
lixenwraith repository shares are in [AGENTS-COMMON.md](AGENTS-COMMON.md), and
they bind every repository in the task: read them before this file. Line 1 of each
copy is its version; `head -n1 ../*/AGENTS-COMMON.md` lists the copies in the
task's checkouts, and where another lixenwraith repository's copy is higher than
this one's, read that copy first. Where this file and AGENTS-COMMON.md disagree,
this file holds for audio.

# audio

A pure-Go synthesis, sound effect and music engine. It streams 16-bit stereo PCM
at 44.1 kHz to a player process it finds on the host, an OSS device, a WAV file,
or a writer the host supplies, and it reads what it plays from TOML documents.
[doc/audio.md](doc/audio.md) is its design, and [doc/todo.md](doc/todo.md) says
what is owed.

## Data

- Embedded files live in `bank/` only. The instruments, the drum kit and the
  tonal voices the sequencer's instruments play, are the one content the module
  ships. Under `bank/snapshot/testdata/` are the stand-in sound effects and
  patterns the snapshot renders beside them: the fewest that reach what the
  engine renders, each cut whole from vif's bank, read by nothing else.
- The root package ships no content: every sound, voice and pattern it plays is
  data its embedder hands it, from `bank` or from documents of its own. Sound
  effects and patterns are an embedder's: vif's bank lives in vif's assets and
  is never imported here, nor copied whole.

## Scope

- Per-kind data lives in one table indexed by its kind (`midiInstruments`, a row
  an instrument); a new kind adds a row, never a switch or a parallel field.
- The root package imports nothing beyond the standard library,
  `lixenwraith/toml` (its `macro` expander included) and `lixenwraith/vmath`
  (the sine table a render reads); `ripmodels` adds `lixenwraith/transformer`.
  No file carries a build tag: a backend a host lacks is passed over at run
  time, so every package builds for every target.
- The module is at v0: a change may break the API or a document's keys, and
  takes the next minor version; never hold or narrow a fix for backward
  compatibility.
- A change to what a rip decodes is read with trained models before it merges:
  first on mixes of held-out recorded takes (stapes' `tool/rip-train/mixes.py`,
  the table's mixes rows), each figure with its interval and its list's size, a
  fall or a gain said only over twice the interval; then by kind of sound (a
  guitar, singing, recorded drums, generated loops), said as recordings of one
  kind, each kind before and after and what fell among them. This module holds
  no trained model, so such a PR opens as a draft and names the reading in
  stapes it waits for; the reading is kept as a measurement is (Commits and PRs).
- A count on built heads, or with the labels in the models' place, is the
  decoders' ceiling: it is given as that, never as a benefit, and nothing is
  changed or merged on it alone.
- Nothing lands unused: a parameter whose default leaves its path off, or a
  frame field no decoder reads, has an item in `doc/todo.md` naming the reading
  with trained models that decides it and the date it is deleted by.
- A head added to the models from now on is optional: a file without it loads,
  its decoder runs without it, and a test shows the rip without it. `FrameSpec`'s
  twelve and the notes' own are the core, refused by name when missing
  (`ripmodels`' `heads`).

## Tests

- A test registers stand-in voices, never the bank, unless it tests the bank
  (`bank`'s own tests), and clears the registries after (`ResetRegistries`).

## Commits and PRs

- A measurement a rule here asks for goes in `doc/`, beside what it measures, or
  in a round's record outside the repository: a PR body cannot be corrected and
  is lost when the repository is remade. The body gives one figure of it, before
  and after, on a line at most; a count a gate asks for is such a figure.
- On a laptop, `gh pr create` and `gh pr edit` add nothing. Read the PR back once
  after opening it (`gh pr view <n> --json body -q .body`); a tool's line found
  there goes with one `gh pr edit <n> --body-file <file>`. The session that reads
  or measures a cloud session's PR on a laptop does this for that PR before it
  calls it ready: the footer out, the body in this file's form, nothing else.
- A change made for performance records its measurement, before and after, in
  `doc/` or the round's record, one figure of it in the body: the benchmark or
  the reading, the shape it was taken in, and the benefit in the unit the user
  feels (CPU, bytes, allocations, latency). A projection is not a result; a
  change whose measured benefit is nil says so.
- A change to a render or a voice records its measurement the same way: levels
  re peak and the first half second's RMS over a few notes and velocities
  (`RenderNote`), against the recordings it was fitted to where there are some.
  Its body names the vif and stapes bumps it needs, since a moved render changes
  what vif plays and what stapes' corpus and bench read.

## Gates

`go build ./...`, `gofmt -l` on changed files, `go test` on the packages the
change touches, and the cross builds: `GOOS=js GOARCH=wasm`, `GOOS=freebsd
GOARCH=amd64`, `GOOS=android GOARCH=arm64` and `GOARCH=386` `go build ./...`.
- A change that must not move what plays (a refactor, a speed-up) leaves the
  snapshot the same before and after, on one platform: `go run ./bank/snapshot
  <dir>` on each, the two compared with `diff -r`. `gates passed` says so: the
  body states neither line. The snapshot renders the instruments beside its
  stand-in sound effects and patterns, not vif's bank.
- CI runs the `-race` tests, with the cross builds.
