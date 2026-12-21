package store

import (
	"errors"
	"testing"
	"time"
)

func TestRemoteDevices(t *testing.T) {
	s := openTest(t)
	at := time.UnixMilli(1_700_000_000_000)
	a, err := s.AddRemoteDevice("Phone A", "octocat", "hash-a", at)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == "" || a.Name != "Phone A" || a.GitHubLogin != "octocat" || !a.CreatedAt.Equal(at) || a.LastSeenAt != nil || a.RevokedAt != nil {
		t.Fatalf("added %+v", a)
	}
	b, err := s.AddRemoteDevice("Phone B", "octocat", "hash-b", at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRemoteDevice("Copy", "octocat", "hash-a", at); err == nil {
		t.Fatal("a second device with the same token hash was added")
	}

	got, err := s.RemoteDeviceByToken("hash-a")
	if err != nil || got.ID != a.ID {
		t.Fatalf("by token: %+v, %v", got, err)
	}
	if _, err := s.RemoteDeviceByToken("hash-x"); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("unknown token: %v", err)
	}

	seen := at.Add(time.Hour)
	if err := s.TouchRemoteDevice(a.ID, seen); err != nil {
		t.Fatal(err)
	}
	list, err := s.RemoteDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID {
		t.Fatalf("list, want newest first: %+v", list)
	}
	if list[1].LastSeenAt == nil || !list[1].LastSeenAt.Equal(seen) {
		t.Fatalf("last seen %v", list[1].LastSeenAt)
	}

	if err := s.RevokeRemoteDevice(a.ID, seen); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeRemoteDevice(a.ID, seen); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("revoking twice: %v", err)
	}
	if err := s.RevokeRemoteDevice("nope", seen); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("revoking an unknown device: %v", err)
	}
	if _, err := s.RemoteDeviceByToken("hash-a"); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("revoked device still found by token: %v", err)
	}
	list, _ = s.RemoteDevices()
	if len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("list after revoke: %+v", list)
	}
	var revoked int64
	if err := s.DB.QueryRow(`SELECT revoked_at FROM remote_devices WHERE id = ?`, a.ID).Scan(&revoked); err != nil || revoked != seen.UnixMilli() {
		t.Fatalf("revoked row kept with its time: %d, %v", revoked, err)
	}
}
