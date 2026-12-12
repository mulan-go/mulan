package mulan_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.uber.org/zap"

	"github.com/mulan-go/mulan/app"
)

type testService struct {
	serve    func() error
	close    func() error
	shutdown func(context.Context) error
}

func (s testService) Serve() error                       { return s.serve() }
func (s testService) Close() error                       { return s.close() }
func (s testService) Shutdown(ctx context.Context) error { return s.shutdown(ctx) }

func newApp(t *testing.T, cfg any) *mulan.App {
	t.Helper()
	t.Chdir(t.TempDir())
	viper.Reset()
	t.Cleanup(viper.Reset)
	old := zap.L()
	t.Cleanup(func() { zap.ReplaceGlobals(old) })
	a := mulan.New(&mulan.Meta{Name: "example"}, cfg)
	a.RootCmd().SetArgs([]string{})
	return a
}

func TestServiceFailureClosesPeers(t *testing.T) {
	for _, mode := range []string{"Serve", "Execute"} {
		t.Run(mode, func(t *testing.T) {
			app := newApp(t, &struct{}{})
			stopped := make(chan struct{})
			failure := errors.New("listen failed")
			closeFailure := errors.New("close failed")
			app.AddService(
				testService{serve: func() error { <-stopped; return nil }, close: func() error { close(stopped); return closeFailure }},
				testService{serve: func() error { return failure }, close: func() error { return nil }},
			)
			done := make(chan error, 1)
			go func() {
				if mode == "Serve" {
					done <- app.Serve()
				} else {
					done <- app.Execute(t.Context())
				}
			}()
			select {
			case err := <-done:
				if !errors.Is(err, failure) || !errors.Is(err, closeFailure) {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("blocked on a running peer after a service failed")
			}
		})
	}
}

func TestExecuteCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app := newApp(t, &struct{}{})
	failure := errors.New("shutdown failed")
	app.AddService(testService{
		serve: func() error { cancel(); return nil },
		shutdown: func(ctx context.Context) error {
			if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
				t.Error("expected a fresh shutdown timeout")
			}
			return failure
		},
	})
	if err := app.Execute(ctx); !errors.Is(err, context.Canceled) || !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestConfigErrors(t *testing.T) {
	for _, name := range []string{"missing.yaml", "config.yaml"} {
		t.Run(name, func(t *testing.T) {
			app := newApp(t, &struct{}{})
			if name == "missing.yaml" {
				app.RootCmd().SetArgs([]string{"--config", filepath.Join(t.TempDir(), name)})
			} else if err := os.WriteFile(name, []byte("key: ["), 0600); err != nil {
				t.Fatal(err)
			}
			if err := app.Execute(t.Context(), func(*cobra.Command, []string) error { t.Fatal("ran with invalid config"); return nil }); err == nil {
				t.Fatal("expected configuration error")
			}
		})
	}
}

func TestFlagToJSONTag(t *testing.T) {
	var cfg struct {
		HeaderOnly bool `json:"header_only"`
	}
	app := newApp(t, &cfg)
	app.RootCmd().Flags().Bool("header-only", false, "")
	app.BindFlags()
	app.RootCmd().SetArgs([]string{"--header-only"})
	if err := app.Execute(t.Context(), func(*cobra.Command, []string) error { return nil }); err != nil || !cfg.HeaderOnly {
		t.Fatalf("header-only = %v, err = %v", cfg.HeaderOnly, err)
	}
}

func TestFlagOverridesUnderscoreConfig(t *testing.T) {
	var cfg struct {
		Session struct {
			HeaderOnly bool `json:"header_only"`
		} `json:"session"`
	}
	app := newApp(t, &cfg)
	if err := os.WriteFile("config.yaml", []byte("session:\n  header_only: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	app.RootCmd().Flags().Bool("session.header-only", false, "")
	app.BindFlags()
	app.RootCmd().SetArgs([]string{"--session.header-only"})
	if err := app.Execute(t.Context(), func(*cobra.Command, []string) error { return nil }); err != nil || !cfg.Session.HeaderOnly {
		t.Fatalf("header-only = %v, err = %v", cfg.Session.HeaderOnly, err)
	}
}
