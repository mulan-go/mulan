package session

import (
	"net/http"
	"reflect"
	"regexp"

	"github.com/gin-gonic/gin"

	"github.com/mulan-go/mulan/rdb"
)

const (
	DefaultKey = "github.com/mulan-go/mulan/auth"
	TokenKey   = "github.com/mulan-go/mulan/auth/session"

	CtxKeyID      = "id"
	CtxKeyAccount = "account"
	CtxKeyState   = "state"
	CtxKeyRoles   = "roles"
	CtxKeyIsAdmin = "is_admin"
	RoleAdmin     = "admin"
)

var tokenValid = regexp.MustCompile(`^[a-f0-9]{40}$`)

// Default 获取当前请求的Session
func Default(c *gin.Context) *Session {
	if value, exists := c.Get(DefaultKey); exists {
		if sess, ok := value.(*Session); ok {
			return sess
		}
	}
	panic("Session does not init or type mismatch")
}

// Init 初始化Session中间件
func Init(cfg *Config) (gin.HandlerFunc, error) {
	var mw gin.HandlerFunc

	name := cfg.Name
	if name == "" {
		name = "token"
	}

	// 初始化 Auth Token 中间件
	switch cfg.Driver {
	// 使用 Redis 作为存储
	case "rdb":
		// 初始化连接 Redis
		client, err := rdb.New(&cfg.RDB)
		if err != nil {
			return nil, err
		}
		store, err := NewRedisStore(client, cfg.TTL)
		if err != nil {
			_ = client.Close()
			return nil, err
		}
		mw = newMiddleware(name, store, cfg.HeaderOnly)
	// 使用文件系统作为存储
	case "fs":
		store, err := NewFsStore(cfg.Dir, cfg.TTL)
		if err != nil {
			return nil, err
		}
		mw = newMiddleware(name, store, cfg.HeaderOnly)
	// 默认使用内存存储
	default:
		store := NewMemStore(cfg.TTL)
		mw = newMiddleware(name, store, cfg.HeaderOnly)
	}
	return mw, nil
}

func Mw(name string, store Store, data ...Data) gin.HandlerFunc {
	return newMiddleware(name, store, false, data...)
}

func newMiddleware(name string, store Store, headerOnly bool, data ...Data) gin.HandlerFunc {
	newData := func() Data { return &DefaultData{} }
	if len(data) > 0 && data[0] != nil {
		// 自定义 Data 是原型，不能让多个请求共享同一可变实例。
		if typ := reflect.TypeOf(data[0]); typ.Kind() == reflect.Pointer {
			newData = func() Data { return reflect.New(typ.Elem()).Interface().(Data) }
		} else {
			newData = func() Data { return data[0] }
		}
	}
	return func(c *gin.Context) {
		// 提取token
		token := extractToken(c, name, !headerOnly)
		if token != "" && !tokenValid.MatchString(token) {
			token = ""
		}
		sess := NewSession(c.Request.Context(), store, newData().Clear().SetToken(token))
		if sess.IsNil {
			// 未命中存储的请求令牌不能用来创建新的会话。
			token = ""
			sess.token = ""
			sess.data.SetToken("")
		}
		c.Set(DefaultKey, sess)
		c.Set(TokenKey, token)

		// 如果Session有效，设置用户信息到Context
		if !sess.IsNil {
			populateContext(c, sess.Data())
		}

		w := &sessionWriter{ResponseWriter: c.Writer}
		w.beforeWrite = func() {
			sess.mu.RLock()
			valid, current := !sess.IsNil, sess.token
			maxAge, secure, httpOnly := sess.maxAge, sess.secure, sess.httpOnly
			sess.mu.RUnlock()
			if valid {
				c.Header("X-Token", current)
				if !headerOnly {
					c.SetCookie(name, current, maxAge, "/", "", secure, httpOnly)
				}
			} else if token != "" && !headerOnly {
				c.SetCookie(name, "", -1, "/", "", secure, httpOnly)
			}
		}
		c.Writer = w
		c.Next()
		w.prepare()
	}
}

// Gin 的 Write 和 Flush 都可能立即提交响应头。
type sessionWriter struct {
	gin.ResponseWriter
	beforeWrite func()
}

func (w *sessionWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *sessionWriter) prepare() {
	if w.beforeWrite != nil {
		w.beforeWrite()
		w.beforeWrite = nil
	}
}

func (w *sessionWriter) WriteHeaderNow() { w.prepare(); w.ResponseWriter.WriteHeaderNow() }
func (w *sessionWriter) Flush()          { w.prepare(); w.ResponseWriter.Flush() }
func (w *sessionWriter) Write(b []byte) (int, error) {
	w.prepare()
	return w.ResponseWriter.Write(b)
}
func (w *sessionWriter) WriteString(s string) (int, error) {
	w.prepare()
	return w.ResponseWriter.WriteString(s)
}
