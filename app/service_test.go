package mulan_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mulan-go/mulan/app"
)

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for service")
		var zero T
		return zero
	}
}

func TestExternalStopEndsExecute(t *testing.T) {
	for _, method := range []string{"Close", "Shutdown"} {
		t.Run(method, func(t *testing.T) {
			a := newApp(t, nil)
			started := make(chan struct{})
			failure := errors.New("failed to stop")
			var calls atomic.Int32
			stop := func(got string) error {
				if got != method {
					t.Errorf("called %s instead of %s", got, method)
				}
				calls.Add(1)
				return failure
			}
			a.AddService(testService{
				serve:    func() error { close(started); return nil },
				close:    func() error { return stop("Close") },
				shutdown: func(context.Context) error { return stop("Shutdown") },
			})
			done := make(chan error, 1)
			go func() { done <- a.Execute(t.Context()) }()
			await(t, started)
			if err := a.Execute(t.Context(), noop); !errors.Is(err, mulan.ErrAlreadyRunning) {
				t.Fatalf("overlapping Execute returned %v", err)
			}
			var err error
			if method == "Shutdown" {
				err = a.Shutdown(t.Context())
			} else {
				err = a.Close()
			}
			if got := await(t, done); got != failure || err != failure || calls.Load() != 1 {
				t.Fatalf("Execute = %v, stop = %v, calls = %d", got, err, calls.Load())
			}
		})
	}
}

func TestServeContextCancellation(t *testing.T) {
	type key struct{}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, "request"))
	defer cancel()
	a := mulan.NewWithOptions(nil, nil, mulan.Options{ShutdownTimeout: time.Second})
	failure := errors.New("shutdown failed")
	a.AddService(testService{
		serve: func() error { cancel(); return nil },
		shutdown: func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if !ok || ctx.Err() != nil || time.Until(deadline) > time.Second || ctx.Value(key{}) != "request" {
				t.Error("shutdown did not preserve context values with a new deadline")
			}
			return failure
		},
	})
	if err := a.ServeContext(ctx); !errors.Is(err, context.Canceled) || !errors.Is(err, failure) {
		t.Fatalf("ServeContext returned %v", err)
	}
}

func TestServeContextAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a := mulan.NewWithOptions(nil, nil, mulan.Options{})
	a.AddService(testService{serve: func() error { t.Error("started a service"); return nil }})
	if err := a.ServeContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCloseInterruptsPendingShutdown(t *testing.T) {
	a := mulan.NewWithOptions(nil, nil, mulan.Options{})
	started, stopping, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	failure := errors.New("interrupted shutdown")
	a.AddService(testService{
		serve: func() error {
			close(started)
			<-stopping
			return nil
		},
		shutdown: func(context.Context) error {
			close(stopping)
			<-closed
			return failure
		},
		close: func() error { close(closed); return nil },
	})
	runDone, shutdownDone, closeDone := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	go func() { runDone <- a.Serve() }()
	await(t, started)
	if err := a.Serve(); !errors.Is(err, mulan.ErrAlreadyRunning) {
		t.Fatalf("overlapping Serve returned %v", err)
	}
	go func() { shutdownDone <- a.Shutdown(t.Context()) }()
	await(t, stopping)
	go func() { closeDone <- a.Close() }()
	if err := await(t, closeDone); err != nil {
		t.Fatal(err)
	}
	if got, err := await(t, runDone), await(t, shutdownDone); got != failure || err != failure {
		t.Fatalf("Serve = %v, Shutdown = %v", got, err)
	}
}

func TestServeWaitsForAllServices(t *testing.T) {
	a := mulan.NewWithOptions(nil, nil, mulan.Options{})
	if err := a.Serve(); err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	for range 4 {
		a.AddService(testService{serve: func() error { count.Add(1); return nil }})
	}
	if err := a.Serve(); err != nil || count.Load() != 4 {
		t.Fatalf("Serve = %v, calls = %d", err, count.Load())
	}
}

func TestFailureDuringShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := mulan.NewWithOptions(nil, nil, mulan.Options{})
		stopping, release := make(chan struct{}), make(chan struct{})
		failure, cleanup := errors.New("serve failed"), errors.New("shutdown failed")
		a.AddService(testService{
			serve: func() error { <-stopping; return failure },
			close: func() error { t.Error("unexpected forced close"); return nil },
			shutdown: func(context.Context) error {
				close(stopping)
				<-release
				return cleanup
			},
		})
		runDone, shutdownDone := make(chan error, 1), make(chan error, 1)
		go func() { runDone <- a.ServeContext(t.Context()) }()
		synctest.Wait()
		go func() { shutdownDone <- a.Shutdown(t.Context()) }()
		synctest.Wait()
		select {
		case err := <-runDone:
			t.Errorf("runner returned before cleanup finished: %v", err)
			close(release)
			return
		default:
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := a.Shutdown(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("second Shutdown did not respect cancellation: %v", err)
		}
		close(release)
		if err := <-shutdownDone; err != cleanup {
			t.Errorf("Shutdown error = %v", err)
		}
		if err := <-runDone; !errors.Is(err, failure) || !errors.Is(err, cleanup) {
			t.Errorf("missing failure during shutdown: %v", err)
		}
	})
}
