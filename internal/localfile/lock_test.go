package localfile

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestLockExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	first, err := Lock(path)
	if err != nil {
		t.Fatalf("first lock failed: %v", err)
	}
	if second, err := Lock(path); !errors.Is(err, ErrLocked) {
		if second != nil {
			second.Close()
		}
		t.Fatalf("second lock error = %v, want ErrLocked", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first lock: %v", err)
	}
	reopened, err := Lock(path)
	if err != nil {
		t.Fatalf("reopen lock after close failed: %v", err)
	}
	reopened.Close()
}
