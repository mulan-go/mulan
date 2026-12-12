package session

import (
	"container/heap"
	"context"
	"errors"
	"sync"
	"time"
)

var (
	// ErrTokenNotFound token不存在
	ErrTokenNotFound = errors.New("token not found")
	// ErrTokenExpired token已过期
	ErrTokenExpired = errors.New("token expired")
)

var _ Store = (*MemStore)(nil)

type memData struct {
	data   Data
	expire time.Time
	token  string
	index  int
}

// 每个有期限的会话只保留一条记录。续期和清除时同步更新，避免堆积旧的过期时间。
type expirations []*memData

func (h expirations) Len() int           { return len(h) }
func (h expirations) Less(i, j int) bool { return h[i].expire.Before(h[j].expire) }
func (h expirations) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}
func (h *expirations) Push(v any) {
	entry := v.(*memData)
	entry.index = len(*h)
	*h = append(*h, entry)
}
func (h *expirations) Pop() any {
	last := len(*h) - 1
	entry := (*h)[last]
	(*h)[last] = nil
	*h = (*h)[:last]
	entry.index = -1
	return entry
}

type MemStore struct {
	data        map[string]*memData
	expirations expirations
	maxAge      int
	mu          sync.RWMutex
}

func NewMemStore(maxAge ...int) *MemStore {
	s := &MemStore{
		maxAge: DefaultMaxAge,
		data:   make(map[string]*memData),
	}
	if len(maxAge) > 0 {
		s.maxAge = maxAge[0]
	}
	return s
}

func (s *MemStore) Clear(ctx context.Context, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.data[token]; entry != nil {
		s.remove(entry)
	}
	return nil
}

func (s *MemStore) remove(entry *memData) {
	if entry.index >= 0 {
		heap.Remove(&s.expirations, entry.index)
	}
	delete(s.data, entry.token)
}

func (s *MemStore) Get(ctx context.Context, token string) (Data, error) {
	s.mu.RLock()
	entry := s.data[token]
	if entry == nil {
		s.mu.RUnlock()
		return nil, ErrTokenNotFound
	}
	data, expire := entry.data, entry.expire
	s.mu.RUnlock()

	if !expire.IsZero() && !time.Now().Before(expire) {
		s.mu.Lock()
		if s.data[token] == entry && entry.expire == expire {
			s.remove(entry)
		}
		s.mu.Unlock()
		return nil, ErrTokenExpired
	}

	return copyData(data), nil
}

func (s *MemStore) Save(ctx context.Context, v Data, lifetime ...time.Duration) error {
	return s.save(dataForSave(v), lifetime...)
}

func (s *MemStore) save(data Data, lifetime ...time.Duration) error {
	token := data.Token()
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	// 每次写入限制清理量，避免大量会话同时到期长时间占用写锁。
	for i := 0; i < 16 && len(s.expirations) > 0 && !now.Before(s.expirations[0].expire); i++ {
		s.remove(s.expirations[0])
	}
	entry := s.data[token]
	if entry == nil {
		entry = &memData{token: token, index: -1}
		s.data[token] = entry
	}
	entry.data = data
	entry.expire = s.calculateExpireTime(now, lifetime...)
	switch {
	case entry.expire.IsZero():
		if entry.index >= 0 {
			heap.Remove(&s.expirations, entry.index)
		}
	case entry.index >= 0:
		heap.Fix(&s.expirations, entry.index)
	default:
		heap.Push(&s.expirations, entry)
	}
	return nil
}

func (s *MemStore) calculateExpireTime(now time.Time, lifetime ...time.Duration) time.Time {
	if len(lifetime) > 0 && lifetime[0] > 0 {
		return now.Add(lifetime[0])
	}
	if s.maxAge > 0 {
		return now.Add(time.Duration(s.maxAge) * time.Second)
	}
	return time.Time{} // 永不过期
}
