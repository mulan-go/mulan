package store

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mulan-go/mulan/heartbeat/core"
)

var _ core.Store = (*RedisStore)(nil)

// RedisStore Redis 存储实现
type RedisStore struct {
	client    *redis.Client
	cfg       *core.StoreConfig
	closed    bool
	closeMu   sync.RWMutex
	stopCh    chan struct{}
	cleanupWg sync.WaitGroup
}

// NewRedisStore 创建 Redis 存储
func NewRedisStore(client *redis.Client, opts ...core.StoreOption) *RedisStore {
	cfg := core.DefaultStoreConfig()
	core.ApplyOptions(cfg, opts...)

	s := &RedisStore{
		client: client,
		cfg:    cfg,
		stopCh: make(chan struct{}),
	}

	if cfg.AutoCleanup && cfg.CleanupInterval > 0 {
		s.startCleanup()
	}

	return s
}

// key 生成完整的 Redis key
func (s *RedisStore) key(clientID string) string {
	// Escape the index name and its escaped forms without changing ordinary keys.
	if strings.TrimLeft(clientID, "~") == "index" {
		clientID = "~" + clientID
	}
	return s.cfg.KeyPrefix + clientID
}

// indexKey 返回索引 key（存储所有客户端 ID 的集合）
func (s *RedisStore) indexKey() string {
	return s.cfg.KeyPrefix + "index"
}

// startCleanup 启动自动清理协程
func (s *RedisStore) startCleanup() {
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
func (s *RedisStore) Register(ctx context.Context, client *core.ClientInfo) error {
	if s.isClosed() {
		return core.ErrStoreClosed
	}

	now := time.Now()
	client.RegisteredAt = now
	client.LastHeartbeat = now
	client.Status = core.StatusOnline

	data, err := json.Marshal(client)
	if err != nil {
		return err
	}

	pipe := s.client.TxPipeline()
	pipe.Set(ctx, s.key(client.ID), data, 0)
	pipe.SAdd(ctx, s.indexKey(), client.ID)
	_, err = pipe.Exec(ctx)

	return err
}

// Unregister 注销客户端
func (s *RedisStore) Unregister(ctx context.Context, clientID string) error {
	if s.isClosed() {
		return core.ErrStoreClosed
	}

	pipe := s.client.TxPipeline()
	deleted := pipe.Del(ctx, s.key(clientID))
	pipe.SRem(ctx, s.indexKey(), clientID)
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}
	if deleted.Val() == 0 {
		return core.ErrClientNotFound
	}
	return nil
}

// Heartbeat 更新心跳
func (s *RedisStore) Heartbeat(ctx context.Context, clientID string, metadata map[string]string) error {
	if s.isClosed() {
		return core.ErrStoreClosed
	}
	key := s.key(clientID)
	// On contention reread the latest metadata. Never recreate a removed client.
	for range 8 {
		err := s.client.Watch(ctx, func(tx *redis.Tx) error {
			data, err := tx.Get(ctx, key).Bytes()
			if err == redis.Nil {
				return core.ErrClientNotFound
			}
			if err != nil {
				return err
			}
			var client core.ClientInfo
			if err := json.Unmarshal(data, &client); err != nil {
				return err
			}
			client.LastHeartbeat = time.Now()
			client.Status = core.StatusOnline
			if client.Metadata == nil && metadata != nil {
				client.Metadata = make(map[string]string)
			}
			maps.Copy(client.Metadata, metadata)
			updated, err := json.Marshal(&client)
			if err != nil {
				return err
			}
			_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
				p.Set(ctx, key, updated, 0)
				return nil
			})
			return err
		}, key)
		if err != redis.TxFailedErr {
			return err
		}
	}
	return redis.TxFailedErr
}

// Get 获取单个客户端信息
func (s *RedisStore) Get(ctx context.Context, clientID string) (*core.ClientInfo, error) {
	if s.isClosed() {
		return nil, core.ErrStoreClosed
	}

	data, err := s.client.Get(ctx, s.key(clientID)).Bytes()
	if err != nil {
		if err == redis.Nil {
			return nil, core.ErrClientNotFound
		}
		return nil, err
	}

	var client core.ClientInfo
	if err := json.Unmarshal(data, &client); err != nil {
		return nil, err
	}

	return &client, nil
}

