//go:build windows

package engine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// conPTY is a Windows pseudoconsole (Windows 10 1809 or later): the child
// reads and writes a console, and we see VT sequences on two pipes.
type conPTY struct {
	hpc   windows.Handle
	in    *os.File // we write the child's input here
	out   *os.File // we read the child's output here
	close sync.Once
}

func (c *conPTY) Read(b []byte) (int, error)  { return c.out.Read(b) }
func (c *conPTY) Write(b []byte) (int, error) { return c.in.Write(b) }

func (c *conPTY) Resize(cols, rows int) error {
	return windows.ResizePseudoConsole(c.hpc, windows.Coord{X: int16(cols), Y: int16(rows)})
}

// Close closes the pseudoconsole first: that is what ends the output pipe, and
// it must happen while the read loop is still draining it.
func (c *conPTY) Close() error {
	c.close.Do(func() {
		_ = c.in.Close()
		windows.ClosePseudoConsole(c.hpc)
		_ = c.out.Close()
	})
	return nil
}

// startTerminal runs argv on a new pseudoconsole.
func startTerminal(argv []string, dir string, env []string, cols, rows int) (terminal, *os.Process, func() int, error) {
	if len(argv) == 0 {
		return nil, nil, nil, errors.New("no command")
	}
	app, args, err := resolveCommand(argv)
	if err != nil {
		return nil, nil, nil, err
	}

	var inR, inW, outR, outW windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, nil, nil, err
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		return nil, nil, nil, err
	}
	var hpc windows.Handle
	err = windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, inR, outW, 0, &hpc)
	// The pseudoconsole holds its own copies of the child's ends.
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)
	if err != nil {
		windows.CloseHandle(inW)
		windows.CloseHandle(outR)
		return nil, nil, nil, err
	}
	c := &conPTY{hpc: hpc, in: os.NewFile(uintptr(inW), "conpty-in"), out: os.NewFile(uintptr(outR), "conpty-out")}

	proc, err := createProcess(hpc, app, args, dir, env)
	if err != nil {
		_ = c.Close()
		return nil, nil, nil, err
	}
	wait := func() int {
		st, err := proc.Wait()
		if err != nil || st == nil {
			return 1
		}
		return st.ExitCode()
	}
	return c, proc, wait, nil
}

// resolveCommand finds the program to start. A batch file (npm installs
// claude.cmd, for example) cannot be started directly, so it runs under cmd.exe.
func resolveCommand(argv []string) (string, []string, error) {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return "", nil, err
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			comspec = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
		}
		return comspec, append([]string{comspec, "/d", "/c", path}, argv[1:]...), nil
	}
	return path, append([]string{path}, argv[1:]...), nil
}

func createProcess(hpc windows.Handle, app string, args []string, dir string, env []string) (*os.Process, error) {
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// The attribute's value is the HPCON itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&hpc)), unsafe.Sizeof(hpc)); err != nil {
		return nil, err
	}
	si := &windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(*si))
	// Without this a child of a daemon whose own handles are redirected would
	// inherit those instead of the pseudoconsole.
	si.Flags |= windows.STARTF_USESTDHANDLES

	app16, err := windows.UTF16PtrFromString(app)
	if err != nil {
		return nil, err
	}
	cmdline16, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return nil, err
	}
	var dir16 *uint16
	if dir != "" {
		if dir16, err = windows.UTF16PtrFromString(dir); err != nil {
			return nil, err
		}
	}
	var envBlock *uint16
	if env != nil {
		envBlock = environmentBlock(env)
	}
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(app16, cmdline16, nil, nil, false, flags, envBlock, dir16, &si.StartupInfo, &pi); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process) // held until FindProcess has its own handle, so the pid cannot be reused
	return os.FindProcess(int(pi.ProcessId))
}

// environmentBlock builds the NUL-separated, double-NUL-terminated UTF-16
// block CreateProcess wants, sorted case-insensitively as Windows expects,
// keeping the last value of a repeated name.
func environmentBlock(env []string) *uint16 {
	seen := map[string]int{}
	var list []string
	for _, kv := range env {
		if kv == "" {
			continue
		}
		name := kv
		if i := strings.Index(kv[1:], "="); i >= 0 { // a leading '=' belongs to the name (=C:=C:\)
			name = kv[:i+1]
		}
		key := strings.ToUpper(name)
		if j, ok := seen[key]; ok {
			list[j] = kv
			continue
		}
		seen[key] = len(list)
		list = append(list, kv)
	}
	sort.SliceStable(list, func(a, b int) bool { return strings.ToUpper(list[a]) < strings.ToUpper(list[b]) })
	var block []uint16
	for _, kv := range list {
		block = append(block, utf16.Encode([]rune(kv))...)
		block = append(block, 0)
	}
	block = append(block, 0)
	if len(list) == 0 {
		block = append(block, 0)
	}
	return &block[0]
}
