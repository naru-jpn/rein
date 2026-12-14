package setup

import (
	"os"
	"runtime"
	"sync"
	"testing"
)

func isolate(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_CACHE_HOME", d)
	}
}
func TestAPKCache(t *testing.T) {
	isolate(t)
	data := []byte("payload")
	path, err := AndroidAPK(data)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := AndroidAPK(data)
			if err != nil || p != path {
				t.Errorf("%s: %v", p, err)
			}
		}()
	}
	wg.Wait()
	if b, err := os.ReadFile(path); err != nil || string(b) != string(data) {
		t.Fatal(err, string(b))
	}
}
