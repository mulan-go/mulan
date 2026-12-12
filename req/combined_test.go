package req_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/mulan-go/mulan/req"
)

func newRequest(method, path, media, body string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(method, path, bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", media)
	return c
}

type recordingValidator struct {
	binding.StructValidator
	calls int
}

func (v *recordingValidator) ValidateStruct(obj any) error {
	v.calls++
	if page := obj.(*pageReq); page.Page != 3 || page.Size != 20 {
		return fmt.Errorf("validated partial request %+v", page)
	}
	return nil
}

func TestValidateOnlyCombinedRequest(t *testing.T) {
	old := binding.Validator
	defer func() { binding.Validator = old }()
	for _, c := range []*gin.Context{
		newRequest(http.MethodGet, "/?page=3", "", ""),
		newRequest(http.MethodPost, "/?page=3", binding.MIMEJSON, `{"page":2}`),
		newRequest(http.MethodPost, "/?page=3", binding.MIMEPOSTForm, "page=2"),
	} {
		v := &recordingValidator{StructValidator: old}
		binding.Validator = v
		var input pageReq
		if err := req.Bind(c, &input); err != nil || v.calls != 1 {
			t.Errorf("%q: %d validations, err=%v", c.ContentType(), v.calls, err)
		}
	}
	binding.Validator = nil
	var input pageReq
	if err := req.Bind(newRequest(http.MethodGet, "/", "", ""), &input); err != nil || input.Size != 20 {
		t.Fatalf("disabled validation: %+v, %v", input, err)
	}
}

func TestBindInvalidQuery(t *testing.T) {
	for _, media := range []string{binding.MIMEJSON, binding.MIMEPOSTForm} {
		c := newRequest(http.MethodPost, "/?bad=%XX&page=3", media, "{}")
		var input pageReq
		if err := req.Bind(c, &input); err == nil || len(c.Errors) != 1 {
			t.Fatalf("%s: malformed escape accepted", media)
		}
		c = newRequest(http.MethodPost, "/?bad=%XX&page=3", media, "{}")
		if err := req.ShouldBind(c, &input); err != nil || input.Page != 3 || input.Size != 20 || len(c.Errors) != 0 {
			t.Fatalf("best effort: %+v, %v", input, err)
		}
	}
}

func TestBindGinJSONOptions(t *testing.T) {
	number, strict := binding.EnableDecoderUseNumber, binding.EnableDecoderDisallowUnknownFields
	defer func() { binding.EnableDecoderUseNumber, binding.EnableDecoderDisallowUnknownFields = number, strict }()
	binding.EnableDecoderUseNumber, binding.EnableDecoderDisallowUnknownFields = true, true
	var input struct {
		Count any `json:"count"`
	}
	if err := req.Bind(newRequest(http.MethodPost, "/", binding.MIMEJSON, `{"count":12345678901234567}`), &input); err != nil || input.Count != json.Number("12345678901234567") {
		t.Fatalf("UseNumber: %+v, %v", input, err)
	}
	if err := req.Bind(newRequest(http.MethodPost, "/", binding.MIMEJSON, `{"unknown":1}`), &input); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestBindTargets(t *testing.T) {
	for _, bad := range []any{nil, (*pageReq)(nil), pageReq{}} {
		if err := req.Bind(newRequest(http.MethodGet, "/?page=2", "", ""), bad); err == nil {
			t.Errorf("target %T accepted", bad)
		}
	}
	var values map[string]string
	if err := req.Bind(newRequest(http.MethodPost, "/?name=test", binding.MIMEJSON, "null"), &values); err != nil || values["name"] != "test" {
		t.Fatalf("map: %+v, %v", values, err)
	}
	var multi map[string][]string
	if err := req.Bind(newRequest(http.MethodGet, "/?v=1&v=2", "", ""), &multi); err != nil || len(multi["v"]) != 2 {
		t.Fatalf("map: %+v, %v", multi, err)
	}
	var payload map[string]any
	if err := req.Bind(newRequest(http.MethodPost, "/", binding.MIMEJSON, `{"name":"test"}`), &payload); err != nil || payload["name"] != "test" {
		t.Fatalf("JSON map: %+v, %v", payload, err)
	}
}

func TestDefaultsIndependentAndRecursive(t *testing.T) {
	type count int8
	type node struct {
		Next *node
		Size *count `default:"42"`
		Name string `default:"name"`
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			a := node{Name: "keep"}
			b := node{Next: &a}
			a.Next = &b
			if err := req.ApplyDefaults(&a); err != nil || a.Size == nil || b.Size == nil || a.Size == b.Size || *a.Size != 42 || *b.Size != 42 || a.Name != "keep" || b.Name != "name" {
				t.Errorf("cycle or pointer alias, %v", err)
				return
			}
			*a.Size = 9
			if err := req.ApplyDefaults(&a); err != nil || *a.Size != 9 {
				t.Errorf("explicit value overwritten: %v", err)
			}
		})
	}
	wg.Wait()
	var invalid struct {
		Size *uint8 `default:"300"`
	}
	if err := req.ApplyDefaults(&invalid); err == nil || !strings.Contains(err.Error(), "Size") || invalid.Size != nil {
		t.Fatalf("invalid default: %+v, %v", invalid, err)
	}
	invalid.Size = new(uint8(5))
	if err := req.ApplyDefaults(&invalid); err != nil {
		t.Fatal(err)
	}
}
