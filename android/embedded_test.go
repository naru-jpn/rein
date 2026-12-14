//go:build embedded

package android

import (
	"bytes"
	"os"
	"runtime"
	"testing"

	"github.com/naru-jpn/rein/internal/assets"
)

func TestEmbeddedAPK(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_CACHE_HOME", dir)
	}
	t.Setenv("REIN_ANDROID_AGENT_APK", "")
	path, err := FindAgentAPK("")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 || !bytes.Equal(data, assets.APK) {
		t.Fatal(path, err)
	}
	t.Setenv("REIN_ANDROID_AGENT_APK", "custom")
	if path, _ := FindAgentAPK(""); path != "custom" {
		t.Fatal(path)
	}
	if path, _ := FindAgentAPK("explicit"); path != "explicit" {
		t.Fatal(path)
	}
}
