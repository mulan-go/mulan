package session

import (
	"context"
	"time"
)

type Store interface {
	Clear(ctx context.Context, v string) error
	Get(ctx context.Context, v string) (Data, error)
	Save(ctx context.Context, v Data, lifetime ...time.Duration) error
}

func copyData(v Data) Data {
	if d, ok := v.(*DefaultData); ok {
		return d.snapshot()
	}
	return v
}

// 自定义 Data.New 可能只返回新值。确保会话与存储使用同一令牌。
func issueToken(data Data) string {
	token := data.New()
	if _, ok := data.(*DefaultData); !ok && data.Token() != token {
		data.SetToken(token)
	}
	return token
}

// 首次保存并发发生时，生成 token 和复制数据需要在同一把锁内完成。
// 存储键和分片均从副本取值，不再重新读取请求中的 token。
func dataForSave(v Data) Data {
	if d, ok := v.(*DefaultData); ok {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.Token_ == "" {
			d.Token_ = New()
		}
		return d.snapshotLocked()
	}
	if v.Token() == "" {
		issueToken(v)
	}
	return v
}
