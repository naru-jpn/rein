package doctor

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/naru-jpn/rein/adb"
)

func TestDiagnosisNoDevices(t *testing.T) {
	apk := filepath.Join(t.TempDir(), "agent.apk")
	if err := os.WriteFile(apk, []byte("apk"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REIN_ANDROID_AGENT_APK", apk)
	c := &adb.Client{Dial: func(ctx context.Context) (net.Conn, error) {
		a, b := net.Pipe()
		go func() { defer b.Close(); b.Read(make([]byte, 128)); b.Write([]byte("OKAY0000")) }()
		return a, nil
	}}
	if p := checkAndroid(context.Background(), c); !p.Ready || p.Checks[1].Status != "warning" {
		t.Fatal(p)
	}
	t.Setenv("REIN_ANDROID_AGENT_APK", apk+".missing")
	if p := checkAndroid(context.Background(), c); p.Ready {
		t.Fatal(p)
	}
}
