package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	redisPrefix = "rq:"

	// rankScoreUnit is what one point of score is worth in the sorted set.
	// A win is worth 1, so members sort by score, then wins, and each result
	// can still be added with a plain ZINCRBY. Redis keeps the value as a
	// float64, which is exact up to 2^53: about a million wins and a total
	// score of about 8 billion per player.
	rankScoreUnit = 1 << 20

	// playerTTL is how long a player stays without using the token, so that unused
	// ones don't fill Redis up. It also lets Redis evict them earlier when its
	// memory is full: with the policy volatile-lru, only keys that expire can go.
	playerTTL = 90 * 24 * time.Hour
)

var _ Store = (*Redis)(nil)

// Redis is a Store on a Redis server.
type Redis struct {
	client *redis.Client
	prefix string // of every key; tests use their own
}

// NewRedis returns a store that uses the client, with all keys under "rq:".
// The caller keeps ownership of the client and closes it.
func NewRedis(client *redis.Client) *Redis {
	return &Redis{client: client, prefix: redisPrefix}
}

func (s *Redis) playerKey(id string) string   { return s.prefix + "player:" + id }
func (s *Redis) tokenKey(hash string) string  { return s.prefix + "token:" + hash }
func (s *Redis) standingKey(id string) string { return s.prefix + "standing:" + id }
func (s *Redis) leaderboardKey() string       { return s.prefix + "leaderboard" }

// PutPlayer implements Store. The index entry of a replaced token stays, and
// PlayerByToken ignores it until it expires.
func (s *Redis) PutPlayer(ctx context.Context, p Player) error {
	_, err := s.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HSet(ctx, s.playerKey(p.ID),
			"id", p.ID,
			"name", p.Name,
			"token_hash", p.TokenHash,
			"created_at", p.CreatedAt.UTC().Format(time.RFC3339Nano),
		)
		pipe.Expire(ctx, s.playerKey(p.ID), playerTTL)
		pipe.Set(ctx, s.tokenKey(p.TokenHash), p.ID, playerTTL)
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: put player: %w", err)
	}
	return nil
}

// PlayerByToken implements Store. It also renews the time that the player stays.
// The player is not found if either key is gone: Redis may evict only one.
func (s *Redis) PlayerByToken(ctx context.Context, token string) (Player, error) {
	hash := HashToken(token)
	id, err := s.client.Get(ctx, s.tokenKey(hash)).Result()
	if errors.Is(err, redis.Nil) {
		return Player{}, ErrNotFound
	}
	if err != nil {
		return Player{}, fmt.Errorf("store: player by token: %w", err)
	}

	p, err := s.PlayerByID(ctx, id)
	if err != nil {
		return Player{}, err
	}
	// The player got a new token since this index entry was written.
	if p.TokenHash != hash {
		return Player{}, ErrNotFound
	}

	_, err = s.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Expire(ctx, s.playerKey(id), playerTTL)
		pipe.Expire(ctx, s.tokenKey(hash), playerTTL)
		return nil
	})
	if err != nil {
		return Player{}, fmt.Errorf("store: renew player: %w", err)
	}
	return p, nil
}

// PlayerByID implements Store.
func (s *Redis) PlayerByID(ctx context.Context, id string) (Player, error) {
	fields, err := s.client.HGetAll(ctx, s.playerKey(id)).Result()
	if err != nil {
		return Player{}, fmt.Errorf("store: player by id: %w", err)
	}
	// Redis has no empty hashes: no fields means no key.
	if len(fields) == 0 {
		return Player{}, ErrNotFound
	}

	created, err := time.Parse(time.RFC3339Nano, fields["created_at"])
	if err != nil {
		return Player{}, fmt.Errorf("store: player %q: created_at: %w", id, err)
	}
	return Player{
		ID:        fields["id"],
		Name:      fields["name"],
		TokenHash: fields["token_hash"],
		CreatedAt: created,
	}, nil
}

// AddResult implements Store. Never set an expiry on these keys: having none is
// what keeps Redis from evicting them when its memory is full.
func (s *Redis) AddResult(ctx context.Context, r Result) error {
	var wins int64
	if r.Won {
		wins = 1
	}
	rank := int64(r.Score)*rankScoreUnit + wins

	_, err := s.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		key := s.standingKey(r.PlayerID)
		pipe.ZIncrBy(ctx, s.leaderboardKey(), float64(rank), r.PlayerID)
		pipe.HSet(ctx, key, "name", r.PlayerName)
		pipe.HIncrBy(ctx, key, "games", 1)
		pipe.HIncrBy(ctx, key, "wins", wins)
		pipe.HIncrBy(ctx, key, "score", int64(r.Score))
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: add result: %w", err)
	}
	return nil
}

// Top implements Store. The sorted set knows no names, so everyone who ties with
// place n is read too, and the order is made here. The numbers and their order
// always match, but a result added between the reads can change who is included,
// or leave one place too few.
func (s *Redis) Top(ctx context.Context, n int) ([]Standing, error) {
	// Without this, n = 0 would ask for the rank of place -1, which is the last.
	if n <= 0 {
		return []Standing{}, nil
	}

	last, err := s.client.ZRevRangeWithScores(ctx, s.leaderboardKey(), int64(n)-1, int64(n)-1).Result()
	if err != nil {
		return nil, fmt.Errorf("store: top: %w", err)
	}
	lowest := "-inf" // fewer than n players: take them all
	if len(last) > 0 {
		lowest = strconv.FormatFloat(last[0].Score, 'f', -1, 64)
	}
	ids, err := s.client.ZRevRangeByScore(ctx, s.leaderboardKey(), &redis.ZRangeBy{Min: lowest, Max: "+inf"}).Result()
	if err != nil {
		return nil, fmt.Errorf("store: top: %w", err)
	}
	if len(ids) == 0 {
		return []Standing{}, nil
	}

	cmds := make([]*redis.MapStringStringCmd, len(ids))
	_, err = s.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, id := range ids {
			cmds[i] = pipe.HGetAll(ctx, s.standingKey(id))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: top: %w", err)
	}

	top := make([]Standing, len(ids))
	for i, id := range ids {
		top[i], err = parseStanding(id, cmds[i].Val())
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(top, compareStandings)
	return top[:min(n, len(top))], nil
}

func parseStanding(id string, fields map[string]string) (Standing, error) {
	st := Standing{PlayerID: id, PlayerName: fields["name"]}
	for _, f := range []struct {
		name string
		dst  *int
	}{
		{"games", &st.Games},
		{"wins", &st.Wins},
		{"score", &st.Score},
	} {
		v, err := strconv.Atoi(fields[f.name])
		if err != nil {
			return Standing{}, fmt.Errorf("store: standing %q: %s: %w", id, f.name, err)
		}
		*f.dst = v
	}
	return st, nil
}
