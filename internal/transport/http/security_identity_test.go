package transport

import (
	"io"
	"math/rand/v2"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestIdentityBadToken(t *testing.T) {
	t.Parallel()
	l := newSecurityLobby(t, anySeed, "Ada")
	ada := l.clients[0].player
	if got := l.request(ada.address, "GET", "/api/players/me", "Bearer "+ada.token, "").status; got != http.StatusOK {
		t.Fatalf("status = %d for the valid token, want 200", got)
	}

	tokens := map[string]string{
		"player id of another": ada.id,
		"one character short":  ada.token[:len(ada.token)-1],
		"one character long":   ada.token + "0",
		"10,000 characters":    ada.token + strings.Repeat("0", 10_000-len(ada.token)),
		"empty":                "",
	}
	for name, token := range tokens {
		t.Run("http/"+name, func(t *testing.T) {
			checkUnauthorized(t, l, "Bearer "+token)
		})
		t.Run("hello/"+name, func(t *testing.T) {
			before := l.views()
			c := l.open()
			c.send(map[string]any{"type": "hello", "token": token})
			c.wantUnauthorized()
			l.checkUnchanged(before)
		})
	}
	t.Run("http/only the scheme", func(t *testing.T) { checkUnauthorized(t, l, "Bearer") })
}

func checkUnauthorized(t *testing.T, l *securityLobby, authorization string) {
	t.Helper()
	for _, r := range []struct{ method, path string }{{"GET", "/api/players/me"}, {"POST", "/api/lobbies"}} {
		resp := l.request(l.address(), r.method, r.path, authorization, `{}`)
		inner, _ := parseObject(t, resp.body)["error"].(map[string]any)
		if resp.status != http.StatusUnauthorized || inner["code"] != codeUnauthorized {
			t.Errorf("%s %s: status = %d, body %s; want unauthorized", r.method, r.path, resp.status, resp.body)
		}
	}
}

func TestIdentityFullLobby(t *testing.T) {
	t.Parallel()
	l := newSecurityLobby(t, anySeed, "Ada", "Linus", "Grace", "Alan")
	before := l.views()
	late := l.hello(l.player("Late"))
	late.wantError("lobby_full", "")
	late.wantCloseCode(websocket.ClosePolicyViolation)
	l.checkUnchanged(before)
}

func TestIdentityGuessCodes(t *testing.T) {
	t.Parallel()
	const alphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	l := newSecurityLobby(t, anySeed, "Ada")
	random := rand.New(rand.NewPCG(1, 2))
	guess := func() string {
		for {
			code := make([]byte, 6)
			for i := range code {
				code[i] = alphabet[random.IntN(len(alphabet))]
			}
			if string(code) != l.code {
				return string(code)
			}
		}
	}
	comparable := func(header http.Header) http.Header {
		header = header.Clone()
		header.Del("Date")
		return header
	}

	var first securityResponse
	var address string
	for i := range 1000 {
		if i%250 == 0 { // the limit is 300 per minute
			address = l.address()
		}
		resp := l.request(address, "GET", "/api/lobbies/"+guess(), "", "")
		resp.header = comparable(resp.header)
		if i == 0 {
			first = resp
			inner, _ := parseObject(t, resp.body)["error"].(map[string]any)
			if resp.status != http.StatusNotFound || inner["code"] != codeNotFound {
				t.Fatalf("status = %d, body %s; want not_found", resp.status, resp.body)
			}
		}
		if !reflect.DeepEqual(resp, first) {
			t.Fatalf("guess %d: %+v, but the first was %+v", i, resp, first)
		}
	}

	for range 5 {
		_, resp, err := l.dial(l.address(), guess())
		if err == nil || resp == nil {
			t.Fatalf("dial: error = %v, response %v; want a refused upgrade", err, resp)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		got := securityResponse{resp.StatusCode, comparable(resp.Header), string(body)}
		if !reflect.DeepEqual(got, first) {
			t.Errorf("WebSocket: %+v, want %+v", got, first)
		}
	}

	if got := l.request(l.address(), "GET", "/api/lobbies/"+l.code, "", "").status; got != http.StatusOK {
		t.Errorf("status = %d for the live lobby, want 200", got)
	}
}
