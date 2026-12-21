package game

// Code says why a move was refused. The values are those of docs/PROTOCOL.md.
type Code string

// CodeNotYourTurn refuses a move out of turn or after the end. In the protocol
// it is an error code of its own; all the others are a detail of invalid_play.
const CodeNotYourTurn Code = "not_your_turn"

// The reasons to refuse a play, in the order they are checked.
const (
	CodeDuplicateTile           Code = "duplicate_tile"
	CodeTableTilesMissing       Code = "table_tiles_missing"
	CodeTilesNotOwned           Code = "tiles_not_owned"
	CodeNoTilePlayed            Code = "no_tile_played"
	CodeMeldInvalid             Code = "meld_invalid"
	CodeInitialMeldTouchesTable Code = "initial_meld_touches_table"
	CodeInitialMeldTooLow       Code = "initial_meld_too_low"
)

// PlayError is a refused move. The game is as it was before.
type PlayError struct {
	Code Code
}

// Error returns a fixed message. It names no tiles: they may be secret.
func (e *PlayError) Error() string {
	switch e.Code {
	case CodeNotYourTurn:
		return "it is not your turn"
	case CodeDuplicateTile:
		return "a tile is used twice"
	case CodeTableTilesMissing:
		return "a tile is missing from the table"
	case CodeTilesNotOwned:
		return "a new tile is not in your rack"
	case CodeNoTilePlayed:
		return "no tile was played"
	case CodeMeldInvalid:
		return "a meld on the table is not valid"
	case CodeInitialMeldTouchesTable:
		return "the initial meld must leave the table as it is"
	case CodeInitialMeldTooLow:
		return "the initial meld is worth too little"
	default:
		return "the move is not allowed"
	}
}