func (s *RedisStore) records(ctx context.Context) ([]any, error) {
	if s.isClosed() {
		return nil, core.ErrStoreClosed
	}

	ids, err := s.client.SMembers(ctx, s.indexKey()).Result()
	if err != nil {
		return nil, err
	}

	if len(ids) == 0 {
		return nil, nil
	}

	for i, id := range ids {
		ids[i] = s.key(id)
	}
	return s.client.MGet(ctx, ids...).Result()
}

// List 获取所有客户端列表
func (s *RedisStore) List(ctx context.Context) ([]*core.ClientInfo, error) {
	values, err := s.records(ctx)
	if err != nil {
		return nil, err
	}

	clients := make([]*core.ClientInfo, 0, len(values))
	for _, v := range values {
		if v == nil {
			continue
		}
		var client core.ClientInfo
		if err := json.Unmarshal([]byte(v.(string)), &client); err != nil {
			continue
		}
		clients = append(clients, &client)
	}

	return clients, nil
}

// ListOnline 获取在线客户端列表
func (s *RedisStore) ListOnline(ctx context.Context) ([]*core.ClientInfo, error) {
	clients, err := s.List(ctx)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	online := clients[:0]
	for _, client := range clients {
		if now.Sub(client.LastHeartbeat) <= s.cfg.DefaultTimeout {
			online = append(online, client)
		}
	}
	clear(clients[len(online):])

	return online, nil
}

// Count 获取客户端总数
func (s *RedisStore) Count(ctx context.Context) (int, error) {
	if s.isClosed() {
		return 0, core.ErrStoreClosed
	}

	count, err := s.client.SCard(ctx, s.indexKey()).Result()
	if err != nil {
		return 0, err
	}

	return int(count), nil
}

// CountOnline 获取在线客户端数
func (s *RedisStore) CountOnline(ctx context.Context) (int, error) {
	values, err := s.records(ctx)
	if err != nil {
		return 0, err
	}

	// HTTP heartbeats include this count. Avoid rebuilding every client's
	// metadata and allocating a list of client objects just to check expiry.
	now := time.Now()
	count := 0
	for _, v := range values {
		if v == nil {
			continue
		}
		var record struct {
			LastHeartbeat time.Time `json:"last_heartbeat"`
		}
		if err := json.Unmarshal([]byte(v.(string)), &record); err != nil {
			continue
		}
		if now.Sub(record.LastHeartbeat) <= s.cfg.DefaultTimeout {
			count++
		}
	}
	return count, nil
}

// Cleanup 清理超时客户端
func (s *RedisStore) Cleanup(ctx context.Context, timeout time.Duration) (int, error) {
	if s.isClosed() {
		return 0, core.ErrStoreClosed
	}

	clients, err := s.List(ctx)
	if err != nil {
		return 0, err
	}

	cleaned := 0
	for _, client := range clients {
		if !client.IsExpired(timeout) {
			continue
		}
		key := s.key(client.ID)
		err := s.client.Watch(ctx, func(tx *redis.Tx) error {
			data, err := tx.Get(ctx, key).Bytes()
			if err != nil {
				return err
			}
			var current core.ClientInfo
			if err := json.Unmarshal(data, &current); err != nil {
				return err
			}
			if !current.IsExpired(timeout) {
				return redis.TxFailedErr
			}
			_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
				p.Del(ctx, key)
				p.SRem(ctx, s.indexKey(), client.ID)
				return nil
			})
			return err
		}, key)
		if err == redis.TxFailedErr || err == redis.Nil {
			continue
		}
		if err != nil {
			return cleaned, err
		}
		cleaned++
	}

	return cleaned, nil
}

// Close 关闭存储
func (s *RedisStore) Close() error {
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
func (s *RedisStore) isClosed() bool {
	s.closeMu.RLock()
	defer s.closeMu.RUnlock()
	return s.closed
}
