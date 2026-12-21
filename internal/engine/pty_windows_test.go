//go:build windows

package engine

import (
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func readBlock(p *uint16) []string {
	var out []string
	for {
		s := windows.UTF16PtrToString(p)
		if s == "" {
			return out
		}
		out = append(out, s)
		p = (*uint16)(unsafe.Add(unsafe.Pointer(p), (len(windows.StringToUTF16(s)))*2))
	}
}

func TestEnvironmentBlockSortsAndKeepsLastValue(t *testing.T) {
	got := readBlock(environmentBlock([]string{"b=1", "A=2", "Path=x", "PATH=y", "=C:=C:\\"}))
	want := []string{"=C:=C:\\", "A=2", "b=1", "PATH=y"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("block = %q, want %q", got, want)
	}
}

func TestResolveCommandRunsBatchFilesUnderCmd(t *testing.T) {
	app, args, err := resolveCommand([]string{"cmd.exe", "/c", "echo"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(args[0], app) || !strings.HasSuffix(strings.ToLower(app), "cmd.exe") {
		t.Fatalf("app %q, args %q", app, args)
	}
}
