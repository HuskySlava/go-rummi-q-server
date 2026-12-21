package game

// Meld is an ordered list of tiles on the table. The order matters: a joker in
// a run takes its number from its position.
type Meld []Tile

// MinMeldLength is the fewest tiles a run or a group can have.
const MinMeldLength = 3

// maxGroupLength is one tile per colour, jokers included.
const maxGroupLength = 4

// Kind says what a meld is.
type Kind int

// The kinds of meld. The zero Kind is Invalid.
const (
	Invalid Kind = iota
	Run
	Group
)

// Classify returns the kind of the meld and its value, or Invalid and 0. A
// joker counts as the number it stands for. If the meld is both a run and a
// group, the higher value wins, and Run wins a tie.
//
// It looks only at the meld itself, not at whether a tile is used twice.
func Classify(m Meld) (kind Kind, value int) {
	if v, ok := runValue(m); ok {
		kind, value = Run, v
	}
	if v, ok := groupValue(m); ok && v > value {
		kind, value = Group, v
	}
	return kind, value
}

// Valid reports whether the meld is a run or a group.
func (m Meld) Valid() bool {
	kind, _ := Classify(m)
	return kind != Invalid
}

// runValue returns the value of the meld as a run, and false if it is not one.
// The tiles are checked in the order given, never sorted.
func runValue(m Meld) (int, bool) {
	first := m.firstReal()
	if len(m) < MinMeldLength || first < 0 {
		return 0, false
	}

	// One real tile fixes the number of every position, jokers included.
	start := m[first].Number() - first
	if start < 1 || start+len(m)-1 > maxNumber {
		return 0, false
	}

	value := 0
	for i, t := range m {
		number := start + i
		if !t.IsJoker() && (t.Number() != number || t.Color() != m[first].Color()) {
			return 0, false
		}
		value += number
	}
	return value, true
}

// groupValue returns the value of the meld as a group, and false if it is not
// one.
func groupValue(m Meld) (int, bool) {
	first := m.firstReal()
	if len(m) < MinMeldLength || len(m) > maxGroupLength || first < 0 {
		return 0, false
	}

	// The zero Tile has number 0 and is not a tile.
	number := m[first].Number()
	if number < 1 || number > maxNumber {
		return 0, false
	}

	for i, t := range m {
		if t.IsJoker() {
			continue
		}
		if t.Number() != number {
			return 0, false
		}
		for _, earlier := range m[:i] { // at most 3, and a joker never matches
			if earlier.Color() == t.Color() {
				return 0, false
			}
		}
	}
	return number * len(m), true
}

// firstReal returns the index of the first tile that is not a joker, or -1.
func (m Meld) firstReal() int {
	for i, t := range m {
		if !t.IsJoker() {
			return i
		}
	}
	return -1
}
