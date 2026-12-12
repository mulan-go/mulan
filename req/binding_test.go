package req_test

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/mulan-go/mulan/req"
)

func TestPaginationAvoidsOverflow(t *testing.T) {
	p := req.PaginationReq{Page: math.MaxInt, Size: 100}
	start, end := p.StartEnd()
	offset, limit := p.FindPage()
	if start < 0 || end <= start || end-start != 100 || offset != start || limit != 100 {
		t.Fatalf("invalid page %d..%d, offset %d, limit %d", start, end, offset, limit)
	}
}

func TestBindValidatesCombinedInput(t *testing.T) {
	for _, tt := range []struct {
		path, query, body string
		valid             bool
	}{
		{"12", "?sort=name", `{"name":"hello"}`, true},
		{"bad", "?sort=name", `{"name":"hello"}`, false},
		{"12", "?sort=name", `{"name":`, false},
		{"12", "?sort=name&page=bad", `{"name":"hello"}`, false},
		{"12", "", `{"name":"hello"}`, false},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Params = gin.Params{{Key: "id", Value: tt.path}}
		c.Request = httptest.NewRequest(http.MethodPost, "/"+tt.path+tt.query, bytes.NewBufferString(tt.body))
		c.Request.Header.Set("Content-Type", "application/json")
		var input struct {
			ID   int    `uri:"id" binding:"required"`
			Name string `json:"name" binding:"required"`
			Sort string `form:"sort" binding:"required"`
			Page int    `form:"page" default:"4" binding:"min=1"`
		}
		err := req.Bind(c, &input)
		if (err == nil) != tt.valid || (tt.valid && input.Page != 4) {
			t.Errorf("Bind(%+v) = %+v, %v", tt, input, err)
		}
	}
}

func TestValidateNilPointer(t *testing.T) {
	if err := binding.Validator.ValidateStruct([]*User{nil}); err != nil {
		t.Fatal(err)
	}
}

type User struct {
	Name string `json:"name" form:"name"`
	Info string `json:"info" form:"info"`
	ID   uint64 `json:"id" form:"id" uri:"id"`
}

func TestBind(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/u/:id", func(c *gin.Context) {
		var obj User
		err := req.Bind(c, &obj)
		if err != nil {
			c.AbortWithStatusJSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, obj)
	})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/u/123?info=hello,world", bytes.NewBufferString(`{"name": "test"}`))
	r.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, r)
	var got User
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got != (User{ID: 123, Name: "test", Info: "hello,world"}) {
		t.Fatalf("status %d, body %s, err %v", w.Code, w.Body.String(), err)
	}
}

type pageReq struct {
	Page int `form:"page" json:"page" default:"7"`
	Size int `form:"size" json:"size" default:"20"`
}

func TestBindDefaultTag(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/list", func(c *gin.Context) {
		var obj pageReq
		if err := req.Bind(c, &obj); err != nil {
			c.AbortWithStatusJSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, obj)
	})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/list", nil)
	router.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	var got pageReq
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Page != 7 || got.Size != 20 {
		t.Fatalf("defaults not applied: %+v", got)
	}
}

func TestBindDefaultTagPartialQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/list", func(c *gin.Context) {
		var obj pageReq
		if err := req.Bind(c, &obj); err != nil {
			c.AbortWithStatusJSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, obj)
	})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/list?page=3", nil)
	router.ServeHTTP(w, r)
	var got pageReq
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Page != 3 || got.Size != 20 {
		t.Fatalf("expected Page=3 Size=20, got %+v", got)
	}
}

func BenchmarkBind(b *testing.B) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/u/:id", func(c *gin.Context) {
		var obj User
		if err := req.Bind(c, &obj); err != nil || obj.ID != 123 || obj.Name != "test" || obj.Info != "test" {
			b.Fatalf("bind = %+v, %v", obj, err)
		}
	})
	w := httptest.NewRecorder()
	body := []byte(`{"name": "test"}`)
	buf := bytes.NewReader(body)
	r := httptest.NewRequest(http.MethodPost, "/u/123?info=test", io.NopCloser(buf))
	r.Header.Set("Content-Type", "application/json")

	b.ReportAllocs()
	for b.Loop() {
		buf.Reset(body)
		router.ServeHTTP(w, r)
	}
}

func BenchmarkBindQuery(b *testing.B) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	r := httptest.NewRequest(http.MethodGet, "/?page=3", nil)
	b.ReportAllocs()
	for b.Loop() {
		reqCopy := *r
		c.Request = &reqCopy
		var input pageReq
		if err := req.Bind(c, &input); err != nil || input.Page != 3 || input.Size != 20 {
			b.Fatalf("bind = %+v, %v", input, err)
		}
	}
}

func BenchmarkApplyDefaults(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		var input pageReq
		if err := req.ApplyDefaults(&input); err != nil || input.Page != 7 || input.Size != 20 {
			b.Fatalf("defaults = %+v, %v", input, err)
		}
	}
}
