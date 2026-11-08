package dbx

import (
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gLogger "gorm.io/gorm/logger"
	zapgorm2 "moul.io/zapgorm2"
)

// retryableDialector fails Initialize the first failRemaining times, then
// delegates to the wrapped dialector.
type retryableDialector struct {
	gorm.Dialector
	failRemaining int
	calls         int
}

func (d *retryableDialector) Initialize(db *gorm.DB) error {
	d.calls++
	if d.failRemaining > 0 {
		d.failRemaining--
		return errors.New("transient connect error")
	}
	return d.Dialector.Initialize(db)
}

func TestNewRetriesUntilSuccess(t *testing.T) {
	d := &retryableDialector{
		Dialector:     sqlite.Open(":memory:"),
		failRemaining: 2,
	}
	cfg := &Config{
		DSN: "sqlite3://:memory:",
		Conn: &ConnConfig{
			Retry:         2,
			RetryInterval: time.Millisecond,
		},
	}

	db, err := New(d, cfg)
	if err != nil {
		t.Fatalf("expected success after retries, got error: %v", err)
	}
	if db == nil {
		t.Fatal("expected db to be non-nil")
	}
	if d.calls != 3 {
		t.Fatalf("expected 3 initialize attempts, got %d", d.calls)
	}
}

func TestNewRetryExhausted(t *testing.T) {
	d := &retryableDialector{
		Dialector:     sqlite.Open(":memory:"),
		failRemaining: 10,
	}
	cfg := &Config{
		DSN: "sqlite3://:memory:",
		Conn: &ConnConfig{
			Retry:         2,
			RetryInterval: time.Millisecond,
		},
	}

	_, err := New(d, cfg)
	if err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	if d.calls != 3 {
		t.Fatalf("expected 3 initialize attempts, got %d", d.calls)
	}
}

func TestNewNoRetryByDefault(t *testing.T) {
	d := &retryableDialector{
		Dialector:     sqlite.Open(":memory:"),
		failRemaining: 10,
	}

	_, err := New(d, &Config{DSN: "sqlite3://:memory:"})
	if err == nil {
		t.Fatal("expected error without retries configured")
	}
	if d.calls != 1 {
		t.Fatalf("expected 1 initialize attempt, got %d", d.calls)
	}
}

func TestNewNegativeRetryIsTreatedAsNoRetry(t *testing.T) {
	d := &retryableDialector{
		Dialector:     sqlite.Open(":memory:"),
		failRemaining: 10,
	}

	_, err := New(d, &Config{
		DSN: "sqlite3://:memory:",
		Conn: &ConnConfig{
			Retry: -1,
		},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if d.calls != 1 {
		t.Fatalf("expected 1 initialize attempt, got %d", d.calls)
	}
}

func TestAutoLoggerIgnoresRecordNotFound(t *testing.T) {
	db, err := Auto(&Config{DSN: "sqlite3://:memory:"})
	if err != nil {
		t.Fatalf("expected sqlite auto open success, got error: %v", err)
	}

	l, ok := db.Logger.(zapgorm2.Logger)
	if !ok {
		t.Fatalf("logger type = %T, want zapgorm2.Logger", db.Logger)
	}
	if !l.IgnoreRecordNotFoundError {
		t.Fatal("expected IgnoreRecordNotFoundError to be true")
	}
}

func TestNewCustomConfigTakesFullControl(t *testing.T) {
	cfg := (&Config{DSN: "sqlite3://:memory:"}).Parse()

	db, err := New(sqlite.Open(cfg.String()), cfg, &gorm.Config{
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("expected open success, got error: %v", err)
	}

	// A caller-supplied *gorm.Config takes full control, so the conservative
	// defaults are not forced on it.
	if !db.Config.TranslateError {
		t.Fatal("expected TranslateError to be honored")
	}
	if db.Config.QueryFields {
		t.Fatal("expected QueryFields default not to be forced on custom config")
	}

	// The dbx logger is still attached when the custom config has no logger.
	if _, ok := db.Logger.(zapgorm2.Logger); !ok {
		t.Fatalf("logger type = %T, want zapgorm2.Logger", db.Logger)
	}
}

func TestNewLoggerTraceSwitch(t *testing.T) {
	off := NewLogger(false).(zapgorm2.Logger)
	if off.LogLevel != gLogger.Warn {
		t.Fatalf("expected Warn log level when trace off, got %v", off.LogLevel)
	}
	if !off.IgnoreRecordNotFoundError {
		t.Fatal("expected IgnoreRecordNotFoundError to be true")
	}

	on := NewLogger(true).(zapgorm2.Logger)
	if on.LogLevel != gLogger.Info {
		t.Fatalf("expected Info log level when trace on, got %v", on.LogLevel)
	}
	if !on.IgnoreRecordNotFoundError {
		t.Fatal("expected IgnoreRecordNotFoundError to be true")
	}
}
