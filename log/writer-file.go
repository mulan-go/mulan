package log

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

// fileWriterCloser 文件写入器的包装，支持滚动和关闭
type fileWriterCloser struct {
	mu       sync.Mutex
	writer   io.WriteCloser
	closeErr error
}

func (f *fileWriterCloser) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writer == nil {
		return 0, io.ErrClosedPipe
	}
	return f.writer.Write(p)
}

func (f *fileWriterCloser) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writer != nil {
		// lumberjack reopens the file on Write after Close. Detach the
		// writer so a retained logger cannot reopen the descriptor.
		f.closeErr = f.writer.Close()
		f.writer = nil
	}
	return f.closeErr
}

// newFileWriter 创建带滚动功能的文件写入器
func newFileWriter(opts *FileOptions) (zapcore.WriteSyncer, io.Closer, error) {
	if opts.Path == "" {
		return nil, nil, fmt.Errorf("file path is empty")
	}
	// 确保目录存在
	dir := filepath.Dir(opts.Path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, nil, fmt.Errorf("failed to create log directory: %w", err)
	}
	// 使用 lumberjack 实现日志滚动
	logger := &lumberjack.Logger{
		Filename:   opts.Path,
		MaxSize:    opts.MaxSize,            // MB
		MaxBackups: opts.MaxBackups,         // 保留的旧文件数量
		MaxAge:     opts.MaxAge,             // 天
		Compress:   opts.Compress == "gzip", // 是否压缩
		LocalTime:  true,                    // 使用本地时间
	}
	wrapper := &fileWriterCloser{writer: logger}
	return zapcore.AddSync(wrapper), wrapper, nil
}
