// Package ipc listens and dials the daemon's Unix socket.
package ipc

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// MaxSocketPath is the longest usable Unix socket path in bytes (sun_path
// minus the trailing NUL): 103 on macOS/BSD, 107 on Linux and Windows.
func MaxSocketPath() int {
	if runtime.GOOS == "linux" || runtime.GOOS == "windows" {
		return 107
	}
	return 103
}

// CheckPath reports a clear error when path cannot be a Unix socket address.
func CheckPath(path string) error {
	if n := len(path); n > MaxSocketPath() {
		return fmt.Errorf("socket path is too long (%d bytes, limit %d): %s\nset a shorter GUILD_HOME (for example /tmp/guild)", n, MaxSocketPath(), path)
	}
	return nil
}

// Listen creates dir (0700) and a socket (0600), replacing a stale socket file.
func Listen(path string) (net.Listener, error) {
	if err := CheckPath(path); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// Windows has Unix sockets (10 1803 and later) but no Unix modes: the
	// folder's ACL, inherited from the user's profile, keeps others out.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, err
		}
	}
	if ln, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
		_ = ln.Close()
		return nil, os.ErrExist
	}
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			_ = l.Close()
			return nil, err
		}
	}
	return l, nil
}

// Dial connects to the socket.
func Dial(path string) (net.Conn, error) {
	if err := CheckPath(path); err != nil {
		return nil, err
	}
	return net.DialTimeout("unix", path, 2*time.Second)
}
