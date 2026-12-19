package cli

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/frames"
	"github.com/nickreck/aimessage/internal/ipc"
	"github.com/nickreck/aimessage/internal/paths"
)

// defaultDetach is Ctrl-\, the keymap's default "back" binding.
const defaultDetach = 0x1c

// detachKeyFor reads the detach key from the keymap's "back" action (the Mac
// app's Back to list binding). A raw terminal can only deliver control
// characters, so the first ctrl+KEY binding wins; with none it is Ctrl-\. It
// returns the byte and a label for banners.
func detachKeyFor(keymap map[string][]string) (byte, string) {
	for _, binding := range keymap["back"] {
		mods, key, ok := strings.Cut(strings.ToLower(strings.TrimSpace(binding)), "+")
		if !ok || mods != "ctrl" || len(key) != 1 {
			continue
		}
		c := key[0]
		switch {
		case c >= 'a' && c <= 'z':
			return c - 'a' + 1, "Ctrl-" + strings.ToUpper(key)
		case c >= '[' && c <= '_': // [ \ ] ^ _ are 0x1b to 0x1f
			return c - '@', "Ctrl-" + key
		}
	}
	return defaultDetach, "Ctrl-\\"
}

// detachKeyFromSettings is the detach key of the effective keymap: the key_style preset with the
// stored keymap overrides over it.
func detachKeyFromSettings(keyStyle string, overrides map[string][]string) (byte, string) {
	return detachKeyFor(config.EffectiveKeymapFor(keyStyle, overrides))
}

// loadDetachKey asks the daemon for the key style and keymap overrides; any failure means the default.
func loadDetachKey() (byte, string) {
	var cfg struct {
		Keymap   map[string][]string `json:"keymap"`
		KeyStyle string              `json:"key_style"`
	}
	if err := client.Do(http.MethodGet, "/v1/settings", nil, &cfg); err != nil {
		return defaultDetach, "Ctrl-\\"
	}
	return detachKeyFromSettings(cfg.KeyStyle, cfg.Keymap)
}

// attach connects this terminal to a session or helper PTY until the process
// exits or the user presses the keymap's detach key (Ctrl-\ by default).
func attach(path string) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return fmt.Errorf("attach needs a terminal")
	}
	conn, err := ipc.Dial(paths.Socket())
	if err != nil {
		return err
	}
	defer conn.Close()
	req := "GET " + path + " HTTP/1.1\r\nHost: aimessage\r\nUpgrade: aimessage-terminal\r\nConnection: Upgrade\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		return err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("attach: %s", strings.TrimSpace(errorText(body, resp.Status)))
	}

	detachKey, detachLabel := loadDetachKey()
	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() {
		_ = term.Restore(fd, old)
	}()

	send := make(chan [2]any, 64)
	go func() {
		for f := range send {
			_ = frames.Write(conn, f[0].(byte), f[1].([]byte))
		}
	}()
	resize := func() {
		if cols, rows, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
			send <- [2]any{byte('R'), frames.ResizePayload(cols, rows)}
		}
	}
	resize()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	go func() {
		for range winch {
			resize()
		}
	}()

	// A separate handle is pollable, so closing it ends the reader below
	// instead of leaving it to swallow the next line typed into the shell.
	input, err := os.OpenFile("/dev/tty", os.O_RDONLY, 0)
	if err != nil {
		input = os.Stdin
	} else {
		defer input.Close()
	}
	detached := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := input.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				if i := indexByte(chunk, detachKey); i >= 0 {
					if i > 0 {
						send <- [2]any{byte('I'), append([]byte(nil), chunk[:i]...)}
					}
					close(detached)
					return
				}
				send <- [2]any{byte('I'), append([]byte(nil), chunk...)}
			}
			if err != nil {
				return
			}
		}
	}()

	result := make(chan error, 1)
	first := true
	go func() {
		for {
			typ, payload, err := frames.Read(br)
			if err != nil {
				result <- nil
				return
			}
			switch typ {
			case 'S':
				_, _ = os.Stdout.WriteString("\x1b[H\x1b[2J")
				_, _ = os.Stdout.Write(payload)
				if first {
					first = false
					_, rows, _ := term.GetSize(int(os.Stdout.Fd()))
					fmt.Fprintf(os.Stdout, "\x1b7\x1b[%d;1H\x1b[2m[%s detaches]\x1b[0m\x1b8", max(rows, 1), detachLabel)
				}
			case 'O':
				_, _ = os.Stdout.Write(payload)
			case 'X':
				code, _ := frames.ParseExit(payload)
				result <- exitError(code)
				return
			}
		}
	}()

	select {
	case <-detached:
		_ = term.Restore(fd, old)
		fmt.Printf("\r\n[detached with %s; the session keeps running]\r\n", detachLabel)
		return nil
	case err := <-result:
		_ = term.Restore(fd, old)
		if err != nil {
			fmt.Printf("\r\n[%v]\r\n", err)
		} else {
			fmt.Print("\r\n[connection closed]\r\n")
		}
		return nil
	}
}

type exitError int

func (e exitError) Error() string { return fmt.Sprintf("process exited with code %d", int(e)) }

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

func errorText(body []byte, fallback string) string {
	s := string(body)
	if i := strings.Index(s, `"error":"`); i >= 0 {
		s = s[i+9:]
		if j := strings.Index(s, `"`); j >= 0 {
			return s[:j]
		}
	}
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
