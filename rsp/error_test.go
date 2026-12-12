package rsp

import "testing"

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
