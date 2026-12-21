package lobbies

import (
	"errors"
	"strings"

	"go-rummi-q-server/internal/domain/game"
)

// Code is an error code of docs/PROTOCOL.md.
type Code string

// The error codes that this package returns.
const (
	CodeBadRequest     Code = "bad_request"
	CodeNotFound       Code = "not_found"
	CodeLobbyFull      Code = "lobby_full"
	CodeGameInProgress Code = "game_in_progress"
	CodeRateLimited    Code = "rate_limited"
	CodeInternal       Code = "internal"
	CodeNotHost        Code = "not_host"
	CodeNotYourTurn    Code = "not_your_turn"
	CodeNotReady       Code = "not_ready"
	CodeInvalidPlay    Code = "invalid_play"
)

// ErrTooManyLobbies is returned by Manager.Create when the player or the whole
// server has as many live lobbies as allowed.
var ErrTooManyLobbies = refuse(CodeRateLimited, "There are too many open lobbies. Try again later.")

// Error is a refused request. Code, Message and Detail are safe to send to the
// client: they name no tiles. Detail is empty unless the code is CodeInvalidPlay.
type Error struct {
	Code    Code
	Message string
	Detail  string

	cause error
}

// Error returns the message and the cause. It is for logs: send Message to the
// client instead.
func (e *Error) Error() string {
	if e.cause != nil {
		return e.Message + " " + e.cause.Error()
	}
	return e.Message
}

// Unwrap returns the cause of an internal error, and nil for all others.
func (e *Error) Unwrap() error { return e.cause }

func refuse(code Code, message string) error {
	return &Error{Code: code, Message: message}
}

func internalError(cause error) error {
	return &Error{Code: CodeInternal, Message: "Something went wrong.", cause: cause}
}

// moveError converts an error of the game to an *Error.
func moveError(err error) error {
	var refused *game.PlayError
	if !errors.As(err, &refused) {
		return internalError(err)
	}
	text := refused.Error()
	message := strings.ToUpper(text[:1]) + text[1:] + "."
	if refused.Code == game.CodeNotYourTurn {
		return refuse(CodeNotYourTurn, message)
	}
	return &Error{Code: CodeInvalidPlay, Message: message, Detail: string(refused.Code)}
}
