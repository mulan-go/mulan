package mulan_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/mulan-go/mulan/app"
)

func noop(*cobra.Command, []string) error { return nil }

func TestIndependentApps(t *testing.T) {
	t.Chdir(t.TempDir())
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("region", "process")
	t.Setenv("EAST_NAME", "eastern")
	t.Setenv("WEST_NAME", "western")
	for _, name := range []string{"east", "west"} {
		if err := os.WriteFile(name+".yaml", []byte("region: "+name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	type config struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}
	for _, name := range []string{"east", "west"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var cfg, decoded config
			a := mulan.NewWithOptions(&mulan.Meta{Name: name}, &cfg, mulan.Options{})
			a.RootCmd().SetArgs([]string{"-c", name + ".yaml"})
			if err := a.Execute(t.Context(), noop); err != nil {
				t.Fatal(err)
			}
			if err := a.UnmarshalConfig(&decoded); err != nil {
				t.Fatal(err)
			}
			if decoded != cfg || cfg.Region != name || cfg.Name != name+"ern" || a.Conf() != &cfg {
				t.Fatalf("config = %+v, decoded = %+v", cfg, decoded)
			}
		})
	}
	t.Cleanup(func() {
		if viper.GetString("region") != "process" || viper.ConfigFileUsed() != "" || viper.GetEnvPrefix() != "" {
			t.Error("isolated App changed process configuration")
		}
	})
}

func TestNewPreservesProcessLoggerAndInjection(t *testing.T) {
	t.Chdir(t.TempDir())
	viper.Reset()
	t.Cleanup(viper.Reset)
	logger := zap.NewNop()
	t.Cleanup(zap.ReplaceGlobals(logger))
	t.Setenv("APP_TEST_EXISTING", "existing")
	const envKey = "MULAN_TEST_FROM_DOTENV"
	t.Setenv(envKey, "")
	if err := os.Unsetenv(envKey); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env", []byte(envKey+"=loaded\nAPP_TEST_EXISTING=replaced\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mulan.NewWithOptions(&mulan.Meta{}, nil, mulan.Options{})
	if _, ok := os.LookupEnv(envKey); ok {
		t.Fatal("isolated App loaded .env")
	}
	var cfg struct{ Region string }
	a := mulan.New(&mulan.Meta{Name: "test"}, &cfg)
	if zap.L() != logger || os.Getenv(envKey) != "loaded" || os.Getenv("APP_TEST_EXISTING") != "existing" {
		t.Fatal("unexpected logger or .env setup")
	}
	// Vault injects after New and before Execute.
	viper.Set("region", "remote")
	a.RootCmd().SetArgs([]string{})
	if err := a.Execute(t.Context(), noop); err != nil || cfg.Region != "remote" {
		t.Fatalf("region = %q, err = %v", cfg.Region, err)
	}
}

func TestBindFlagsBeforeRegistration(t *testing.T) {
	t.Chdir(t.TempDir())
	var cfg struct{ Port, Retries int }
	source := viper.New()
	source.SetDefault("port", 10)
	a := mulan.NewWithOptions(&mulan.Meta{}, &cfg, mulan.Options{Viper: source}).BindFlags()
	flags := pflag.NewFlagSet("server", pflag.ContinueOnError)
	flags.Int("port", 20, "")
	a.AddFlagSet(flags)
	a.RootCmd().PersistentFlags().Int("retries", 3, "")
	a.RootCmd().SetArgs([]string{"--port=30"})
	if err := a.Execute(t.Context(), noop); err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 30 || cfg.Retries != 3 || source.GetInt("port") != 30 {
		t.Fatalf("config = %+v, source port = %d", cfg, source.GetInt("port"))
	}
}

func TestRootInitialization(t *testing.T) {
	a := newApp(t, &struct{}{})
	root := a.RootCmd()
	if root.Name() != "example" || root.PersistentFlags().Lookup("config") == nil || root.PersistentFlags().Lookup("debug") == nil {
		t.Fatal("root command metadata and flags must be available before Execute")
	}
	var sequence string
	root.PreRunE = func(*cobra.Command, []string) error { sequence += "pre "; return nil }
	a.SetPreInit(func(context.Context) error { sequence += "init "; return nil })
	for range 2 {
		if err := a.Execute(t.Context(), func(*cobra.Command, []string) error { sequence += "run "; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if sequence != "pre init run pre init run " {
		t.Fatalf("unexpected hook order %q", sequence)
	}
}

func TestStandaloneCommandSkipsStartup(t *testing.T) {
	a := newApp(t, nil)
	a.SetPreInit(func(context.Context) error { t.Fatal("unexpected initialization"); return nil })
	ran := false
	a.AddCommand(&cobra.Command{Use: "check", Run: func(*cobra.Command, []string) { ran = true }})
	a.RootCmd().SetArgs([]string{"check", "-c", filepath.Join(t.TempDir(), "missing.yaml")})
	if err := a.Execute(t.Context()); err != nil || !ran {
		t.Fatalf("standalone command ran = %v, err = %v", ran, err)
	}
}

func TestSubcommandUsesCurrentContext(t *testing.T) {
	type key struct{}
	a := newApp(t, nil)
	var want int
	a.AddCommand(&cobra.Command{Use: "check", RunE: func(cmd *cobra.Command, _ []string) error {
		if got := cmd.Context().Value(key{}); got != want {
			t.Errorf("subcommand context = %v, want %d", got, want)
		}
		return cmd.Context().Err()
	}})
	a.RootCmd().SetArgs([]string{"check"})
	for i := range 2 {
		want = i
		ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, i))
		err := a.Execute(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestSubcommandKeepsExplicitContext(t *testing.T) {
	a := newApp(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := &cobra.Command{Use: "check", RunE: noop}
	cmd.SetContext(ctx)
	a.AddCommand(cmd)
	a.RootCmd().SetArgs([]string{"check"})
	if err := a.Execute(t.Context()); err != nil || cmd.Context() != ctx {
		t.Fatalf("explicit context was replaced, err = %v", err)
	}
}

func TestPreInitFailureStopsRoot(t *testing.T) {
	a := newApp(t, nil)
	failure := errors.New("init failed")
	a.SetPreInit(func(context.Context) error { return failure })
	err := a.Execute(t.Context(), func(*cobra.Command, []string) error {
		t.Error("ran action after initialization failed")
		return nil
	})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestInjectedLogger(t *testing.T) {
	t.Chdir(t.TempDir())
	core, logs := observer.New(zap.DebugLevel)
	a := mulan.NewWithOptions(&mulan.Meta{Name: "demo"}, nil, mulan.Options{Logger: zap.New(core)})
	a.RootCmd().SetArgs([]string{"-d"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.AddService(testService{
		serve:    func() error { cancel(); return nil },
		shutdown: func(context.Context) error { return nil },
	})
	if err := a.Execute(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, message := range []string{"Config loaded", "Serving service", "Shutting down service"} {
		if logs.FilterMessage(message).Len() != 1 {
			t.Errorf("expected one %q entry, got %v", message, logs.All())
		}
	}
}
