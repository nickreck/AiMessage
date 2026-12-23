package cloudsync

import (
	"errors"
	"testing"

	"github.com/nickreck/guild/internal/cloud/wire"
)

func TestResultOfRunKeepsWhatItStarted(t *testing.T) {
	for _, c := range []struct {
		name   string
		workID string
		err    error
		want   wire.CommandResult
	}{
		{"done", "s1,s2", nil, wire.CommandResult{Status: wire.StatusDone, WorkID: "s1,s2"}},
		{"failed after the first", "s1", errors.New("grok could not start"),
			wire.CommandResult{Status: wire.StatusFailed, Message: "grok could not start", WorkID: "s1"}},
		{"refused", "", Reject(errors.New("closed")), wire.CommandResult{Status: wire.StatusRejected, Message: "closed"}},
	} {
		if got := resultOfRun(c.workID, c.err); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
