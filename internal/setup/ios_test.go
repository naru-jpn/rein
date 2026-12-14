package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRejectInvalidSourcePath(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if _, err := w.Create("../outside"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if extractIOS(t.TempDir(), buf.Bytes()) == nil {
		t.Fatal("accepted escaping path")
	}
}

func TestDeviceBuild(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	isolate(t)
	dir := t.TempDir()
	t.Setenv("DEVELOPER_DIR", dir)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("LOG_ARGS", filepath.Join(dir, "args"))
	script := `#!/bin/sh
set -eu
if [ "$1" = -version ]; then echo Xcode-test; exit; fi
echo "$@" > "$LOG_ARGS"
while [ "$1" != -derivedDataPath ]; do shift; done
mkdir -p "$2/Build/Products"
echo ok > "$2/Build/Products/ReinAgent_iphoneos-test.xctestrun"
`
	if err := os.WriteFile(filepath.Join(dir, "xcodebuild"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	opt := IOSOptions{Team: "ABCDE12345", Prefix: "org.example"}
	p, err := BuildIOS(context.Background(), opt, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(os.Getenv("LOG_ARGS"))
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"DEVELOPMENT_TEAM=ABCDE12345", "REIN_BUNDLE_PREFIX=org.example", "-allowProvisioningUpdates", "generic/platform=iOS "} {
		if !bytes.Contains(args, []byte(arg)) {
			t.Fatal(string(args))
		}
	}
	if q, e := CachedIOS(true, "Xcode-test"); e != nil || q != p {
		t.Fatal(q, e)
	}
	if _, e := CachedIOS(false, "Xcode-test"); e == nil {
		t.Fatal("reused device build for simulator")
	}
	if _, e := CachedIOS(true, "Xcode-new"); e == nil {
		t.Fatal("reused mismatched Xcode version")
	}
	opt.Force = true
	if q, e := BuildIOS(context.Background(), opt, io.Discard); e != nil || q == p {
		t.Fatal(q, e)
	}
}
