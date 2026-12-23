package store_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"go-rummi-q-server/internal/store"
)

const playerTTL = 90 * 24 * time.Hour

// fakeRedis answers the commands of the store without a network. It knows only
// what these tests need, and fails for all else.
type fakeRedis struct {
	texts        map[string]string
	hashes       map[string]map[string]string
	ttls         map[string]time.Duration // of the keys that expire
	transactions int
}

// newFakeRedis returns a store on a new fake. The keys begin with "rq:".
func newFakeRedis(t *testing.T) (*store.Redis, *fakeRedis) {
	t.Helper()
	fake := &fakeRedis{
		texts:  make(map[string]string),
		hashes: make(map[string]map[string]string),
		ttls:   make(map[string]time.Duration),
	}
	client := redis.NewClient(&redis.Options{Addr: "redis.test:6379"})
	client.AddHook(fake)
	t.Cleanup(func() { _ = client.Close() })
	return store.NewRedis(client), fake
}

func (f *fakeRedis) DialHook(redis.DialHook) redis.DialHook {
	return func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("the fake has no network")
	}
}

func (f *fakeRedis) ProcessHook(redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error { return f.run(cmd) }
}

func (f *fakeRedis) ProcessPipelineHook(redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(_ context.Context, cmds []redis.Cmder) error {
		if cmds[0].Name() == "multi" && cmds[len(cmds)-1].Name() == "exec" {
			f.transactions++
			cmds = cmds[1 : len(cmds)-1]
		}
		for _, cmd := range cmds {
			if err := f.run(cmd); err != nil {
				return err
			}
		}
		return nil
	}
}

func (f *fakeRedis) run(cmd redis.Cmder) error {
	var args []string
	for _, arg := range cmd.Args() {
		args = append(args, fmt.Sprint(arg))
	}
	key := args[1]
	switch cmd.Name() {
	case "get":
		text, ok := f.texts[key]
		if !ok {
			cmd.SetErr(redis.Nil)
			return redis.Nil
		}
		cmd.(*redis.StringCmd).SetVal(text)
	case "hgetall":
		cmd.(*redis.MapStringStringCmd).SetVal(f.hashes[key])
	case "set":
		f.texts[key] = args[2]
		delete(f.ttls, key) // as in Redis, unless the command has a new one
		if len(args) == 5 && args[3] == "ex" {
			return f.expire(key, args[4])
		}
	case "hset":
		if f.hashes[key] == nil {
			f.hashes[key] = make(map[string]string)
		}
		for i := 2; i+1 < len(args); i += 2 {
			f.hashes[key][args[i]] = args[i+1]
		}
	case "expire":
		return f.expire(key, args[2])
	case "hincrby", "zincrby":
	default:
		err := fmt.Errorf("the fake doesn't know %q", args)
		cmd.SetErr(err)
		return err
	}
	return nil
}

func (f *fakeRedis) expire(key, seconds string) error {
	ttl, err := time.ParseDuration(seconds + "s")
	if err == nil && (f.texts[key] != "" || f.hashes[key] != nil) {
		f.ttls[key] = ttl
	}
	return err
}

// evict removes the key, as Redis does when its memory is full.
func (f *fakeRedis) evict(key string) {
	delete(f.texts, key)
	delete(f.hashes, key)
	delete(f.ttls, key)
}

func expiringPlayer() (p store.Player, playerKey, tokenKey string) {
	p = store.Player{ID: "p_1", Name: "Ada", TokenHash: store.HashToken("tok_1"), CreatedAt: time.Unix(0, 0).UTC()}
	return p, "rq:player:p_1", "rq:token:" + p.TokenHash
}

