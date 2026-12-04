package tools

import (
	"testing"
)

func TestRejectsPathEscape(t *testing.T) {
	if _, err := safeFile("/work", "../secret"); err == nil {
		t.Fatal("accepted escape")
	}
	if _, err := safeFile("/work", "/work/src/main.go"); err != nil {
		t.Fatal(err)
	}
}
