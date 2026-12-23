package transport

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/protocoltest"
)

// protocolTypes are the client messages in docs/PROTOCOL.md. It repeats the
// types on purpose, so that a new constant alone doesn't pass.
var protocolTypes = []string{
	"hello", "ready", "add_bot", "remove_bot", "start", "play", "draw", "arrange", "rematch", "leave", "ping",
}

func FuzzClientMessage(f *testing.F) {
	for _, name := range protocolTypes {
		f.Add(protocoltest.Example(f, protocolPath, "c_"+name))
	}
	// Deeper than encoding/json allows, and too long for a seed file.
	f.Add([]byte(`{"type":"play","table":` + strings.Repeat("[", 20_000) + strings.Repeat("]", 20_000) + "}"))

	f.Fuzz(checkFuzzMessage)
}

// checkFuzzMessage checks what must be true for whatever a client sends.
func checkFuzzMessage(t *testing.T, data []byte) {
	m, err := decodeClientMessage(data)
	if err != nil {
		var refused *lobbies.Error
		if !errors.As(err, &refused) || refused.Code != lobbies.CodeBadRequest {
			t.Errorf("error = %v, want code %s", err, lobbies.CodeBadRequest)
		}
		if !reflect.DeepEqual(m, clientMessage{}) {
			t.Errorf("the refused message is %+v, want an empty one", m)
		}
		return
	}

	if !slices.Contains(protocolTypes, m.Type) {
		t.Errorf("accepted the unknown type %q", m.Type)
	}
	if !json.Valid(data) {
		t.Error("accepted invalid JSON")
	}
	// The handlers use these without a check.
	if (m.Type == "ready" && m.Ready == nil) || (m.Type == "remove_bot" && m.Seat == nil) ||
		((m.Type == "play" || m.Type == "arrange") && m.Table == nil) {
		t.Errorf("accepted %q without its field", m.Type)
	}
}
