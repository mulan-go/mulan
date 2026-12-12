package mulan

import (
	"context"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

type signalService struct {
	signals chan os.Signal
	sig     os.Signal
}

func (s signalService) Serve() error {
	s.signals <- s.sig
	return nil
}

var (
	errClosed   = errors.New("close")
	errShutdown = errors.New("shutdown")
)

func (s signalService) Close() error { return errClosed }
func (s signalService) Shutdown(ctx context.Context) error {
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("missing shutdown deadline")
	}
	return errShutdown
}

func TestServiceSignals(t *testing.T) {
	for _, tc := range []struct {
		sig  os.Signal
		want error
	}{{os.Interrupt, errClosed}, {syscall.SIGTERM, errShutdown}} {
		t.Run(tc.sig.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			signals := make(chan os.Signal, 1)
			a := NewWithOptions(nil, nil, Options{})
			a.AddService(signalService{signals: signals, sig: tc.sig})
			if err := a.lifecycle.serve(ctx, signals, nil); err != tc.want {
				t.Fatalf("signal %s returned %v, want %v", tc.sig, err, tc.want)
			}
		})
	}
}
