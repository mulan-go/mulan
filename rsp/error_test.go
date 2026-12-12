package rsp

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

func TestAppErrorDetail(t *testing.T) {
	original := AppError{Code: -7, Msg: "问题"}
	var empty *AppError
	if empty.Error() != "<nil>" || original.WithError(nil).Error() != "-7: 问题" {
		t.Fatal("unexpected nil handling")
	}
	got := original.WithError(errors.New("detail"))
	if got.Error() != "-7: 问题 : detail" || original.Msg != "问题" {
		t.Fatalf("original=%v result=%v", &original, got)
	}
}

func TestRegistryJSONDuringRegistration(t *testing.T) {
	const start, count = -2000, 32
	if _, ok := Lookup(start); ok {
		t.Fatal("unexpected test code")
	}
	var wg sync.WaitGroup
	defer func() {
		wg.Wait()
		lock.Lock()
		defer lock.Unlock()
		for i := range count {
			delete(Errors, start-i)
		}
	}()
	wg.Go(func() {
		for i := range count {
			newAppError(start-i, "registered")
		}
	})
	for range count {
		body, err := json.Marshal(S(Errors))
		if err != nil {
			t.Fatal(err)
		}
		var got Rsp[map[int]*AppError]
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if got.AppError == nil || *got.AppError != *Success || got.Data[0] == nil || *got.Data[0] != *Success {
			t.Fatalf("unexpected response %s", body)
		}
		for code, want := range got.Data {
			if live, ok := Lookup(code); !ok || *live != *want {
				t.Fatalf("lookup %d = %v, want %v", code, live, want)
			}
		}
	}
	wg.Wait()
	if _, ok := Lookup(start - count + 1); !ok {
		t.Fatal("last code missing")
	}
}

func BenchmarkAppError(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = ErrParamInvalid.Error()
	}
}

func BenchmarkErrorRegistryJSON(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := json.Marshal(S(Errors)); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDuplicateDoesNotLockRegistry(t *testing.T) {
	const code = -1001
	original := newAppError(code, "test")
	defer delete(Errors, code)
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate code was accepted")
		}
		if !lock.TryLock() {
			t.Fatal("registry remained locked")
		}
		defer lock.Unlock()
		if Errors[code] != original {
			t.Fatal("original error was replaced")
		}
	}()
	newAppError(code, "duplicate")
}
