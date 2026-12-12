package mulan_test

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/mulan-go/mulan/app"
)

func TestSetVersionCmd(t *testing.T) {
	app := mulan.New(&mulan.Meta{Name: "test"}, &struct{}{})
	called := false
	cmd := &cobra.Command{
		Use: "version",
		Run: func(_ *cobra.Command, _ []string) {
			called = true
		},
	}

	app.SetVersionCmd(cmd)
	app.RootCmd().SetArgs([]string{"version"})
	if err := app.RootCmd().Execute(); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("custom version command was not executed")
	}
}

func TestVersionOutput(t *testing.T) {
	meta := &mulan.Meta{
		Name: "test", CNName: "测试", Version: "1.0.0",
		ID: "test.id", Commit: "dev", BuildAt: "today", Description: "sample",
	}
	a := mulan.NewWithOptions(meta, nil, mulan.Options{})
	var out bytes.Buffer
	a.RootCmd().SetOut(&out)
	a.RootCmd().SetArgs([]string{"v", "-c", "missing.yaml"})
	if err := a.Execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "test\n测试\ntest.id\n1.0.0\ndev\ntoday\nsample\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRestoreVersionCommand(t *testing.T) {
	meta := &mulan.Meta{Name: "test", Version: "1.0.0"}
	before := *meta
	a := mulan.NewWithOptions(meta, nil, mulan.Options{})
	a.SetVersionCmd(&cobra.Command{Use: "custom"}).SetVersionCmd(nil)
	var out bytes.Buffer
	a.RootCmd().SetOut(&out)
	a.RootCmd().SetArgs([]string{"version"})
	if err := a.Execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "test\n1.0.0\n") || *meta != before {
		t.Fatalf("version = %q, meta = %+v", out.String(), meta)
	}
}

func TestVersionWriteFailure(t *testing.T) {
	a := mulan.NewWithOptions(&mulan.Meta{Name: "test"}, nil, mulan.Options{})
	r, w := io.Pipe()
	r.Close()
	defer w.Close()
	a.RootCmd().SetOut(w)
	a.RootCmd().SetArgs([]string{"version"})
	if err := a.Execute(t.Context()); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write error = %v", err)
	}
}

func TestReservedVersionNames(t *testing.T) {
	a := newApp(t, nil).SetLogger(nil)
	a.AddCommand(
		&cobra.Command{Use: "version [arg]"},
		&cobra.Command{Use: "v"},
		&cobra.Command{Use: "other", Aliases: []string{"version"}},
		&cobra.Command{Use: "other2", Aliases: []string{"v"}},
	)
	if cmds := a.RootCmd().Commands(); len(cmds) != 1 || cmds[0].Name() != "version" {
		t.Fatalf("unexpected registered commands %v", cmds)
	}
}
