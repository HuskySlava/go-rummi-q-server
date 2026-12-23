package transport

import (
	"encoding/json"
	"errors"
	"log/slog"
	"unicode/utf8"

	"go-rummi-q-server/internal/domain/lobbies"
)

// The types of client messages.
const (
	typeHello     = "hello"
	typeReady     = "ready"
	typeAddBot    = "add_bot"
	typeRemoveBot = "remove_bot"
	typeStart     = "start"
	typePlay      = "play"
	typeDraw      = "draw"
	typeArrange   = "arrange"
	typeRematch   = "rematch"
	typeLeave     = "leave"
	typePing      = "ping"
)

// clientMessage is any message of a client. The pointers are nil if the field is
// missing, and set if the type needs the field.
type clientMessage struct {
	Type  string      `json:"type"`
	Token string      `json:"token"` // hello; never log it
	Ready *bool       `json:"ready"` // ready
	Seat  *int        `json:"seat"`  // remove_bot
	Table *[][]string `json:"table"` // play, arrange
}

type errorMessage struct {
	Type  string    `json:"type"`
	Error errorBody `json:"error"`
}

type pongMessage struct {
	Type string `json:"type"`
}

// decodeClientMessage reads a message and checks that it has the fields its type
// needs. Its errors are safe to send: they never repeat the input.
func decodeClientMessage(data []byte) (clientMessage, error) {
	var m clientMessage
	// encoding/json silently replaces invalid UTF-8, so check it first.
	if !utf8.Valid(data) || json.Unmarshal(data, &m) != nil {
		return clientMessage{}, badMessage("The message is not valid JSON for this protocol.")
	}

	complete := true
	switch m.Type {
	case typeHello, typeAddBot, typeStart, typeDraw, typeRematch, typeLeave, typePing:
	case typeReady:
		complete = m.Ready != nil
	case typeRemoveBot:
		complete = m.Seat != nil
	case typePlay, typeArrange:
		complete = m.Table != nil
	default:
		return clientMessage{}, badMessage("The message type is unknown.")
	}
	if !complete {
		return clientMessage{}, badMessage("The message lacks a required field.")
	}
	return m, nil
}

func badMessage(message string) error {
	return &lobbies.Error{Code: lobbies.CodeBadRequest, Message: message}
}

// encodeError returns the error message for err. An internal or unknown error is
// logged and not explained.
func encodeError(logger *slog.Logger, err error) []byte {
	var refused *lobbies.Error
	if !errors.As(err, &refused) || refused.Code == lobbies.CodeInternal {
		logger.Error("Failed to handle a WebSocket message", "error", err)
		return encodeErrorBody(errorBody{Code: codeInternal, Message: "Something went wrong."})
	}
	return encodeErrorBody(errorBody{
		Code:    string(refused.Code),
		Message: refused.Message,
		Detail:  refused.Detail,
	})
}

func encodeErrorBody(body errorBody) []byte {
	return encode(errorMessage{Type: "error", Error: body})
}

func encodePong() []byte { return encode(pongMessage{Type: "pong"}) }

// encode is only for the message structs of this package, lobbies.State and
// lobbies.Arranging. They hold nothing that can fail to marshal.
func encode(message any) []byte {
	data, err := json.Marshal(message)
	if err != nil {
		panic("marshal WebSocket message: " + err.Error())
	}
	return data
}
