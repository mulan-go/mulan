package rdb

import (
	"context"
	"errors"

	"github.com/redis/go-redis/v9"
)

var Nil = redis.Nil

func New(cfg *Config) (*redis.Client, error) {
	if cfg == nil {
		return nil, errors.New("missing Redis config")
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr(),
		Password: cfg.Pass,
		DB:       cfg.DB,
	})
	if cfg.Debug {
		rdb.AddHook(DebugHook{})
	}
	err := rdb.Ping(context.Background()).Err()
	if err != nil {
		_ = rdb.Close()
		return nil, err
	}
	return rdb, nil
}
