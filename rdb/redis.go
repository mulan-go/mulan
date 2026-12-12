package rdb

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/redis/go-redis/v9"
)

var Nil = redis.Nil

func New(cfg *Config) (*redis.Client, error) {
	return NewContext(context.Background(), cfg)
}

// NewContext creates a client and checks the connection with ctx. After
// initialization each command uses its own context and deadline.
func NewContext(ctx context.Context, cfg *Config) (*redis.Client, error) {
	if cfg == nil {
		return nil, errors.New("missing Redis config")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("Redis port must be between 1 and 65535")
	}
	if cfg.DB < 0 {
		// go-redis sends SELECT only for positive indices, so a negative
		// index would otherwise silently use database zero.
		return nil, errors.New("Redis database index cannot be negative")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:                  cfg.Addr(),
		Password:              cfg.Pass,
		DB:                    cfg.DB,
		ContextTimeoutEnabled: true,
	})
	if cfg.Debug {
		rdb.AddHook(DebugHook{})
	}
	err := rdb.Ping(ctx).Err()
	if err != nil {
		_ = rdb.Close()
		// A failed HELLO may lose the driver's context wrapper. The socket
		// deadline can also fire before the context timer runs.
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) && errors.Is(err, os.ErrDeadlineExceeded) {
			return nil, errors.Join(context.DeadlineExceeded, err)
		}
		return nil, err
	}
	return rdb, nil
}
