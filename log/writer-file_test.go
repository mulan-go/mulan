package log

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestFileWriterCloseIsFinal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	writer, closer, err := newFileWriter(&FileOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	if _, err := writer.Write([]byte("before")); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := closer.Close(); err != nil {
				t.Error(err)
			}
			if _, err := writer.Write([]byte("after")); !errors.Is(err, io.ErrClosedPipe) {
				t.Errorf("write after close returned %v", err)
			}
		})
	}
	wg.Wait()
	if got, err := os.ReadFile(path); err != nil || string(got) != "before" {
		t.Fatalf("unexpected file after close: %q, %v", got, err)
	}
}
