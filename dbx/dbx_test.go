package dbx

import (
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type countingPlugin struct {
	calls int
	err   error
	pool  *sql.DB
}

func (p *countingPlugin) Name() string { return "count" }

func (p *countingPlugin) Initialize(db *gorm.DB) error {
	p.calls++
	p.pool, _ = db.DB()
	return p.err
}

func TestNewInitializesPluginsOnce(t *testing.T) {
	for _, expected := range []error{nil, errors.New("plugin failure")} {
		plugin := &countingPlugin{err: expected}
		custom := &gorm.Config{Plugins: map[string]gorm.Plugin{"count": plugin}}
		db, err := New(sqlite.Open(":memory:"), nil, custom)
		if plugin.pool != nil {
			defer plugin.pool.Close()
		}
		if !errors.Is(err, expected) || plugin.calls != 1 || plugin.pool == nil {
			t.Fatalf("initialized plugin %d times, error %v, want once and %v", plugin.calls, err, expected)
		}
		if expected != nil && (db != nil || plugin.pool.Ping() == nil) {
			t.Error("failed initialization left connection pool open")
		}
		if custom.ConnPool != nil || custom.Dialector != nil {
			t.Error("caller config mutated")
		}
	}
}

func TestNewPreservesCallerPoolAfterPluginError(t *testing.T) {
	pool, err := sql.Open(sqlite.DriverName, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	plugin := &countingPlugin{err: errors.New("initialization failed")}
	_, err = New(&sqlite.Dialector{Conn: pool}, nil, &gorm.Config{
		Plugins: map[string]gorm.Plugin{"count": plugin},
	})
	if !errors.Is(err, plugin.err) {
		t.Fatalf("got %v, want plugin error", err)
	}
	if err := pool.Ping(); err != nil {
		t.Fatalf("caller pool closed: %v", err)
	}
}

func TestAutoSQLiteSharedMemory(t *testing.T) {
	cfg := &Config{DSN: "sqlite://file:test?mode=memory&cache=shared", Conn: &ConnConfig{Open: 2}}
	db, err := Auto(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if pool.Stats().MaxOpenConnections != 2 {
		t.Fatal("named shared database lost configured pool size")
	}
	if err := db.Exec("CREATE TABLE sample (id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	// Hold the first connection so INSERT needs a second one.
	first, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := db.Exec("INSERT INTO sample (id) VALUES (?)", 1).Error; err != nil {
		t.Fatal(err)
	}
}

func TestAutoSQLitePrivatePool(t *testing.T) {
	for _, dsn := range []string{"sqlite://:memory:", "sqlite3://:memory:?cache=private", "sqlite://file:test?mode=memory"} {
		t.Run(dsn, func(t *testing.T) {
			cfg := &Config{DSN: dsn, Conn: &ConnConfig{Open: 5, Lifetime: 1}}
			db, err := Auto(cfg)
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if err := db.Exec("CREATE TABLE sample (id INTEGER PRIMARY KEY)").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("INSERT INTO sample (id) VALUES (?)", 1).Error; err != nil {
				t.Fatal(err)
			}
			if pool.Stats().MaxOpenConnections != 1 || cfg.Conn.Open != 5 || cfg.Conn.Idle != 0 || cfg.Conn.Lifetime != 1 {
				t.Fatal("private SQLite must use one persistent connection without modifying caller's configuration")
			}
		})
	}
}

func TestAutoSQLiteReadOnly(t *testing.T) {
	path := filepath.ToSlash(filepath.Join(t.TempDir(), "data #100%.db"))
	dsn := "sqlite://" + (&url.URL{Path: path}).EscapedPath()
	db, err := Auto(&Config{DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Exec("CREATE TABLE sample (id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	readOnly, err := Auto(&Config{DSN: dsn + "?mode=rw", Args: map[string]string{"mode": "ro"}, Conn: &ConnConfig{Idle: 1, Open: 4}})
	if err != nil {
		t.Fatal(err)
	}
	roPool, err := readOnly.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer roPool.Close()
	if roPool.Stats().MaxOpenConnections != 4 {
		t.Error("file database lost configured pool size")
	}
	var n int
	if err := readOnly.Raw("SELECT count(*) FROM sample").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	if err := readOnly.Exec("INSERT INTO sample (id) VALUES (?)", 1).Error; err == nil {
		t.Error("read-only SQLite connection accepted a write")
	}
}

func TestDriverDSNRoundTrip(t *testing.T) {
	for _, tt := range []struct{ source, want string }{
		{"sqlite:///tmp/app%20test.db?mode=ro", "/tmp/app test.db?mode=ro"},
		{"sqlite3://data/app.db?mode=ro", "data/app.db?mode=ro"},
		{"sqlite://:memory:?cache=private", ":memory:?cache=private"},
		{"mysql://user:a%40b%3Ac@localhost/db", "user:a@b:c@tcp(localhost)/db"},
	} {
		c := &Config{DSN: tt.source}
		for range 2 {
			if c.Parse().String() != tt.want || c.scheme == "" {
				t.Fatalf("%s: got %s", tt.source, c.DSN)
			}
		}
		if !strings.Contains(c.WithArgs("extra", "true").Parse().String(), "extra=true") {
			t.Fatal("override ignored")
		}
	}
}

func TestNewAppliesGORMOptions(t *testing.T) {
	db, err := New(sqlite.Open(":memory:"), nil, &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if conn.Stats().MaxOpenConnections != 1 {
		t.Error("private SQLite opened without a config must also use a single connection")
	}
	if !db.SkipDefaultTransaction {
		t.Fatal("GORM option overwritten")
	}
}

func TestAutoReusesConfig(t *testing.T) {
	if _, err := Auto(nil); err == nil {
		t.Fatal("nil database config accepted")
	}
	cfg := (&Config{DSN: "sqlite://:memory:"}).Parse()
	for range 2 {
		db, err := Auto(cfg)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if !db.QueryFields || !db.IgnoreRelationshipsWhenMigrating {
			t.Fatal("missing GORM defaults")
		}
		if err := db.Exec("CREATE TABLE sample (id INTEGER PRIMARY KEY)").Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestConfigParseMySQL(t *testing.T) {
	cfg := (&Config{
		DSN:  "mysql://root:@127.0.0.1:3306/mysql",
		Pass: "123456",
		Args: map[string]string{
			"parseTime": "true",
			"loc":       "Local",
		},
	}).Parse()

	if cfg.scheme != "mysql" {
		t.Fatalf("expected scheme mysql, got %q", cfg.scheme)
	}

	got := cfg.String()
	wantParts := []string{
		"root:123456@tcp(127.0.0.1:3306)/mysql",
		"parseTime=true",
		"loc=Local",
	}
	for _, part := range wantParts {
		if !strings.Contains(got, part) {
			t.Fatalf("expected mysql dsn to contain %q, got %q", part, got)
		}
	}
}

func TestConfigParsePostgres(t *testing.T) {
	cfg := (&Config{
		DSN:  "postgres://user:oldpass@127.0.0.1:5432/postgres",
		User: "mozhu",
		Pass: "newpass",
		Name: "mulan",
		Args: map[string]string{
			"sslmode":  "disable",
			"TimeZone": "Asia/Shanghai",
		},
	}).Parse()

	if cfg.scheme != "postgres" {
		t.Fatalf("expected scheme postgres, got %q", cfg.scheme)
	}

	got := cfg.String()
	wantParts := []string{
		"postgres://mozhu:newpass@127.0.0.1:5432/mulan",
		"sslmode=disable",
		"TimeZone=Asia%2FShanghai",
	}
	for _, part := range wantParts {
		if !strings.Contains(got, part) {
			t.Fatalf("expected postgres dsn to contain %q, got %q", part, got)
		}
	}
}

func TestConfigParseSQLiteMemory(t *testing.T) {
	cfg := (&Config{
		DSN: "sqlite3://:memory:",
	}).Parse()

	if cfg.scheme != "sqlite3" {
		t.Fatalf("expected scheme sqlite3, got %q", cfg.scheme)
	}
	if cfg.String() != ":memory:" {
		t.Fatalf("expected sqlite memory dsn %q, got %q", ":memory:", cfg.String())
	}
}

func TestConfigParseSQLiteFile(t *testing.T) {
	cfg := (&Config{
		DSN: "sqlite3://testdata/app.db",
	}).Parse()

	if cfg.scheme != "sqlite3" {
		t.Fatalf("expected scheme sqlite3, got %q", cfg.scheme)
	}
	if cfg.String() != "testdata/app.db" {
		t.Fatalf("expected sqlite file dsn %q, got %q", "testdata/app.db", cfg.String())
	}
}

func TestConfigWithArgs(t *testing.T) {
	cfg := (&Config{}).
		WithArgs("sslmode", "disable").
		WithArgs("search_path", "public")

	if cfg.Args == nil {
		t.Fatal("expected args map to be initialized")
	}
	if cfg.Args["sslmode"] != "disable" {
		t.Fatalf("expected sslmode to be %q, got %q", "disable", cfg.Args["sslmode"])
	}
	if cfg.Args["search_path"] != "public" {
		t.Fatalf("expected search_path to be %q, got %q", "public", cfg.Args["search_path"])
	}
}

func TestAutoSQLiteMemory(t *testing.T) {
	db, err := Auto(&Config{
		DSN: "sqlite3://:memory:",
		Args: map[string]string{
			"cache": "shared",
		},
	})
	if err != nil {
		t.Fatalf("expected sqlite auto open success, got error: %v", err)
	}
	if db == nil {
		t.Fatal("expected db to be non-nil")
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
}

func TestAutoUnsupportedScheme(t *testing.T) {
	_, err := Auto(&Config{
		DSN: "sqlserver://127.0.0.1/test",
	})
	if err == nil {
		t.Fatal("expected unsupported scheme error")
	}
	if !strings.Contains(err.Error(), "unsupported scheme") {
		t.Fatalf("expected unsupported scheme error, got %v", err)
	}
}

func TestModelBeforeCreateGeneratesUUID(t *testing.T) {
	var m Model

	if m.UUID != uuid.Nil {
		t.Fatalf("expected zero uuid before create, got %v", m.UUID)
	}

	if err := m.BeforeCreate(nil); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if m.UUID == uuid.Nil {
		t.Fatal("expected uuid to be generated")
	}
}

func TestModelDefaultsAndGetID(t *testing.T) {
	m := Model{ID: 42}

	if got := m.GetID(); got != 42 {
		t.Fatalf("expected id 42, got %d", got)
	}

	defaults := m.Defaults()
	if defaults == nil {
		t.Fatal("expected defaults slice, got nil")
	}
	if len(defaults) != 0 {
		t.Fatalf("expected empty defaults, got len=%d", len(defaults))
	}
}
