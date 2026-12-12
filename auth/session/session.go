package session

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"
)

const (
	// DefaultMaxAge 默认过期时间: 7天
	DefaultMaxAge = 7 * 24 * 60 * 60
	// DefaultKeyPrefix 默认key前缀
	DefaultKeyPrefix = "ginx:auth:token:"
)

type Session struct {
	store    Store
	ctx      context.Context
	data     Data
	token    string
	maxAge   int
	secure   bool
	httpOnly bool
	mu       sync.RWMutex
	IsNil    bool
}

func (s *Session) Token() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.token
}

func (s *Session) SetMaxAge(v int) {
	s.mu.Lock()
	s.maxAge = v
	s.mu.Unlock()
}

func (s *Session) SetSecure(v bool) {
	s.mu.Lock()
	s.secure = v
	s.mu.Unlock()
}

func (s *Session) SetHttpOnly(v bool) {
	s.mu.Lock()
	s.httpOnly = v
	s.mu.Unlock()
}

func (s *Session) ID() uint64      { return s.Data().ID() }
func (s *Session) Account() string { return s.Data().Account() }
func (s *Session) State() uint16   { return s.Data().State() }
func (s *Session) Roles() []string { return s.Data().Roles() }
func (s *Session) HasRole(role string) bool {
	if d, ok := s.data.(*DefaultData); ok {
		d.mu.RLock()
		defer d.mu.RUnlock()
		return slices.Contains(d.Roles_, role)
	}
	return slices.Contains(s.Roles(), role)
}

// Data 返回构造时加载的会话，Session 释放前不会替换该对象。
func (s *Session) Data() Data { return s.data }

// Clear 清空session并生成新token
func (s *Session) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 删除旧token
	if s.token != "" {
		if err := s.store.Clear(s.ctx, s.token); err != nil {
			return err
		}
	}

	// 仅在后续 Save 成功时发布新会话。
	s.data.Clear()
	s.token = issueToken(s.data)
	s.IsNil = true
	return nil
}

// Delete 删除指定key
func (s *Session) Delete(key string) error {
	data := s.Data()
	data.Delete(key)
	return s.Save()
}

func (s *Session) Get(key string) any            { return s.Data().Get(key) }
func (s *Session) Set(key string, val any)       { s.Data().Set(key, val) }
func (s *Session) SetID(val uint64)              { s.Data().SetID(val) }
func (s *Session) SetAccount(val string)         { s.Data().SetAccount(val) }
func (s *Session) SetState(val uint16)           { s.Data().SetState(val) }
func (s *Session) SetRoles(roles []string)       { s.Data().SetRoles(roles) }
func (s *Session) SetValues(key string, val any) { s.Data().SetValues(key, val) }

// Save 保存session数据
func (s *Session) Save(lifetime ...time.Duration) error {
	data := s.Data()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" {
		s.token = issueToken(data)
	}
	if err := s.store.Save(s.ctx, data, lifetime...); err != nil {
		return err
	}
	s.IsNil = false
	return nil
}

func (s *Session) MarshalJSON() ([]byte, error) {
	return json.Marshal(copyData(s.data))
}

func (s *Session) UnmarshalJSON(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if d, ok := s.data.(*DefaultData); ok {
		// 先解码到独立副本，避免失败时写入部分字段，或与并发读取竞争。
		d.mu.Lock()
		defer d.mu.Unlock()
		next := d.snapshotLocked()
		if err := json.Unmarshal(data, next); err != nil {
			return err
		}
		d.ID_, d.Account_, d.State_ = next.ID_, next.Account_, next.State_
		d.Token_, d.Roles_, d.Items_ = next.Token_, next.Roles_, next.Items_
		s.token = next.Token_
		return nil
	}
	if err := json.Unmarshal(data, s.data); err != nil {
		return err
	}
	s.token = s.data.Token()
	return nil
}

func NewSession(ctx context.Context, store Store, data Data, maxAge ...int) *Session {
	s := &Session{}
	s.init(ctx, store, data, maxAge...)
	return s
}

func (s *Session) init(ctx context.Context, store Store, data Data, maxAge ...int) {
	s.ctx, s.store, s.data = ctx, store, data
	s.token = data.Token()
	s.IsNil = true
	s.secure, s.httpOnly = false, true
	s.maxAge = DefaultMaxAge
	if len(maxAge) > 0 {
		s.maxAge = maxAge[0]
	}
	if s.token != "" {
		if loaded, err := store.Get(ctx, s.token); err == nil && loaded != nil {
			s.data = loaded
			s.IsNil = false
		}
	}
}
