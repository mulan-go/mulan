package core

import (
	"image/color"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDefaultCaptchaOptions(t *testing.T) {
	c := DefaultCaptcha()
	original := c.fontFace.Metrics().Height
	c.Options(WithFontSize(18), WithPoint(0), WithLine(0))
	if c.fontFace.Metrics().Height >= original {
		t.Error("font size was ignored")
	}
	id, code, _ := c.Create()
	if ok, err := c.Check(id, code); len(code) != 6 || !ok || err != nil {
		t.Fatal("invalid default captcha", err)
	}
	c.Options(WithGenerator(func() (string, string) { return "", "" }))
	_, _, img := c.Create()
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if img.At(x, y) != (color.RGBA{255, 255, 255, 255}) {
				t.Fatal("unexpected noise")
			}
		}
	}
}

func TestSmallImage(t *testing.T) {
	for _, text := range []string{"abc", ""} {
		c := DefaultCaptcha().Options(WithSize(2, 1), WithGenerator(func() (string, string) { return text, text }))
		if _, _, img := c.Create(); img.Bounds().Dx() != 2 || img.Bounds().Dy() != 1 {
			t.Fatal(img.Bounds())
		}
	}
	if len(RandomSpecialBytes(5, "")) != 0 || len(RandomBytes(-1)) != 0 {
		t.Fatal("expected empty output")
	}
}

func TestCleanupExpired(t *testing.T) {
	c := DefaultCaptcha()
	now := time.Now().Unix()
	c.bucket.Set("expired", &Data{Expire: now})
	c.bucket.Set("valid", &Data{Expire: now + 60})
	c.cleanupExpired(now)
	if _, ok := c.Get("expired"); ok {
		t.Fatal("expired entry survived cleanup")
	}
	if _, ok := c.Get("valid"); !ok {
		t.Fatal("cleanup removed a valid entry")
	}
}

func TestConcurrentDrawAndCheck(t *testing.T) {
	c := DefaultCaptcha().Options(WithGenerator(func() (string, string) { return "123", "123" }))
	id, code, _ := c.Create()
	if ok, err := c.Check(id, "other"); ok || err != ErrCodeInvalid {
		t.Fatalf("unexpected check: %v %v", ok, err)
	}
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if ok, _ := c.Check(id, code); ok {
				accepted.Add(1)
			}
			id, result, _ := c.Create()
			if ok, err := c.Check(id, result); !ok || err != nil {
				t.Errorf("fresh code rejected: %v", err)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Errorf("accepted same code %d times", accepted.Load())
	}
}