func TestRedisPlayersExpire(t *testing.T) {
	s, fake := newFakeRedis(t)
	p, playerKey, tokenKey := expiringPlayer()
	check := func(when string) {
		t.Helper()
		if fake.ttls[playerKey] != playerTTL || fake.ttls[tokenKey] != playerTTL {
			t.Errorf("%s: the keys expire in %v, want both in %v", when, fake.ttls, playerTTL)
		}
	}
	if err := s.PutPlayer(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	check("after PutPlayer")

	clear(fake.ttls) // like the keys of an older version
	if got, err := s.PlayerByToken(t.Context(), "tok_1"); err != nil || got != p {
		t.Fatalf("PlayerByToken = %+v, %v, want %+v", got, err, p)
	}
	check("after PlayerByToken")
	if fake.transactions != 2 {
		t.Errorf("%d transactions, want one for each call", fake.transactions)
	}
}

func TestRedisReplacedTokenIsNotRenewed(t *testing.T) {
	s, fake := newFakeRedis(t)
	p, _, _ := expiringPlayer()
	if err := s.PutPlayer(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.TokenHash = store.HashToken("tok_2")
	if err := s.PutPlayer(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	clear(fake.ttls)
	if _, err := s.PlayerByToken(t.Context(), "tok_1"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("PlayerByToken error = %v, want ErrNotFound", err)
	}
	if len(fake.ttls) != 0 {
		t.Errorf("a replaced token renewed %v", fake.ttls)
	}
}

func TestRedisStandingsStay(t *testing.T) {
	s, fake := newFakeRedis(t)
	if err := s.AddResult(t.Context(), store.Result{PlayerID: "p_1", PlayerName: "Ada", Won: true, Score: 5}); err != nil {
		t.Fatal(err)
	}
	if fake.hashes["rq:standing:p_1"]["name"] != "Ada" {
		t.Fatal("the result was not stored")
	}
	if len(fake.ttls) != 0 {
		t.Errorf("a result expires: %v", fake.ttls)
	}
}

// TestRedisHalfAPlayer removes one of the two keys of a player.
func TestRedisHalfAPlayer(t *testing.T) {
	p, playerKey, tokenKey := expiringPlayer()
	for name, key := range map[string]string{"player": playerKey, "token": tokenKey} {
		t.Run("without the "+name, func(t *testing.T) {
			s, fake := newFakeRedis(t)
			if err := s.PutPlayer(t.Context(), p); err != nil {
				t.Fatal(err)
			}
			fake.evict(key)
			if _, err := s.PlayerByToken(t.Context(), "tok_1"); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("error = %v, want ErrNotFound", err)
			}
		})
	}
}

// TestRedisRealExpiry asks a real Redis which keys expire.
func TestRedisRealExpiry(t *testing.T) {
	client := realRedis(t)
	prefix := newPrefix(t, client)
	s := store.NewRedisWithPrefix(client, prefix)
	p, playerKey, tokenKey := expiringPlayer()
	if err := s.PutPlayer(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := s.AddResult(t.Context(), store.Result{PlayerID: p.ID, PlayerName: p.Name, Score: 1}); err != nil {
		t.Fatal(err)
	}

	ttl := func(key string) time.Duration {
		t.Helper()
		got, err := client.TTL(t.Context(), prefix+strings.TrimPrefix(key, "rq:")).Result()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	expires := func(key string) bool {
		got := ttl(key)
		return got > playerTTL-time.Hour && got <= playerTTL
	}
	if !expires(playerKey) || !expires(tokenKey) {
		t.Error("a new player doesn't expire in 90 days")
	}
	for _, key := range []string{playerKey, tokenKey} {
		if err := client.Persist(t.Context(), prefix+strings.TrimPrefix(key, "rq:")).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.PlayerByToken(t.Context(), "tok_1"); err != nil {
		t.Fatal(err)
	}
	if !expires(playerKey) || !expires(tokenKey) {
		t.Error("the token doesn't renew the player")
	}
	for _, key := range []string{"rq:standing:p_1", "rq:leaderboard"} {
		if got := ttl(key); got != -1 { // no expiry
			t.Errorf("%s: TTL = %v, want none", key, got)
		}
	}
}

// realRedis returns a client for the server of the tests, or skips the test.
func realRedis(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("RQ_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("RQ_TEST_REDIS_ADDR is not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("ping redis at %s: %v", addr, err)
	}
	return client
}
