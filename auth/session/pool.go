package session

import (
	"context"
	"sync"
)

// SessionPool Session对象池，减少内存分配
var sessionPool = sync.Pool{
	New: func() any {
		return &Session{}
	},
}

// getSession 从池中获取Session
func getSession(ctx context.Context, store Store, data Data, maxAge ...int) *Session {
	s := sessionPool.Get().(*Session)
	s.init(ctx, store, data, maxAge...)
	return s
}

// putSession 将Session放回池中
func putSession(s *Session) {
	s.ctx = nil
	s.store = nil
	s.data = nil
	s.token = ""
	sessionPool.Put(s)
}

// NewSessionWithPool 使用对象池创建Session（可选）
func NewSessionWithPool(ctx context.Context, store Store, data Data, maxAge ...int) *Session {
	return getSession(ctx, store, data, maxAge...)
}

// ReleaseSession 释放Session到池中（可选，需要手动调用）
func ReleaseSession(s *Session) { putSession(s) }
