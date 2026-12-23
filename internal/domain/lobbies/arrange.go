package lobbies

// Arranging is the protocol's arranging message: the table as the player on turn
// has it right now. It is never changed once it is stored, so it may be shared.
type Arranging struct {
	Type  string     `json:"type"`
	Seat  int        `json:"seat"`
	Table [][]string `json:"table"`
}

// Arrange keeps the table that the seat is arranging, given as tile ids, until
// the turn ends. It changes nothing that View shows.
func (l *Lobby) Arrange(seat int, table [][]string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.arrange(seat, table)
}

// Arranging returns the last accepted Arrange of the running turn, and false if
// there is none.
func (l *Lobby) Arranging() (Arranging, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.arranging == nil || l.closed || l.status != StatusPlaying {
		return Arranging{}, false
	}
	return *l.arranging, true
}

// ## helpers ##

// arrange does the work of Arrange. It needs mu to be held.
//
// It must not call changed: that would raise the version and start the timer
// again, but for the game nothing has happened.
func (l *Lobby) arrange(seat int, table [][]string) error {
	if err := l.checkTurn(seat); err != nil {
		return err
	}
	melds, err := parseTable(table)
	if err == nil {
		err = l.game.CheckArrangement(seat, melds)
	}
	if err != nil {
		// One answer for every fault, so that it doesn't tell where a tile is.
		return refuse(CodeBadRequest, "The table must have all its tiles once, and else only tiles of your rack.")
	}
	ids := make([][]string, len(melds)) // a copy, because the caller keeps table
	for i, m := range melds {
		ids[i] = tileIDs(m)
	}
	l.arranging = &Arranging{Type: "arranging", Seat: seat, Table: ids}
	return nil
}
