package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// agedInboxFile writes a file straight into the inbox with a modification
// time age in the past, so the quota sees it as the oldest.
func agedInboxFile(t *testing.T, in *Inbox, name string, size int, age time.Duration) string {
	t.Helper()
	if err := os.MkdirAll(in.Dir(), inboxDirMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(in.Dir(), name)
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), inboxFileMode); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

// inboxNames lists every entry of the inbox, temp files included.
func inboxNames(t *testing.T, in *Inbox) []string {
	t.Helper()
	entries, err := os.ReadDir(in.Dir())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

var errInjectedWrite = errors.New("injected write failure")

// A failed write of the new file must not cost the files the quota chose
// to delete for it: they go only once the new file is in place.
func TestInboxFailedWriteKeepsQuotaVictims(t *testing.T) {
	for _, tc := range []struct {
		name   string
		victim string
		save   func(*Inbox) (string, error)
	}{
		{"owner", "20260101-old.txt", func(in *Inbox) (string, error) {
			return in.Save(context.Background(), "20260102-new.txt", []byte("123456"))
		}},
		{"shared", "shared-old.txt", func(in *Inbox) (string, error) {
			return in.SaveShared(context.Background(), "new.txt", []byte("12"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := NewInbox(t.TempDir(), nil)
			in.MaxTotal = func() int64 { return 10 }
			victim := agedInboxFile(t, in, tc.victim, 2, time.Hour)
			agedInboxFile(t, in, "20260101-keep.txt", 6, 30*time.Minute)
			in.write = func(string, []byte, os.FileMode) error { return errInjectedWrite }

			if _, err := tc.save(in); !errors.Is(err, errInjectedWrite) {
				t.Fatalf("err = %v, want the injected write failure", err)
			}
			if _, err := os.Stat(victim); err != nil {
				t.Fatalf("quota victim deleted although the new file was never written: %v", err)
			}
			if names := inboxNames(t, in); len(names) != 2 {
				t.Fatalf("inbox = %v, want the two old files only", names)
			}

			in.write = writeAtomic
			path, err := tc.save(in)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(victim); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("quota victim kept after a successful save: %v", err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("new file missing: %v", err)
			}
		})
	}
}

// A real rename failure inside writeAtomic (the target name is taken by a
// directory created after freePath chose it) also keeps every old file and
// leaves no temp file behind.
func TestInboxRenameFailureKeepsQuotaVictims(t *testing.T) {
	in := NewInbox(t.TempDir(), nil)
	in.MaxTotal = func() int64 { return 10 }
	victim := agedInboxFile(t, in, "20260101-old.txt", 6, time.Hour)
	in.write = func(path string, data []byte, mode os.FileMode) error {
		if err := os.Mkdir(path, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(path, "occupied"), nil, 0o600); err != nil {
			return err
		}
		return writeAtomic(path, data, mode)
	}
	if _, err := in.Save(context.Background(), "20260102-new.txt", []byte("123456")); err == nil {
		t.Fatal("save succeeded although the rename target is a non-empty directory")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("quota victim deleted after a failed rename: %v", err)
	}
	for _, name := range inboxNames(t, in) {
		if strings.HasPrefix(name, ".") {
			t.Fatalf("temp file left behind: %s", name)
		}
	}
}
