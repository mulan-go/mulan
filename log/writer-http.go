package log

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"go.uber.org/zap/zapcore"
)

type logEntry struct {
	data  []byte
	flush chan error
}

var errBufferFull = errors.New("log buffer full, dropping log")

// HTTPWriter 异步批量发送日志到 HTTP 端点
type HTTPWriter struct {
	ctx        context.Context
	cancel     context.CancelFunc
	client     *http.Client
	url        string
	batchSize  int
	maxRetries int
	buffer     chan logEntry
	mu         sync.RWMutex
	closed     bool
	done       chan struct{}
	closeErr   error
}

func (w *HTTPWriter) Write(p []byte) (int, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	// The send expression clones p even when select takes its default case.
	// Avoid that copy under sustained backpressure. Concurrent writers can
	// still fill the last slot, so the send itself must stay non-blocking.
	if len(w.buffer) == cap(w.buffer) {
		return 0, errBufferFull
	}
	select {
	case w.buffer <- logEntry{data: bytes.Clone(p)}:
		return len(p), nil
	default:
		return 0, errBufferFull
	}
}

// Sync waits until the worker has processed all preceding entries.
func (w *HTTPWriter) Sync() error {
	w.mu.RLock()
	if w.closed {
		w.mu.RUnlock()
		<-w.done
		return w.closeErr
	}
	flush := make(chan error, 1)
	select {
	case w.buffer <- logEntry{flush: flush}:
		w.mu.RUnlock()
		return <-flush
	case <-w.ctx.Done():
		w.mu.RUnlock()
		return w.ctx.Err()
	}
}

// Close stops accepting writes and gives queued batches one timeout to drain.
func (w *HTTPWriter) Close() error {
	timer := time.AfterFunc(w.client.Timeout, w.cancel)
	defer timer.Stop()
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.buffer)
	}
	w.mu.Unlock()
	<-w.done
	return w.closeErr
}

func (w *HTTPWriter) worker() {
	defer close(w.done)
	defer w.cancel()
	defer w.client.CloseIdleConnections()
	batch := make([][]byte, 0, min(w.batchSize, cap(w.buffer)))
	var firstErr error
	flush := func() {
		if err := w.sendBatch(batch); err != nil && firstErr == nil {
			firstErr = err
		}
		clear(batch)
		batch = batch[:0]
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case e, ok := <-w.buffer:
			if !ok {
				flush()
				w.closeErr = firstErr
				return
			}
			if e.flush != nil {
				flush()
				e.flush <- firstErr
				firstErr = nil
				continue
			}
			batch = append(batch, e.data)
			if len(batch) >= w.batchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// sendBatch 批量发送日志
func (w *HTTPWriter) sendBatch(batch [][]byte) error {
	if len(batch) == 0 {
		return nil
	}
	if err := w.ctx.Err(); err != nil {
		return err
	}
	size := len(batch) + 1 // commas and brackets
	for _, data := range batch {
		size += len(data)
	}
	buf := make([]byte, 0, size)
	buf = append(buf, '[')
	for i, data := range batch {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, bytes.TrimSpace(data)...)
	}
	buf = append(buf, ']')
	for attempt := 0; ; attempt++ {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		err := w.post(buf)
		if err == nil {
			return nil
		}
		if attempt >= w.maxRetries {
			return fmt.Errorf("failed to send logs after %d retries: %w", attempt, err)
		}
		select {
		case <-w.ctx.Done():
			return w.ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Second):
		}
	}
}

// post 发送 HTTP 请求
func (w *HTTPWriter) post(data []byte) error {
	req, err := http.NewRequestWithContext(w.ctx, http.MethodPost, w.url, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("send request failed: %w", err)
	}
	defer resp.Body.Close()
	// 读取并丢弃响应体
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP error: %d", resp.StatusCode)
	}
	return nil
}

// newHTTPWriter 创建 HTTP writer
func newHTTPWriter(opts *HTTPOptions) (zapcore.WriteSyncer, io.Closer, error) {
	if opts.URL == "" {
		return nil, nil, fmt.Errorf("HTTP URL is empty")
	}
	tr := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		MaxConnsPerHost:     100,
		IdleConnTimeout:     90 * time.Second,
	}
	if opts.CAFile != "" {
		cert, err := os.ReadFile(opts.CAFile)
		if err != nil {
			return nil, nil, fmt.Errorf("read CA file: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, nil, fmt.Errorf("load system certificates: %w", err)
		}
		if !roots.AppendCertsFromPEM(cert) {
			return nil, nil, fmt.Errorf("no certificates in CA file")
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: roots}
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   opts.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// A 301/302/303 can turn a POST into a bodyless GET. Treat the
			// original response as a failure rather than losing the batch.
			if req.Method != http.MethodPost || len(via) >= 10 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	writer := &HTTPWriter{
		url:        opts.URL,
		client:     client,
		buffer:     make(chan logEntry, opts.BufferSize),
		done:       make(chan struct{}),
		batchSize:  opts.BatchSize,
		maxRetries: opts.MaxRetries,
		ctx:        ctx,
		cancel:     cancel,
	}
	// 启动后台工作协程
	go writer.worker()
	return writer, writer, nil
}
