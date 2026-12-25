package audio

import (
	"cmp"
	"math"
	"slices"
)

// LeadRule names which line a rip calls the melody: by default the singer's where
// the front end hears one, else of its players' the one of the most notes, and of a
// register's two lines the busier, the most notes for its sounding time, since the
// ear follows the line that moves over held notes; or the busier, higher, lower,
// louder, softer, longer or shorter in its notes, when the listener knows the piece.
type LeadRule int

const (
	LeadSung LeadRule = iota // the line a singer plays, else the one of the most notes, a register's the busier
	LeadBusy                 // the line with more notes a second of its sounding, the one that moves
	LeadHigh                 // the line whose notes sit higher on average
	LeadLow
	LeadLoud // the line whose notes are stronger on average
	LeadSoft
	LeadLong // the line whose notes last longer on average
	LeadShort
)

var leadWords = [...]string{"sung", "busy", "high", "low", "loud", "soft", "long", "short"}

func (l LeadRule) String() string {
	if l < 0 || int(l) >= len(leadWords) {
		return "sung"
	}
	return leadWords[l]
}

// ParseLeadRule reads a rule's word
func ParseLeadRule(s string) (LeadRule, bool) {
	i := slices.Index(leadWords[:], s)
	return LeadRule(max(i, 0)), i >= 0
}

// leadScore is how far a line's notes are what lead calls the melody, the
// busier's where it names no singer
func leadScore(notes []ripNote, hop float64, lead LeadRule) float64 {
	var count, strength, pitch, sounding float64
	for _, n := range notes {
		count++
		strength += n.strength
		pitch += float64(n.midi)
		sounding += float64(n.end-n.start) * hop
	}
	switch lead {
	case LeadHigh:
		return pitch / count
	case LeadLow:
		return -pitch / count
	case LeadLoud:
		return strength / count
	case LeadSoft:
		return -strength / count
	case LeadLong:
		return sounding / count
	case LeadShort:
		return -sounding / count
	}
	return count / math.Max(sounding, hop)
}

// The costs a stream pays, each about one for a clear difference: an octave
// from its last note, a note four times as long or as short, a change of
// strength of two thirds, a note begun while its last sounds for over half the
// shorter, a change of stream between two notes in a row that do not sound
// together, and a stream's first note.
const (
	streamJump    = 1.0
	streamLength  = 1.0
	streamLevel   = 1.5
	streamOverlap = 10.0
	streamSwitch  = 0.25
	streamStart   = 0.5
	streamMemory  = 48 // how many notes back the other stream's last note is kept
)

