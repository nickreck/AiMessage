package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestAdd(t *testing.T) {
	tests := []struct {
		name    string
		inputs  []string
		want    []string
		wantErr bool
	}{
		{name: "one item", inputs: []string{"buy milk"}, want: []string{"buy milk"}},
		{name: "keeps order", inputs: []string{"a", "b", "c"}, want: []string{"a", "b", "c"}},
		{name: "trims whitespace", inputs: []string{"  padded  "}, want: []string{"padded"}},
		{name: "empty rejected", inputs: []string{""}, want: nil, wantErr: true},
		{name: "blank rejected", inputs: []string{"   "}, want: nil, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var l List
			var gotErr bool
			for _, in := range tt.inputs {
				if err := l.Add(in); err != nil {
					gotErr = true
				}
			}
			if gotErr != tt.wantErr {
				t.Fatalf("error = %v, want error %v", gotErr, tt.wantErr)
			}
			items := l.Items()
			if len(items) != len(tt.want) {
				t.Fatalf("got %d items, want %d", len(items), len(tt.want))
			}
			for i, it := range items {
				if it.Text != tt.want[i] || it.Done {
					t.Errorf("item %d = %+v, want text %q not done", i, it, tt.want[i])
				}
			}
		})
	}
}

func TestDone(t *testing.T) {
	tests := []struct {
		name    string
		n       int
		wantErr error
		wantIdx int // 0-based index expected to be done, -1 for none
	}{
		{name: "first", n: 1, wantIdx: 0},
		{name: "last", n: 3, wantIdx: 2},
		{name: "zero", n: 0, wantErr: ErrNoSuchItem, wantIdx: -1},
		{name: "negative", n: -1, wantErr: ErrNoSuchItem, wantIdx: -1},
		{name: "past end", n: 4, wantErr: ErrNoSuchItem, wantIdx: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var l List
			for _, s := range []string{"a", "b", "c"} {
				if err := l.Add(s); err != nil {
					t.Fatal(err)
				}
			}
			err := l.Done(tt.n)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for i, it := range l.Items() {
				if it.Done != (i == tt.wantIdx) {
					t.Errorf("item %d done = %v, want %v", i, it.Done, i == tt.wantIdx)
				}
			}
		})
	}
}

func TestDoneOnEmptyList(t *testing.T) {
	var l List
	if err := l.Done(1); !errors.Is(err, ErrNoSuchItem) {
		t.Fatalf("error = %v, want ErrNoSuchItem", err)
	}
}

func TestItemsIsACopy(t *testing.T) {
	var l List
	if err := l.Add("a"); err != nil {
		t.Fatal(err)
	}
	items := l.Items()
	items[0].Text = "changed"
	if got := l.Items()[0].Text; got != "a" {
		t.Fatalf("list changed through returned slice: %q", got)
	}
}

func TestFormat(t *testing.T) {
	tests := []struct {
		n    int
		item Item
		want string
	}{
		{1, Item{Text: "buy milk"}, "1. [ ] buy milk"},
		{2, Item{Text: "ship it", Done: true}, "2. [x] ship it"},
	}
	for _, tt := range tests {
		if got := Format(tt.n, tt.item); got != tt.want {
			t.Errorf("Format(%d, %+v) = %q, want %q", tt.n, tt.item, got, tt.want)
		}
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{name: "no args", args: nil, wantCode: 2, wantErr: "usage:"},
		{name: "unknown command", args: []string{"nope"}, wantCode: 2, wantErr: `unknown command "nope"`},
		{name: "add", args: []string{"add", "buy", "milk"}, wantCode: 0, wantOut: "added\n"},
		{name: "add without text", args: []string{"add"}, wantCode: 2, wantErr: "missing text"},
		{name: "add blank text", args: []string{"add", "  "}, wantCode: 1, wantErr: "todo text is empty"},
		{name: "list is empty in a new run", args: []string{"list"}, wantCode: 0, wantOut: ""},
		{name: "done on empty list", args: []string{"done", "1"}, wantCode: 1, wantErr: "no such item"},
		{name: "done not a number", args: []string{"done", "x"}, wantCode: 2, wantErr: `"x" is not a number`},
		{name: "done missing number", args: []string{"done"}, wantCode: 2, wantErr: "want one item number"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(tt.args, &out, &errOut)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d (stderr %q)", code, tt.wantCode, errOut.String())
			}
			if out.String() != tt.wantOut {
				t.Errorf("stdout = %q, want %q", out.String(), tt.wantOut)
			}
			if tt.wantErr != "" && !strings.Contains(errOut.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tt.wantErr)
			}
		})
	}
}
