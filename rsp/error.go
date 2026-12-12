package rsp

import (
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
)

// ErrorRegistry keeps the map interface for setup-time use. For concurrent
// registration, use Lookup or JSON encoding instead of reading the map directly.
type ErrorRegistry map[int]*AppError

var (
	Errors = ErrorRegistry{}
	lock   sync.RWMutex
)

// Lookup retrieves a registered error. Registered errors are read-only.
func Lookup(code int) (*AppError, bool) {
	lock.RLock()
	defer lock.RUnlock()
	e, ok := Errors[code]
	return e, ok
}

// MarshalJSON protects the error table served by web.ErrCodeHandler while
// applications register errors at runtime.
func (r ErrorRegistry) MarshalJSON() ([]byte, error) {
	lock.RLock()
	defer lock.RUnlock()
	return json.Marshal(map[int]*AppError(r))
}

var _ error = (*AppError)(nil)

type AppError struct {
	Msg  string `json:"msg"`
	Code int    `json:"code"`
}

func (a *AppError) Error() string {
	if a == nil {
		return "<nil>"
	}
	return strconv.Itoa(a.Code) + ": " + a.Msg
}

func (a *AppError) WithMsg(msg string) *AppError {
	return &AppError{Code: a.Code, Msg: a.Msg + " : " + msg}
}
func (a *AppError) WithError(err error) *AppError {
	if err == nil {
		return a
	}
	return a.WithMsg(err.Error())
}

func New(system SystemCode, biz BizCode, code int, msg string) *AppError {
	return newAppError(code+int(biz)*1000+int(system)*1000*100, msg)
}

func newAppError(code int, msg string) *AppError {
	c := &AppError{Code: code, Msg: msg}
	lock.Lock()
	defer lock.Unlock()
	if _c, ok := Errors[code]; ok {
		panic(fmt.Sprintf("code %d is duplicate, found: %+v", code, _c))
	}
	Errors[code] = c
	return c
}
