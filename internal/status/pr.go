package status

import "strings"

// PRState is where a pull request is, in the app's own words. The values are
// what is stored and sent on the wire.
type PRState string

const (
	PRNone   PRState = ""
	PROpen   PRState = "OPEN"
	PRMerged PRState = "MERGED"
	PRClosed PRState = "CLOSED"
)

// ParsePRState reads a stored or reported value, ignoring case. An unknown value is PRNone.
func ParsePRState(s string) PRState {
	switch PRState(strings.ToUpper(strings.TrimSpace(s))) {
	case PROpen:
		return PROpen
	case PRMerged:
		return PRMerged
	case PRClosed:
		return PRClosed
	}
	return PRNone
}

// Known reports whether the state is one of the three real states.
func (s PRState) Known() bool { return s == PROpen || s == PRMerged || s == PRClosed }

// PRKind names one thing that can happen to a pull request.
type PRKind string

const (
	// PRCreated: the app opened the pull request.
	PRCreated PRKind = "created"
	// PRSeenOpen, PRSeenMerged and PRSeenClosed: the code host reported that state.
	PRSeenOpen   PRKind = "seen-open"
	PRSeenMerged PRKind = "seen-merged"
	PRSeenClosed PRKind = "seen-closed"
	// PRMergedHere: the app's own merge call succeeded.
	PRMergedHere PRKind = "merged-here"
)

// PREvent is one input to the pull request machine.
type PREvent struct{ Kind PRKind }

// PRTransition is what an event did.
type PRTransition struct {
	From, To PRState
	// Ended is true when the pull request just finished (merged or closed) while
	// the app was following it, so the session that owns it may close.
	Ended bool
	// Rejected is true when the event is not allowed in From; To is From.
	Rejected bool
	Reason   string
}

// ApplyPR feeds one event to the pull request machine.
func ApplyPR(from PRState, ev PREvent) PRTransition {
	tr := PRTransition{From: from, To: from}
	set := func(to PRState, ended bool) PRTransition {
		tr.To, tr.Ended = to, ended
		return tr
	}
	reject := func(why string) PRTransition {
		tr.Rejected, tr.Reason = true, why
		return tr
	}
	switch from {
	case PRNone:
		switch ev.Kind {
		case PRCreated, PRSeenOpen:
			return set(PROpen, false)
		case PRSeenMerged:
			return set(PRMerged, false) // first seen already merged: history
		case PRSeenClosed:
			return set(PRClosed, false)
		case PRMergedHere:
			return set(PRMerged, true)
		}
	case PROpen:
		switch ev.Kind {
		case PRCreated, PRSeenOpen:
			return set(PROpen, false)
		case PRSeenMerged, PRMergedHere:
			return set(PRMerged, true)
		case PRSeenClosed:
			return set(PRClosed, true)
		}
	case PRClosed:
		switch ev.Kind {
		case PRCreated, PRSeenOpen:
			return set(PROpen, false) // reopened
		case PRSeenClosed:
			return set(PRClosed, false)
		case PRSeenMerged, PRMergedHere:
			return reject("a closed pull request cannot be merged")
		}
	case PRMerged:
		switch ev.Kind {
		case PRSeenMerged, PRMergedHere:
			return set(PRMerged, false)
		case PRCreated, PRSeenOpen, PRSeenClosed:
			return reject("a merged pull request does not reopen or close")
		}
	}
	return reject("unknown event or state")
}
