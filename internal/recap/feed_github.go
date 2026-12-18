package recap

import "github.com/nickreck/aimessage/internal/status"

// PREventFor is the adapter for GitHub (gh pr view): the state GitHub reports
// becomes the neutral event "the code host showed this pull request as open,
// merged or closed". A state the app does not know (a draft marker, an empty
// value) is not an event.
func PREventFor(hostState string) (status.PREvent, bool) {
	switch status.ParsePRState(hostState) {
	case status.PROpen:
		return status.PREvent{Kind: status.PRSeenOpen}, true
	case status.PRMerged:
		return status.PREvent{Kind: status.PRSeenMerged}, true
	case status.PRClosed:
		return status.PREvent{Kind: status.PRSeenClosed}, true
	}
	return status.PREvent{}, false
}
