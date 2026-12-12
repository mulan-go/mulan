package core

import (
	"bytes"
	"encoding/base64"
	"image/color"
	"image/png"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/image/font/basicfont"
)

func TestGlyphIsCentered(t *testing.T) {
	c := DefaultCaptcha().Options(WithSize(21, 13), WithFont(basicfont.Face7x13, 13),
		WithPoint(0), WithLine(0), WithGenerator(func() (string, string) { return "8", "8" }))
	_, _, img := c.Create()
	top, bottom := img.Bounds().Dy(), -1
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if img.At(x, y) != (color.RGBA{255, 255, 255, 255}) {
				top, bottom = min(top, y), max(bottom, y)
			}
		}
	}
	if bottom-top < 6 || top > 3 || bottom < 9 {
		t.Fatalf("glyph rows [%d,%d] should be centered in a 13px image", top, bottom)
	}
}

func TestDataSnapshots(t *testing.T) {
	c := DefaultCaptcha().Options(WithGenerator(func() (string, string) { return "code", "answer" }))
	id, data, _ := c.Draw()
	data.Result = "changed"
	cached, ok := c.Get(id)
	if !ok || cached.Result != "answer" {
		t.Fatal("Draw exposed the cached answer")
	}
	cached.Expire = 0
	if ok, err := c.Check(id, "answer"); !ok || err != nil {
		t.Fatalf("Get exposed the cached expiry: %v", err)
	}
}

func TestConcurrentEncoding(t *testing.T) {
	var wg sync.WaitGroup
	for _, width := range []int{71, 125, 197} {
		c := DefaultCaptcha().Options(WithSize(width, 40))
		for range 3 {
			wg.Go(func() {
				id, code, data, err := c.CreateB64()
				if err != nil {
					t.Error(err)
					return
				}
				encoded, ok := strings.CutPrefix(data, "data:image/png;base64,")
				if !ok {
					t.Error("missing PNG data URL prefix")
					return
				}
				buf, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil {
					t.Error(err)
					return
				}
				img, err := png.Decode(bytes.NewReader(buf))
				if err != nil || img.Bounds().Dx() != width || img.Bounds().Dy() != 40 {
					t.Errorf("invalid PNG for width %d: %v", width, err)
				}
				if ok, err := c.Check(id, code); !ok || err != nil {
					t.Errorf("Check: %v", err)
				}
			})
		}
	}
	wg.Wait()
}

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
	c.bucket.Set("expired", Data{Expire: now})
	c.bucket.Set("valid", Data{Expire: now + 60})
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