// streams parts a register's notes, both decoded lines' together, into two lines
// by what a line keeps, its pitch from note to note, its notes' length and
// strength and no two at once, where the decoder follows the louder: a path over
// the notes in time order, each joining the stream of the note before or the
// other. The lead is the stream the rule names, the rest the second line.
func streams(notes []ripNote, hop float64, lead LeadRule) []ripNote {
	slices.SortFunc(notes, func(a, b ripNote) int { return a.start - b.start })
	n := len(notes)
	if n == 0 {
		return notes
	}
	sec := func(frames int) float64 { return float64(frames) * hop }
	together := func(i, j int) bool {
		a, b := notes[i], notes[j]
		over := min(a.end, b.end) - max(a.start, b.start)
		return 2*over > min(a.end-a.start, b.end-b.start)
	}
	one := true
	for k := 1; k < n && one; k++ {
		for i := k - 1; i >= 0 && notes[i].end > notes[k].start; i-- {
			if together(i, k) {
				one = false
				break
			}
		}
	}
	if one {
		for k := range notes {
			notes[k].second = false
		}
		return notes
	}
	cost := func(i, j int) float64 { // note j joining the stream whose last note is i
		a, b := notes[i], notes[j]
		gap := max(sec(b.start-a.end), 0)
		c := streamJump * math.Min(math.Abs(float64(b.midi-a.midi)), 12) / 12 * math.Exp(-gap)
		c += streamLength * math.Min(math.Abs(math.Log(float64(max(b.end-b.start, 1))/float64(max(a.end-a.start, 1))))/math.Log(4), 1)
		c += streamLevel * math.Abs(b.strength-a.strength)
		if together(i, j) {
			c += streamOverlap
		}
		return c
	}
	// state after note k: the other stream's last note, -1 for none, its cheapest
	// cost at costs[other+1]; note k is the last of its own. Every state but the
	// newest came by k joining the stream of k-1, so only that one keeps where it
	// came from (from[k]). A tie goes to the earliest other, met first in the
	// walk, so the parting is the notes' whatever the run.
	costs, from := make([]float64, 1, n), make([]int, n)
	costs[0] = streamStart
	for k := 1; k < n; k++ {
		join, apart := cost(k-1, k), !together(k-1, k)
		var best float64
		for i, prev := range costs {
			other := i - 1
			// k joins the other stream, started here or continued from other;
			// the change costs nothing where k sounds together with k-1
			c := prev
			if apart {
				c += streamSwitch
			}
			if other < 0 || k-1-other > streamMemory { // no note, or one long silent and forgotten
				c += streamStart
			} else {
				c += cost(other, k)
			}
			if i == 0 || c < best {
				best, from[k] = c, other
			}
			costs[i] = prev + join // k joins the stream of k-1
		}
		costs = append(costs, best)
	}
	// the cheapest end, walked back into stream numbers
	best, at := math.Inf(1), -1
	for i, c := range costs {
		if c < best {
			best, at = c, i-1
		}
	}
	same := make([]bool, n)
	for k := n - 1; k >= 1; k-- {
		if same[k] = at != k-1; !same[k] {
			at = from[k]
		}
	}
	stream := make([]int, n)
	for k := 1; k < n; k++ {
		stream[k] = stream[k-1]
		if !same[k] {
			stream[k] = 1 - stream[k-1]
		}
	}
	// which stream is the lead
	var parted [2][]ripNote
	for k, st := range stream {
		parted[st] = append(parted[st], notes[k])
	}
	if len(parted[1]) == 0 {
		return notes
	}
	leadStream := 0
	if leadScore(parted[1], hop, lead) > leadScore(parted[0], hop, lead) {
		leadStream = 1
	}
	for k := range notes {
		notes[k].second = stream[k] != leadStream
	}
	return notes
}

// A player's line is thin about a note where it holds one of the notes told who plays
// them that start within thinReach seconds of it, or thinShare of them; and where it
// holds rareNotes at most, or rareShare, if those take no more than rareShare of all the
// notes' time and were said to be its player's by less than rareSure of their sound on
// average: a name given now and then to another's notes, less surely than to a small part.
const (
	thinReach = 10.0
	thinShare = 0.01
	rareNotes = 8
	rareShare = 0.08
	rareSure  = 0.7
)

// foldThin is each note's family once a line thin about a note has given it to
// the next: the family it was said to be most of those not thin there, or that of
// their nearest note where it was said to be none of them, a second counting as
// an octave. A singer's notes stay, as little of a sung line is found, and so does
// a note about which every line is thin.
func foldThin(notes []ripNote, family []int, hop float64) []int {
	var told []int // the notes told a family, in time
	for i, k := range family {
		if k >= 0 {
			told = append(told, i)
		}
	}
	slices.SortFunc(told, func(i, j int) int { return notes[i].start - notes[j].start })
	var count [len(RipFamilies)]int    // each family's notes in reach, those of told[from:upto]
	var sounds [len(RipFamilies)]int   // the frames those sound, total every family's
	var sure [len(RipFamilies)]float64 // the shares of their sound said to be its, summed
	from, upto, total, reach := 0, 0, 0, int(thinReach/hop)
	counted := func(i, by int) { // note i comes in reach, by 1, or leaves it, by -1
		k, long := family[i], max(notes[i].end-notes[i].start, 1)
		count[k] += by
		sounds[k] += by * long
		total += by * long
		sure[k] += float64(by) * notes[i].said[k]
	}
	thin := func(k int) bool {
		n, all := float64(count[k]), float64(upto-from)
		if count[k] <= 1 || n <= thinShare*all {
			return true
		}
		return (count[k] <= rareNotes || n <= rareShare*all) && float64(sounds[k]) <= rareShare*float64(total) && sure[k] < rareSure*n
	}
	sung, player := slices.Index(RipFamilies[:], "voice"), slices.Clone(family)
	for _, i := range told {
		n := notes[i]
		for ; upto < len(told) && notes[told[upto]].start-n.start <= reach; upto++ {
			counted(told[upto], 1)
		}
		for ; n.start-notes[told[from]].start > reach; from++ {
			counted(told[from], -1)
		}
		if family[i] == sung || !thin(family[i]) {
			continue
		}
		next := -1
		for k, share := range n.said[:len(RipFamilies)-1] {
			if share > 0 && !thin(k) && (next < 0 || share > n.said[next]) {
				next = k
			}
		}
		if near := math.Inf(1); next < 0 {
			for j, o := range notes {
				d := math.Abs(float64(o.start-n.start))*hop + math.Abs(float64(o.midi-n.midi))/12
				if d < near && family[j] >= 0 && !thin(family[j]) {
					near, next = d, family[j]
				}
			}
		}
		if next >= 0 {
			player[i] = next
		}
	}
	return player
}

