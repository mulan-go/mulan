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

func TestConfigFromEnvWithoutFileOrFlags(t *testing.T) {
	var cfg struct {
		Web struct {
			Port int    `json:"port"`
			Host string `json:"host"`
		} `json:"web"`
		Interval time.Duration `json:"interval"`
	}
	cfg.Web.Host = "localhost"
	app := newApp(t, &cfg)
	t.Setenv("EXAMPLE_WEB", "svc")
	t.Setenv("EXAMPLE_WEB_PORT", "9000")
	t.Setenv("EXAMPLE_INTERVAL", "45s")
	if err := app.Execute(t.Context(), func(*cobra.Command, []string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if cfg.Web.Port != 9000 || cfg.Web.Host != "localhost" || cfg.Interval != 45*time.Second {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestConfigPrecedence(t *testing.T) {
	var cfg struct {
		Region string `json:"region"`
		Port   int    `json:"port"`
		Mode   string `json:"mode"`
	}
	app := newApp(t, &cfg)
	if err := os.WriteFile("config.yaml", []byte("region: file\nport: 1000\nmode: file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXAMPLE_REGION", "env")
	t.Setenv("EXAMPLE_PORT", "2000")
	t.Setenv("EXAMPLE_MODE", "env")
	viper.Set("region", "remote")
	app.RootCmd().Flags().String("region", "", "")
	app.RootCmd().Flags().Int("port", 0, "")
	app.BindFlags()
	app.RootCmd().SetArgs([]string{"--region=flag", "--port=3000"})
	if err := app.Execute(t.Context(), func(*cobra.Command, []string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if cfg.Region != "remote" || cfg.Port != 3000 || cfg.Mode != "env" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestConfigEnvOptionalSections(t *testing.T) {
	type nested struct {
		Debug bool `json:"debug,omitempty"`
	}
	var cfg struct {
		Web    *nested `json:"web,omitempty"`
		Worker *nested `json:"worker,omitempty"`
	}
	app := newApp(t, &cfg)
	t.Setenv("EXAMPLE_WEB", "svc")
	t.Setenv("EXAMPLE_WEB_DEBUG", "true")
	if err := app.Execute(t.Context(), func(*cobra.Command, []string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if cfg.Web == nil || !cfg.Web.Debug || cfg.Worker != nil {
		t.Fatalf("unexpected optional config: %+v", cfg)
	}
}

func TestStopReportsAllFailures(t *testing.T) {
	app := newApp(t, &struct{}{})
	a, b := errors.New("service A"), errors.New("service B")
	for _, failure := range []error{a, b} {
		app.AddService(testService{
			close:    func() error { return failure },
			shutdown: func(context.Context) error { return failure },
		})
	}
	for _, err := range []error{app.Shutdown(t.Context()), app.Close()} {
		if !errors.Is(err, a) || !errors.Is(err, b) {
			t.Errorf("missing failure: %v", err)
		}
	}
}

func TestStopPreservesSingleFailure(t *testing.T) {
	app := newApp(t, &struct{}{})
	failure := errors.New("close failed")
	app.AddService(
		testService{close: func() error { return nil }},
		testService{close: func() error { return failure }},
	)
	if err := app.Close(); err != failure {
		t.Fatalf("expected the original service error, got %v", err)
	}
}

func TestExecuteCanceledBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	app := newApp(t, &struct{}{})
	initialized := false
	app.SetPreInit(func(context.Context) error {
		initialized = true
		return nil
	})
	executed := false
	err := app.Execute(ctx, func(*cobra.Command, []string) error {
		executed = true
		return nil
	})
	if !errors.Is(err, context.Canceled) || initialized || executed {
		t.Fatalf("err=%v, initialized=%v, executed=%v", err, initialized, executed)
	}
}

func TestCanceledDuringPreInitSkipsAction(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app := newApp(t, &struct{}{})
	app.SetPreInit(func(context.Context) error {
		cancel()
		return nil
	})
	err := app.Execute(ctx, func(*cobra.Command, []string) error {
		t.Fatal("ran action after cancellation")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}
