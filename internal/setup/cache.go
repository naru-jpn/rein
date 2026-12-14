// Package setup prepares versioned, per-user agent artifacts.
package setup

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/naru-jpn/rein/agent"
)

func root(platform string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "rein", "agents", agent.Version, platform), nil
}

// Publish only complete files. Concurrent writers can safely replace each other.
func publish(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".rein-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func AndroidAPK(apk []byte) (string, error) {
	if len(apk) == 0 {
		return "", fmt.Errorf("empty Android agent payload")
	}
	dir, err := root("android")
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(apk)
	path := filepath.Join(dir, fmt.Sprintf("%x.apk", hash))
	if old, err := os.ReadFile(path); err == nil && sha256.Sum256(old) == hash {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return path, publish(path, apk)
}
