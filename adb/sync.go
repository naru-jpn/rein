package adb

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Maximum payload of a sync DATA packet.
const syncChunk = 64 * 1024

// Push copies localPath to remotePath using the sync SEND service.
func (c *Client) Push(ctx context.Context, serial, localPath, remotePath string, mode os.FileMode) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	conn, err := c.Open(ctx, serial, "sync:")
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	target := fmt.Sprintf("%s,%d", remotePath, uint32(mode.Perm())|0o100000)
	if err := writeSync(conn, "SEND", []byte(target)); err != nil {
		return err
	}
	buf := make([]byte, syncChunk)
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			if err := writeSync(conn, "DATA", buf[:n]); err != nil {
				return err
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if err := writeSyncHeader(conn, "DONE", uint32(time.Now().Unix())); err != nil {
		return err
	}
	var hdr [8]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return fmt.Errorf("adb: push %s: %w", remotePath, err)
	}
	switch string(hdr[:4]) {
	case "OKAY":
		return nil
	case "FAIL":
		msg := make([]byte, binary.LittleEndian.Uint32(hdr[4:]))
		io.ReadFull(conn, msg)
		return fmt.Errorf("adb: push %s: %s", remotePath, msg)
	default:
		return fmt.Errorf("adb: push %s: unexpected reply %q", remotePath, hdr[:4])
	}
}

func writeSyncHeader(w io.Writer, id string, n uint32) error {
	var hdr [8]byte
	copy(hdr[:4], id)
	binary.LittleEndian.PutUint32(hdr[4:], n)
	_, err := w.Write(hdr[:])
	return err
}

func writeSync(w io.Writer, id string, data []byte) error {
	if err := writeSyncHeader(w, id, uint32(len(data))); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

// Install pushes an APK and runs pm install -r -t -g.
func (c *Client) Install(ctx context.Context, serial, apkPath string) error {
	remote := "/data/local/tmp/rein-install.apk"
	if err := c.Push(ctx, serial, apkPath, remote, 0o644); err != nil {
		return err
	}
	res, err := c.Shell(ctx, serial, "pm install -r -t -g "+remote+"; rm -f "+remote)
	if err != nil {
		return err
	}
	if !strings.Contains(res.Stdout, "Success") {
		return fmt.Errorf("adb: install %s: %s", apkPath, strings.TrimSpace(res.Stdout+res.Stderr))
	}
	return nil
}
