package checks

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// fullRedisEvent says in the logs that Redis refuses to write.
	fullRedisEvent = "redis.refused"

	// longestLife gives how many milliseconds the last key has left, or -1 when a key never ends.
	longestLife = `EVAL "local longest = 0 for _, key in ipairs(redis.call('KEYS', '*')) do ` +
		`local left = redis.call('PTTL', key) if left == -1 then return -1 end longest = math.max(longest, left) end ` +
		`return longest" 0`

	// keyCount leaves out the keys that have ended, and DBSIZE does not.
	keyCount = `EVAL "return #redis.call('KEYS', '*')" 0`

	// eachValue gives every key with what it holds, in hexadecimal. DUMP can compress a text: only a type that is not
	// in this list needs it.
	eachValue = `EVAL "local all = {} for _, key in ipairs(redis.call('KEYS', '*')) do ` +
		`local kind = redis.call('TYPE', key).ok local value = nil ` +
		`if kind == 'string' then value = redis.call('GET', key) ` +
		`elseif kind == 'hash' then value = table.concat(redis.call('HGETALL', key), ' ') ` +
		`elseif kind == 'zset' then value = table.concat(redis.call('ZRANGE', key, 0, -1), ' ') ` +
		`elseif kind == 'set' then value = table.concat(redis.call('SMEMBERS', key), ' ') ` +
		`elseif kind == 'list' then value = table.concat(redis.call('LRANGE', key, 0, -1), ' ') ` +
		`else value = redis.call('DUMP', key) end table.insert(all, key .. ' ' .. value) end ` +
		`return (string.gsub(table.concat(all, ' '), '.', ` +
		`function(byte) return string.format('%02x', string.byte(byte)) end))" 0`

	// loseKey takes away one key, by its place among their names, and gives how many there were.
	loseKey = `EVAL "local keys = redis.call('KEYS', '*') table.sort(keys) ` +
		`if keys[%d] then redis.call('DEL', keys[%[1]d]) end return #keys" 0`
)

// ask sends one command to Redis itself, without the proxy.
func (s proxiedStore) ask(ctx context.Context, command string) (string, error) {
	answer, err := s.database.Run(ctx, command)
	if err == nil && strings.HasPrefix(answer, "(error)") {
		err = fmt.Errorf("the check asked Redis for something that it refuses: %s", answer)
	}

	return answer, err
}

func (s proxiedStore) askNumber(ctx context.Context, command string) (int, error) {
	answer, err := s.ask(ctx, command)
	if err != nil {
		return 0, err
	}

	number := 0
	_, err = fmt.Sscanf(answer, "(integer) %d", &number)

	return number, err
}

// holdsNone looks for secrets in the keys of Redis and in their values.
func (s proxiedStore) holdsNone(ctx context.Context, secrets ...string) error {
	kept, err := s.ask(ctx, eachValue)
	if err != nil {
		return err
	}

	for _, secret := range secrets {
		if strings.Contains(kept, hex.EncodeToString([]byte(secret))) {
			return fmt.Errorf("a key or a value of Redis holds %q as it is", secret)
		}
	}

	return nil
}

// endsEachKeyWithin expects that each key ends, and that the last one lasts nearly this time.
func (s proxiedStore) endsEachKeyWithin(ctx context.Context, expected time.Duration) error {
	left, err := s.askNumber(ctx, longestLife)
	if err != nil {
		return err
	}

	longest := time.Duration(left) * time.Millisecond
	if left == -1 {
		return errors.New("a key of Redis never ends")
	}

	if longest > expected || longest < expected-time.Minute {
		return fmt.Errorf("the last key of Redis ends in %s, expected %s", longest, expected)
	}

	return nil
}

func (s proxiedStore) loseEverything(ctx context.Context) error {
	_, err := s.ask(ctx, "FLUSHALL")

	return err
}

func (s proxiedStore) holdsSomething(ctx context.Context) error {
	keys, err := s.askNumber(ctx, "DBSIZE")
	if err == nil && keys == 0 {
		err = errors.New("nothing is in Redis")
	}

	return err
}

// limitMemory makes Redis full with 1 byte, and gives it all the memory again with 0.
func (s proxiedStore) limitMemory(ctx context.Context, bytes int) error {
	_, err := s.ask(ctx, fmt.Sprintf("CONFIG SET maxmemory %d", bytes))

	return err
}
