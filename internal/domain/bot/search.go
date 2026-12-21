package bot

import (
	"cmp"
	"math/bits"
	"math/rand/v2"
	"slices"

	"go-rummi-q-server/internal/domain/game"
)

const (
	// maxNodes limits one search. A move needs two at most, so it tries no more
	// than 20,000 combinations.
	maxNodes = 10_000

	// minInitialMeld is what the first melds of a player must be worth in total.
	minInitialMeld = 30

	colorCount   = 4
	numberCount  = 13
	maxGroup     = colorCount
	maxRunWindow = 5 // a longer run splits into runs of 3 to 5

	jokerFace = colorCount * numberCount
	faceCount = jokerFace + 1
)

// goal says which set of melds a search looks for.
type goal int

const (
	initialMeld goal = iota // worth enough, with few jokers
	anyMelds                // as many tiles as possible
)

// score is what a set of melds is judged by.
type score struct {
	real   int // tiles that are not jokers
	jokers int
	value  int
}

// better reports whether a is a better set than b.
func (g goal) better(a, b score) bool {
	moreReal := cmp.Compare(a.real, b.real)
	fewerJokers := cmp.Compare(b.jokers, a.jokers)
	moreValue := cmp.Compare(a.value, b.value)
	if g == initialMeld {
		return cmp.Or(fewerJokers, moreReal, moreValue) > 0
	}
	return cmp.Or(moreReal, fewerJokers, moreValue) > 0
}

// allows reports whether the set may be played at all.
func (g goal) allows(s score) bool {
	return g != initialMeld || s.value >= minInitialMeld
}

// findMelds returns the best set of melds that can be laid from the rack
// together, or nil. Without jokers, it leaves those in the rack alone.
func findMelds(rack []game.Tile, want goal, jokers bool, r *rand.Rand) []game.Meld {
	h := newHand(rack)
	if !jokers {
		h[jokerFace] = nil
	}
	s := newSearch(h, want, r)
	s.visit(0)

	var melds []game.Meld
	for _, i := range s.best {
		melds = append(melds, h.take(s.candidates[i].faces))
	}
	return melds
}

// ## Hand ##

// hand holds the rack's tiles by face. The two copies of a tile have the same
// face, and so have the jokers.
type hand [faceCount][]game.Tile

func newHand(rack []game.Tile) *hand {
	h := &hand{}
	for _, t := range rack {
		f := faceOf(t)
		h[f] = append(h[f], t)
	}
	return h
}

func faceOf(t game.Tile) int {
	color := 0
	switch t.Color() {
	case game.ColorRed:
		color = 0
	case game.ColorBlue:
		color = 1
	case game.ColorBlack:
		color = 2
	case game.ColorPurple:
		color = 3
	default:
		return jokerFace
	}
	return color*numberCount + t.Number() - 1
}

// take removes one tile per face and returns them in the same order.
func (h *hand) take(faces []int) game.Meld {
	m := make(game.Meld, len(faces))
	for i, f := range faces {
		m[i] = h[f][0]
		h[f] = h[f][1:]
	}
	return m
}

// ## Candidates ##

// candidate is one meld that the hand can make.
type candidate struct {
	faces []int
	score score
}

// candidates returns every meld to consider, in a fixed order.
func (h *hand) candidates() []candidate {
	var found []candidate
	add := func(faces []int) {
		if c, ok := h.candidate(faces); ok {
			found = append(found, c)
		}
	}
	jokers := len(h[jokerFace])

	for color := range colorCount {
		for length := game.MinMeldLength; length <= maxRunWindow; length++ {
			for start := 0; start+length <= numberCount; start++ {
				// Each set bit is a position that a joker takes.
				for mask := uint(0); mask < 1<<length; mask++ {
					if bits.OnesCount(mask) > jokers {
						continue
					}
					faces := make([]int, length)
					for i := range faces {
						faces[i] = color*numberCount + start + i
						if mask&(1<<i) != 0 {
							faces[i] = jokerFace
						}
					}
					add(faces)
				}
			}
		}
	}

	for number := range numberCount {
		// Each set bit is a colour in the group.
		for mask := uint(1); mask < 1<<colorCount; mask++ {
			var faces []int
			for color := range colorCount {
				if mask&(1<<color) != 0 {
					faces = append(faces, color*numberCount+number)
				}
			}
			for used := 0; used <= jokers && len(faces) <= maxGroup; used++ {
				if len(faces) >= game.MinMeldLength {
					add(slices.Clone(faces))
				}
				faces = append(faces, jokerFace)
			}
		}
	}
	return found
}