// players tells each note of both registers its line by who plays it (ripNote.line,
// -1 the bass): the family the front end names highest (ripNote.said), or a thin
// line's next (foldThin), or the nearest told note's where it says nothing; past is
// what a live rip froze before them, read beside them. The line lead names is the
// melody, the rest follow by how long each is heard; with none told streams parts them.
func players(bass, melody, past []ripNote, hop float64, lead LeadRule) (b, m []ripNote, lines []string) {
	names := len(RipFamilies) - 1
	all := slices.Concat(bass, melody, past) // a copy, the bass's first
	family := make([]int, len(all))
	for i, n := range all {
		family[i] = -1
		if n.said != nil && slices.Max(n.said[:names]) > 0 {
			family[i] = slices.Index(n.said[:names], slices.Max(n.said[:names]))
		}
	}
	family = foldThin(all, family, hop)
	heard := make([]float64, names)
	for i, k := range family {
		if k >= 0 {
			heard[k] += float64(all[i].end - all[i].start)
		}
	}
	if slices.Max(heard) == 0 {
		melody = streams(melody, hop, lead)
		for i := range melody {
			melody[i].line = 0
			if melody[i].second {
				melody[i].line = 1
			}
		}
		for i := range bass {
			bass[i].line = -1
		}
		return bass, melody, []string{"melody", "under"}
	}
	told := slices.Clone(family)
	for i, n := range all {
		if told[i] >= 0 {
			continue
		}
		best := math.MaxInt
		for j, o := range all {
			if d := max(o.start-n.start, n.start-o.start); told[j] >= 0 && d < best {
				best, family[i] = d, told[j]
			}
		}
	}
	low := slices.Index(RipFamilies[:], "bass")
	var upper []int // the players over the bass, the melody first, then by how long each is heard
	for k := range names {
		if k != low && heard[k] > 0 {
			upper = append(upper, k)
		}
	}
	slices.SortStableFunc(upper, func(x, y int) int { return cmp.Compare(heard[y], heard[x]) })
	if sung := slices.Index(RipFamilies[:], "voice"); lead == LeadSung && slices.Contains(upper, sung) {
		upper = append([]int{sung}, slices.DeleteFunc(upper, func(k int) bool { return k == sung })...)
	} else if len(upper) > 1 {
		score := make(map[int]float64, len(upper))
		for _, k := range upper {
			var played []ripNote
			for i, n := range all {
				if family[i] == k {
					played = append(played, n)
				}
			}
			if score[k] = leadScore(played, hop, lead); lead == LeadSung { // a stray line's few notes are no melody
				score[k] = float64(len(played))
			}
		}
		top := upper[0]
		for _, k := range upper[1:] {
			if score[k] > score[top] {
				top = k
			}
		}
		upper = append([]int{top}, slices.DeleteFunc(upper, func(k int) bool { return k == top })...)
	}
	for _, k := range upper {
		lines = append(lines, RipFamilies[k])
	}
	for i, k := range family[:len(bass)+len(melody)] {
		var n *ripNote
		if i < len(bass) {
			n = &bass[i]
		} else {
			n = &melody[i-len(bass)]
		}
		n.line = slices.Index(upper, k) // -1 for the bass's
		n.second = n.line > 0
	}
	return bass, melody, lines
}
