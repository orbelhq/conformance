package checks

import "context"

// redisFailure is a way for Redis to stop accepting writes.
type redisFailure struct {
	name  string
	begin func(context.Context, proxiedStore) error
	// event is what the core says of it in the logs.
	event string
}

func redisFailures() []redisFailure {
	cut := func(_ context.Context, redis proxiedStore) error {
		redis.proxy.Cut()

		return nil
	}
	freeze := func(_ context.Context, redis proxiedStore) error {
		redis.proxy.Freeze()

		return nil
	}
	fill := func(ctx context.Context, redis proxiedStore) error { return redis.limitMemory(ctx, 1) }

	return []redisFailure{
		{"cut", cut, redisStore().failureEvent},
		{"frozen", freeze, redisStore().failureEvent},
		{"full", fill, fullRedisEvent},
	}
}

// restore ends every failure.
func (s proxiedStore) restore(ctx context.Context) error {
	s.proxy.Restore()

	return s.limitMemory(ctx, 0)
}