// candidate reports false if the hand lacks a tile for the meld, or if the meld
// is not valid or wastes a joker.
func (h *hand) candidate(faces []int) (candidate, bool) {
	m := make(game.Meld, len(faces))
	s := score{}
	for i, f := range faces {
		if len(h[f]) == 0 {
			return candidate{}, false
		}
		m[i] = h[f][0] // the copy doesn't matter here, not even for two jokers
		if f == jokerFace {
			s.jokers++
		} else {
			s.real++
		}
	}
	kind, value := game.Classify(m)
	if kind == game.Invalid || !needsJokers(m) {
		return candidate{}, false
	}
	s.value = value
	return candidate{faces: faces, score: s}, true
}

// needsJokers reports whether every joker in the valid meld is needed: the real
// tiles hold no meld of their own, and without any one joker the rest is invalid.
// It is true for a meld without jokers.
func needsJokers(m game.Meld) bool {
	real := slices.DeleteFunc(slices.Clone(m), game.Tile.IsJoker)
	if len(real) == len(m) {
		return true
	}
	// The real tiles are in order, so a meld among them would be 3 in a row.
	for i := 0; i+game.MinMeldLength <= len(real); i++ {
		if real[i : i+game.MinMeldLength].Valid() {
			return false
		}
	}
	for i, t := range m {
		if t.IsJoker() && slices.Delete(slices.Clone(m), i, i+1).Valid() {
			return false
		}
	}
	return true
}

// ## Search ##

// search tries sets of candidates, depth first. The first candidates are the most
// promising, so that the best set so far is a good one if it hits the limit.
type search struct {
	want       goal
	candidates []candidate
	left       [faceCount]int // tiles that the current set doesn't use

	nodes   int
	current []int // indexes of candidates
	score   score // of current

	best      []int // nil if no set is good enough
	bestScore score
}

func newSearch(h *hand, want goal, r *rand.Rand) *search {
	s := &search{want: want, candidates: h.candidates()}
	for f, tiles := range h {
		s.left[f] = len(tiles)
	}
	// Among equals, chance decides.
	r.Shuffle(len(s.candidates), func(i, j int) {
		s.candidates[i], s.candidates[j] = s.candidates[j], s.candidates[i]
	})
	slices.SortStableFunc(s.candidates, func(a, b candidate) int {
		return cmp.Or(
			cmp.Compare(b.score.real, a.score.real),
			cmp.Compare(b.score.value, a.score.value),
		)
	})
	return s
}

// visit looks at the current set, and at all sets that add candidates from the
// given index on.
func (s *search) visit(from int) {
	s.nodes++
	if len(s.current) > 0 && s.want.allows(s.score) &&
		(s.best == nil || s.want.better(s.score, s.bestScore)) {
		s.best, s.bestScore = slices.Clone(s.current), s.score
	}
	for i := from; i < len(s.candidates) && s.nodes < maxNodes; i++ {
		c := &s.candidates[i]
		if !s.reserve(c.faces) {
			continue
		}
		before := s.score
		s.score.real += c.score.real
		s.score.jokers += c.score.jokers
		s.score.value += c.score.value
		s.current = append(s.current, i)

		s.visit(i) // not i+1: there may be two copies of every tile

		s.current = s.current[:len(s.current)-1]
		s.score = before
		s.release(c.faces)
	}
}

// reserve takes the faces out of left. If one is missing, it changes nothing and
// reports false.
func (s *search) reserve(faces []int) bool {
	for i, f := range faces {
		if s.left[f] == 0 {
			s.release(faces[:i])
			return false
		}
		s.left[f]--
	}
	return true
}

func (s *search) release(faces []int) {
	for _, f := range faces {
		s.left[f]++
	}
}
