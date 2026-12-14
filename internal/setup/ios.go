package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/naru-jpn/rein/internal/assets"
)

type IOSOptions struct {
	Team, Prefix string
	Force        bool
}
type buildRecord struct{ Path, Xcode, Key string }

func sourceID() string {
	if !assets.Embedded {
		return "development"
	}
	return fmt.Sprintf("%x", sha256.Sum256(assets.IOS))
}

func cachedRecord(file, xcode string) (buildRecord, bool) {
	var r buildRecord
	b, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(b, &r) != nil || r.Xcode != xcode || !strings.HasPrefix(r.Key, sourceID()+"|") {
		return r, false
	}
	st, err := os.Stat(r.Path)
	return r, err == nil && st.Mode().IsRegular() && st.Size() > 0
}

func AppleTool(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	if runtime.GOOS == "darwin" && os.Getenv("DEVELOPER_DIR") == "" {
		out, err := exec.CommandContext(ctx, "xcode-select", "-p").Output()
		if err != nil || strings.Contains(string(out), "CommandLineTools") {
			dirs, _ := filepath.Glob("/Applications/Xcode*.app/Contents/Developer")
			// Prefer stable installations when Xcode Command Line Tools are selected.
			sort.SliceStable(dirs, func(i, j int) bool {
				return !strings.Contains(strings.ToLower(dirs[i]), "beta") && strings.Contains(strings.ToLower(dirs[j]), "beta")
			})
			for _, dir := range dirs {
				if st, err := os.Stat(filepath.Join(dir, "usr/bin/xcodebuild")); err == nil && !st.IsDir() {
					cmd.Env = append(os.Environ(), "DEVELOPER_DIR="+dir)
					break
				}
			}
		}
	}
	return cmd
}

func XcodeVersion(ctx context.Context) (string, error) {
	b, err := AppleTool(ctx, "xcodebuild", "-version").Output()
	if err != nil {
		return "", fmt.Errorf("select Xcode with DEVELOPER_DIR or xcode-select: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

func recordName(kind string) string {
	if !assets.Embedded {
		kind += "-dev"
	}
	return kind + ".json"
}

func iosRecord(device bool) (string, error) {
	dir, err := root("ios")
	if err != nil {
		return "", err
	}
	if device {
		return filepath.Join(dir, recordName("device")), nil
	}
	return filepath.Join(dir, recordName("simulator")), nil
}

func CachedIOS(device bool, xcode string) (string, error) {
	file, err := iosRecord(device)
	if err != nil {
		return "", err
	}
	if r, ok := cachedRecord(file, xcode); ok {
		return r.Path, nil
	}
	hint := "rein setup ios"
	if device {
		hint += " --team <TEAM_ID>"
	}
	return "", fmt.Errorf("no matching iOS agent; run %s", hint)
}

func extractIOS(dir string, data []byte) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		if !filepath.IsLocal(f.Name) || !f.Mode().IsRegular() {
			return fmt.Errorf("invalid iOS source file %q", f.Name)
		}
		name := filepath.Join(dir, f.Name)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		if err = os.WriteFile(name, b, 0600); err != nil {
			return err
		}
	}
	return nil
}

func devProject() (string, error) {
	wd, _ := os.Getwd()
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	for _, root := range []string{wd, filepath.Dir(exe)} {
		for dir := root; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			p := filepath.Join(dir, "agents", "ios", "ReinAgent.xcodeproj")
			if _, err := os.Stat(filepath.Join(p, "project.pbxproj")); err == nil {
				return p, nil
			}
		}
	}
	return "", errors.New("run setup from a rein checkout or use a distribution build")
}

func BuildIOS(ctx context.Context, opt IOSOptions, log io.Writer) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", errors.New("iOS setup requires macOS and Xcode")
	}
	xcode, err := XcodeVersion(ctx)
	if err != nil {
		return "", err
	}
	device := opt.Team != ""
	file, err := iosRecord(device)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(file)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	key := sourceID() + "|" + opt.Team + "|" + opt.Prefix
	// Development builds use live sources, so always let Xcode check them.
	if !opt.Force && assets.Embedded {
		if old, ok := cachedRecord(file, xcode); ok && old.Key == key {
			return old.Path, nil
		}
	}
	// Each builder owns its directory. Publish the pointer only after success.
	work, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(work)
		}
	}()
	project := filepath.Join(work, "source", "ReinAgent.xcodeproj")
	if assets.Embedded {
		if err = extractIOS(filepath.Dir(project), assets.IOS); err != nil {
			return "", err
		}
	} else if project, err = devProject(); err != nil {
		return "", err
	}
	sdk, dest := "iphonesimulator", "generic/platform=iOS Simulator"
	if device {
		sdk, dest = "iphoneos", "generic/platform=iOS"
	}
	args := []string{"build-for-testing", "-project", project, "-scheme", "ReinAgent", "-destination", dest, "-derivedDataPath", work}
	if device {
		args = append(args, "-allowProvisioningUpdates", "DEVELOPMENT_TEAM="+opt.Team, "REIN_BUNDLE_PREFIX="+opt.Prefix)
	}
	cmd := AppleTool(ctx, "xcodebuild", args...)
	cmd.Stdout = log
	cmd.Stderr = log
	if err = cmd.Run(); err != nil {
		return "", fmt.Errorf("building %s agent: %w", sdk, err)
	}
	products := filepath.Join(work, "Build", "Products")
	matches, err := os.ReadDir(products)
	if err != nil {
		return "", err
	}
	for _, m := range matches {
		if strings.HasPrefix(m.Name(), "ReinAgent_"+sdk) && strings.HasSuffix(m.Name(), ".xctestrun") && !m.IsDir() {
			path := filepath.Join(products, m.Name())
			b, err := json.Marshal(buildRecord{path, xcode, key})
			if err != nil {
				return "", err
			}
			if err = publish(file, b); err != nil {
				return "", err
			}
			keep = true
			return path, nil
		}
	}
	return "", errors.New("Xcode did not produce the expected .xctestrun file")
}
