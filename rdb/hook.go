package rdb

import (
	"context"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

type DebugHook struct{}

// 当创建网络连接时调用
func (DebugHook) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

// 执行命令时调用
func (DebugHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if entry := zap.L().Check(zap.DebugLevel, "redis"); entry != nil {
			entry.Write(zap.String("cmd", cmd.Name()))
		}
		return next(ctx, cmd)
	}
}

// 执行管道命令时调用
func (DebugHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
