package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/store"
)

func TestPrintMeetings(t *testing.T) {
	var b strings.Builder
	ms := []store.Meeting{{ID: "m1", Title: "Standup", Start: time.Date(2026, 1, 2, 9, 0, 0, 0, time.Local), End: time.Date(2026, 1, 2, 9, 30, 0, 0, time.Local)}}
	if err := printMeetings(&b, ms); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Standup") || !strings.Contains(b.String(), "2026-01-02 09:00") || strings.Contains(b.String(), "{") {
		t.Fatal(b.String())
	}
}
