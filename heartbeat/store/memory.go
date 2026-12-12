package store

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/mulan-go/mulan/heartbeat/core"
)

var _ core.Store = (*MemoryStore)(nil)

// MemoryStore 内存存储实现
type MemoryStore struct {
	clients   sync.Map // map[string]*core.ClientInfo
	cfg       *core.StoreConfig
	closed    bool
	closeMu   sync.RWMutex
	stopCh    chan struct{}
	cleanupWg sync.WaitGroup
}

// NewMemoryStore 创建内存存储
func NewMemoryStore(opts ...core.StoreOption) *MemoryStore {
	cfg := core.DefaultStoreConfig()
	core.ApplyOptions(cfg, opts...)

	s := &MemoryStore{
		cfg:    cfg,
		stopCh: make(chan struct{}),
	}

	if cfg.AutoCleanup && cfg.CleanupInterval > 0 {
		s.startCleanup()
	}

	return s
}

// startCleanup 启动自动清理协程
func (s *MemoryStore) startCleanup() {
	s.cleanupWg.Add(1)
	go func() {
		defer s.cleanupWg.Done()
		ticker := time.NewTicker(s.cfg.CleanupInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				_, _ = s.Cleanup(context.Background(), s.cfg.DefaultTimeout)
			case <-s.stopCh:
				return
			}
		}
	}()
}

// Register 注册客户端
func (s *MemoryStore) Register(ctx context.Context, client *core.ClientInfo) error {
	if s.isClosed() {
		return core.ErrStoreClosed
	}

	now := time.Now()
	client.RegisteredAt = now
	client.LastHeartbeat = now
	client.Status = core.StatusOnline

	s.clients.Store(client.ID, cloneClient(client))
	return nil
}

// Unregister 注销客户端
func (s *MemoryStore) Unregister(ctx context.Context, clientID string) error {
	if s.isClosed() {
		return core.ErrStoreClosed
	}

	if _, ok := s.clients.LoadAndDelete(clientID); !ok {
		return core.ErrClientNotFound
	}

	return nil
}

func cloneClient(c *core.ClientInfo) *core.ClientInfo {
	out := *c
	out.Metadata = maps.Clone(c.Metadata)
	return &out
}

// Heartbeat 发布新的快照，避免并发读写已返回的客户端数据。
func (s *MemoryStore) Heartbeat(ctx context.Context, clientID string, metadata map[string]string) error {
	if s.isClosed() {
		return core.ErrStoreClosed
	}
	for {
		current, ok := s.clients.Load(clientID)
		if !ok {
			return core.ErrClientNotFound
		}
		// Published snapshots are immutable. Copy the map only when updating it.
		next := *current.(*core.ClientInfo)
		next.LastHeartbeat = time.Now()
		next.Status = core.StatusOnline
		if len(metadata) > 0 {
			if next.Metadata == nil {
				next.Metadata = make(map[string]string, len(metadata))
			} else {
				next.Metadata = maps.Clone(next.Metadata)
			}
			maps.Copy(next.Metadata, metadata)
		}
		if s.clients.CompareAndSwap(clientID, current, &next) {
			return nil
		}
	}
}

// Get 获取单个客户端信息
func (s *MemoryStore) Get(ctx context.Context, clientID string) (*core.ClientInfo, error) {
	if s.isClosed() {
		return nil, core.ErrStoreClosed
	}

	val, ok := s.clients.Load(clientID)
	if !ok {
		return nil, core.ErrClientNotFound
	}

	return cloneClient(val.(*core.ClientInfo)), nil
}

// List 获取所有客户端列表
func (s *MemoryStore) List(ctx context.Context) ([]*core.ClientInfo, error) {
	if s.isClosed() {
		return nil, core.ErrStoreClosed
	}

	var clients []*core.ClientInfo
	s.clients.Range(func(_, value interface{}) bool {
		clients = append(clients, cloneClient(value.(*core.ClientInfo)))
		return true
	})

	return clients, nil
}

// ListOnline 获取在线客户端列表
func (s *MemoryStore) ListOnline(ctx context.Context) ([]*core.ClientInfo, error) {
	if s.isClosed() {
		return nil, core.ErrStoreClosed
	}

	var clients []*core.ClientInfo
	now := time.Now()

	s.clients.Range(func(_, value interface{}) bool {
		client := value.(*core.ClientInfo)
		if now.Sub(client.LastHeartbeat) <= s.cfg.DefaultTimeout {
			clients = append(clients, cloneClient(client))
		}
		return true
	})

	return clients, nil
}

// Count 获取客户端总数
func (s *MemoryStore) Count(ctx context.Context) (int, error) {
	if s.isClosed() {
		return 0, core.ErrStoreClosed
	}

	count := 0
	s.clients.Range(func(_, _ interface{}) bool {
		count++
		return true
	})

	return count, nil
}

// CountOnline 获取在线客户端数
func (s *MemoryStore) CountOnline(ctx context.Context) (int, error) {
	if s.isClosed() {
		return 0, core.ErrStoreClosed
	}

	count := 0
	now := time.Now()

	s.clients.Range(func(_, value interface{}) bool {
		client := value.(*core.ClientInfo)
		if now.Sub(client.LastHeartbeat) <= s.cfg.DefaultTimeout {
			count++
		}
		return true
	})

	return count, nil
}

// Cleanup 清理超时客户端
func (s *MemoryStore) Cleanup(ctx context.Context, timeout time.Duration) (int, error) {
	if s.isClosed() {
		return 0, core.ErrStoreClosed
	}

	cleaned := 0
	now := time.Now()
	s.clients.Range(func(key, value any) bool {
		if now.Sub(value.(*core.ClientInfo).LastHeartbeat) > timeout && s.clients.CompareAndDelete(key, value) {
			cleaned++
		}
		return true
	})
	return cleaned, nil
}

// Close 关闭存储
func (s *MemoryStore) Close() error {
	s.closeMu.Lock()
	if s.closed {
		s.closeMu.Unlock()
		return nil
	}
	s.closed = true
	s.closeMu.Unlock()

	close(s.stopCh)
	s.cleanupWg.Wait()

	return nil
}

// isClosed 检查是否已关闭
func (s *MemoryStore) isClosed() bool {
	s.closeMu.RLock()
	defer s.closeMu.RUnlock()
	return s.closed
}
