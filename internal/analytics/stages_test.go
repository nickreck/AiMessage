package analytics

import (
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/store"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
func mins(m int) time.Duration {
	return time.Duration(m) * time.Minute
}
func tp(t time.Time) *time.Time { return &t }

func phaseE(id int64, min int, to string) store.WorkEntry {
	return store.WorkEntry{ID: id, At: at(min), Kind: "phase", Data: map[string]any{"to": to}}
}

func TestStageTimeline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []store.WorkEntry
		end     int
		want    Stages
	}{
		{name: "no entries is all planning", end: 60, want: Stages{Planning: mins(60)}},
		{name: "plain build and verify", end: 100, entries: []store.WorkEntry{
			phaseE(1, 20, "implementing"), phaseE(2, 80, "verifying"), phaseE(3, 90, "done")},
			want: Stages{Planning: mins(20 + 10), Building: mins(60), Checking: mins(10)}},
		{name: "question wins over building", end: 100, entries: []store.WorkEntry{
			phaseE(1, 10, "implementing"),
			{ID: 2, At: at(30), Kind: "owner_question", ResolvedAt: tp(at(50))},
			phaseE(3, 100, "done")},
			want: Stages{Planning: mins(10), Building: mins(70), WaitingOnYou: mins(20)}},
		{name: "overlapping questions count once", end: 60, entries: []store.WorkEntry{
			{ID: 1, At: at(10), Kind: "owner_question", ResolvedAt: tp(at(40))},
			{ID: 2, At: at(30), Kind: "owner_question", ResolvedAt: tp(at(50))}},
			want: Stages{Planning: mins(20), WaitingOnYou: mins(40)}},
		{name: "open question runs to the end", end: 60, entries: []store.WorkEntry{
			{ID: 1, At: at(45), Kind: "owner_question"}},
			want: Stages{Planning: mins(45), WaitingOnYou: mins(15)}},
		{name: "approval ends at the approval entry", end: 60, entries: []store.WorkEntry{
			{ID: 1, At: at(10), Kind: "approval_request"},
			{ID: 2, At: at(25), Kind: "approval", ReplyTo: 1}},
			want: Stages{Planning: mins(45), AwaitingApproval: mins(15)}},
		{name: "question beats approval, no double count", end: 60, entries: []store.WorkEntry{
			{ID: 1, At: at(10), Kind: "approval_request"},
			{ID: 2, At: at(20), Kind: "owner_question", ResolvedAt: tp(at(30))},
			{ID: 3, At: at(40), Kind: "approval", ReplyTo: 1}},
			want: Stages{Planning: mins(30), WaitingOnYou: mins(10), AwaitingApproval: mins(20)}},
		{name: "review beats building, approval beats review", end: 100, entries: []store.WorkEntry{
			phaseE(1, 0, "implementing"),
			{ID: 2, At: at(20), Kind: "review_requested", Data: map[string]any{"piece": "a", "round": 1}},
			{ID: 3, At: at(50), Kind: "review", Data: map[string]any{"piece": "a", "round": 1}},
			{ID: 4, At: at(30), Kind: "approval_request"},
			{ID: 5, At: at(40), Kind: "approval", ReplyTo: 4}},
			want: Stages{Building: mins(20 + 50), Checking: mins(20), AwaitingApproval: mins(10)}},
		{name: "two reviews in parallel", end: 60, entries: []store.WorkEntry{
			{ID: 1, At: at(10), Kind: "review_requested", Data: map[string]any{"piece": "a", "round": 1}},
			{ID: 2, At: at(20), Kind: "review_requested", Data: map[string]any{"piece": "b", "round": 1}},
			{ID: 3, At: at(30), Kind: "review", Data: map[string]any{"piece": "a", "round": 1}},
			{ID: 4, At: at(40), Kind: "review", Data: map[string]any{"piece": "b", "round": 1}}},
			want: Stages{Planning: mins(30), Checking: mins(30)}},
		{name: "a second round opens again and the whole-change review is its own key", end: 90, entries: []store.WorkEntry{
			{ID: 1, At: at(0), Kind: "review_requested", Data: map[string]any{"piece": "a", "round": 1}},
			{ID: 2, At: at(10), Kind: "review", Data: map[string]any{"piece": "a", "round": 1}},
			{ID: 3, At: at(30), Kind: "review_requested", Data: map[string]any{"piece": "a", "round": 2}},
			{ID: 4, At: at(40), Kind: "review", Data: map[string]any{"piece": "a", "round": 2}},
			{ID: 5, At: at(60), Kind: "review_requested", Data: map[string]any{"piece": "", "integration": true, "round": 1}},
			{ID: 6, At: at(70), Kind: "review", Data: map[string]any{"piece": "", "integration": true, "round": 1}}},
			want: Stages{Planning: mins(60), Checking: mins(30)}},
		{name: "a piece in progress is building without phase entries", end: 60, entries: []store.WorkEntry{
			{ID: 1, At: at(10), Kind: "piece_started", Data: map[string]any{"piece": "a"}},
			{ID: 2, At: at(40), Kind: "piece_merged", Data: map[string]any{"piece": "a"}}},
			want: Stages{Planning: mins(30), Building: mins(30)}},
		{name: "unfinished review and piece run to the end", end: 60, entries: []store.WorkEntry{
			{ID: 1, At: at(10), Kind: "piece_started", Data: map[string]any{"piece": "a"}},
			{ID: 2, At: at(40), Kind: "review_requested", Data: map[string]any{"piece": "a", "round": 1}}},
			want: Stages{Planning: mins(10), Building: mins(30), Checking: mins(20)}},
		{name: "entries before creation and after the end are clipped", end: 30, entries: []store.WorkEntry{
			{ID: 1, At: at(-20), Kind: "owner_question", ResolvedAt: tp(at(5))},
			{ID: 2, At: at(20), Kind: "owner_question", ResolvedAt: tp(at(80))}},
			want: Stages{WaitingOnYou: mins(15), Planning: mins(15)}},
		{name: "unsorted entries are fine", end: 40, entries: []store.WorkEntry{
			phaseE(3, 30, "verifying"), phaseE(1, 10, "implementing")},
			want: Stages{Planning: mins(10), Building: mins(20), Checking: mins(10)}},
		{name: "pause entries without a phase are ignored", end: 20, entries: []store.WorkEntry{
			{ID: 1, At: at(5), Kind: "phase", Data: map[string]any{"paused": true}}},
			want: Stages{Planning: mins(20)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := StageTimeline(tc.entries, t0, at(tc.end))
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
			if got.Total() != mins(tc.end) {
				t.Fatalf("stages sum to %v, lead time is %v", got.Total(), mins(tc.end))
			}
		})
	}
}

func TestStageTimelineEmptyWindow(t *testing.T) {
	if got := StageTimeline(nil, t0, t0); got != (Stages{}) {
		t.Fatalf("%+v", got)
	}
	if got := StageTimeline(nil, at(5), t0); got != (Stages{}) {
		t.Fatalf("%+v", got)
	}
}
