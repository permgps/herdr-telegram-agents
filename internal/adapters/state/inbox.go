package state

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/permgps/herdr-telegram-agents/internal/domain"
)

// InboxDirName is the directory under the state dir holding the files
// operators send to topics.
const InboxDirName = "inbox"

// inboxDirMode and inboxFileMode keep attachments private to the user.
const (
	inboxDirMode  = 0o700
	inboxFileMode = 0o600
)

// defaultInboxMaxTotal is the total size the inbox keeps when MaxTotal is
// not set; it matches the default of domain.OptionInboxMaxTotalMB.
const defaultInboxMaxTotal = 500 << 20

// inboxSharedPrefix marks the files private recipients send. SaveShared
// adds it itself; owner names never start with it (domain.InboxFileName
// starts with a date).
const inboxSharedPrefix = "shared-"

// inboxSharedShare is the part of the total quota the shared files hold
// together: at most MaxTotal()/inboxSharedShare.
const inboxSharedShare = 4

// Inbox implements domain.InboxStore over STATE_DIR/inbox.
type Inbox struct {
	dir string
	log *slog.Logger
	now func() time.Time
	// MaxTotal is the most the inbox holds in bytes, read on every Save;
	// nil means defaultInboxMaxTotal.
	MaxTotal func() int64
	// write stores data at path; writeAtomic unless a test injects a
	// failure.
	write func(path string, data []byte, mode os.FileMode) error
	mu    sync.Mutex
}

var _ domain.InboxStore = (*Inbox)(nil)

// NewInbox returns the inbox rooted at stateDir/inbox; the directory is
// created on the first Save.
func NewInbox(stateDir string, log *slog.Logger) *Inbox {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Inbox{dir: filepath.Join(stateDir, InboxDirName), log: log, now: time.Now, write: writeAtomic}
}

// Dir returns the inbox directory.
func (i *Inbox) Dir() string { return i.dir }

// Save writes data as name inside the inbox (mode 0600, through a temp
// file and rename) and returns the absolute path. A name that is taken
// gets -2, -3 … before its extension. A name with a path separator or a
// ".." component is refused. Room is made from the oldest files, shared
// ones included, and only once the new file is in place: a failed write
// deletes nothing.
func (i *Inbox) Save(_ context.Context, name string, data []byte) (string, error) {
	return i.save(name, data, i.planRoom)
}

// SaveShared is Save for a file a private recipient sent: it is stored as
// shared-<name>, and room is made only from the oldest shared files, which
// together stay within a quarter of the total quota. The owner's files are
// never deleted for it.
func (i *Inbox) SaveShared(_ context.Context, name string, data []byte) (string, error) {
	if unsafeInboxName(name) {
		return "", fmt.Errorf("inbox: unsafe name %q", name)
	}
	return i.save(inboxSharedPrefix+name, data, i.planSharedRoom)
}

// unsafeInboxName reports a name with a path separator or a ".." component.
func unsafeInboxName(name string) bool {
	return name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || name == "." || name == ".."
}

// save decides which old files make room before it writes and deletes them
// only after the new file is in place, so a write that fails (disk error,
// rename failure) leaves every old file where it was. A victim that cannot
// be deleted afterwards leaves the inbox over quota until the next save.
func (i *Inbox) save(name string, data []byte, planRoom func(need int64) ([]inboxFile, error)) (string, error) {
	if unsafeInboxName(name) {
		return "", fmt.Errorf("inbox: unsafe name %q", name)
	}
	if err := os.MkdirAll(i.dir, inboxDirMode); err != nil {
		return "", fmt.Errorf("inbox: mkdir %s: %w", i.dir, err)
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	victims, err := planRoom(int64(len(data)))
	if err != nil {
		return "", err
	}
	path, err := i.freePath(name)
	if err != nil {
		return "", err
	}
	write := i.write
	if write == nil {
		write = writeAtomic
	}
	if err := write(path, data, inboxFileMode); err != nil {
		return "", fmt.Errorf("inbox: %w", err)
	}
	i.evict(victims)
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	i.log.Debug("inbox saved", slog.String("path", abs), slog.Int("bytes", len(data)))
	return abs, nil
}

// inboxFile is one regular file of the inbox.
type inboxFile struct {
	path   string
	size   int64
	mod    time.Time
	shared bool
}

// limit is the total quota in bytes.
func (i *Inbox) limit() int64 {
	if i.MaxTotal != nil {
		return i.MaxTotal()
	}
	return defaultInboxMaxTotal
}

// list returns the inbox's regular files, oldest first, and their total
// size. Temp files of a Save in flight (dot names) are left out.
func (i *Inbox) list() ([]inboxFile, int64, error) {
	entries, err := os.ReadDir(i.dir)
	if err != nil {
		return nil, 0, fmt.Errorf("inbox: list %s: %w", i.dir, err)
	}
	var files []inboxFile
	var total int64
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, inboxFile{filepath.Join(i.dir, e.Name()), info.Size(), info.ModTime(), strings.HasPrefix(e.Name(), inboxSharedPrefix)})
		total += info.Size()
	}
	sort.Slice(files, func(a, b int) bool { return files[a].mod.Before(files[b].mod) })
	return files, total, nil
}

// SharedQuota is the room the shared files hold together: a quarter of
// the total quota.
func (i *Inbox) SharedQuota() int64 {
	return i.limit() / inboxSharedShare
}

// planRoom picks the oldest files to delete so that need more bytes fit
// under the total quota, without deleting anything. A file larger than the
// whole quota is refused.
func (i *Inbox) planRoom(need int64) ([]inboxFile, error) {
	limit := i.limit()
	if need > limit {
		i.log.Warn("[FIX] inbox file exceeds the total quota", slog.Int64("bytes", need), slog.Int64("quota", limit))
		return nil, fmt.Errorf("inbox: %d bytes exceed the %d byte quota: %w", need, limit, domain.ErrFileTooBig)
	}
	files, total, err := i.list()
	if err != nil {
		return nil, err
	}
	var victims []inboxFile
	for _, f := range files {
		if total+need <= limit {
			break
		}
		victims = append(victims, f)
		total -= f.size
	}
	if total+need > limit {
		return nil, fmt.Errorf("inbox: no room for %d bytes under the %d byte quota: %w", need, limit, domain.ErrFileTooBig)
	}
	return victims, nil
}

// planSharedRoom picks the oldest shared files to delete so that need more
// bytes fit both under the shared quota (a quarter of the total) and under
// the total quota, without deleting anything. A file larger than the shared
// quota, or one that would need the owner's files deleted, is refused: the
// owner's files are never victims.
func (i *Inbox) planSharedRoom(need int64) ([]inboxFile, error) {
	limit := i.limit()
	quota := i.SharedQuota()
	if need > quota {
		i.log.Warn("[FIX] inbox shared file exceeds the shared quota", slog.Int64("bytes", need), slog.Int64("quota", quota))
		return nil, fmt.Errorf("inbox: %d bytes exceed the %d byte shared quota: %w", need, quota, domain.ErrFileTooBig)
	}
	files, total, err := i.list()
	if err != nil {
		return nil, err
	}
	var shared int64
	for _, f := range files {
		if f.shared {
			shared += f.size
		}
	}
	// Even with every shared file gone the owner's files leave no room:
	// refuse without deleting anything.
	if total-shared+need > limit {
		i.log.Warn("[FIX] inbox shared save refused", slog.Int64("bytes", need), slog.Int64("shared_total", shared), slog.Int64("quota", quota),
			slog.String("reason", "owner_files"))
		return nil, fmt.Errorf("inbox: no room for %d shared bytes under the %d byte quota: %w", need, limit, domain.ErrFileTooBig)
	}
	var victims []inboxFile
	for _, f := range files {
		if shared+need <= quota && total+need <= limit {
			break
		}
		if !f.shared {
			continue
		}
		victims = append(victims, f)
		shared -= f.size
		total -= f.size
	}
	if shared+need > quota || total+need > limit {
		i.log.Warn("[FIX] inbox shared save refused", slog.Int64("bytes", need), slog.Int64("shared_total", shared), slog.Int64("quota", quota),
			slog.String("reason", "no_room"))
		return nil, fmt.Errorf("inbox: no room for %d shared bytes under the %d byte shared quota: %w", need, quota, domain.ErrFileTooBig)
	}
	return victims, nil
}

// evict deletes the files a plan chose, after the new file is in place. A
// file that is already gone counts as deleted; one that cannot be deleted
// is logged and leaves the inbox over quota until a later save.
func (i *Inbox) evict(victims []inboxFile) {
	limit := i.limit()
	for _, f := range victims {
		if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			i.log.Warn("inbox delete failed, over quota until the next save", slog.String("file", filepath.Base(f.path)), slog.String("err", err.Error()))
			continue
		}
		msg := "[FIX] inbox quota: oldest file deleted"
		if f.shared {
			msg = "[FIX] inbox shared quota: oldest shared file deleted"
		}
		i.log.Info(msg, slog.String("file", filepath.Base(f.path)), slog.Int64("bytes", f.size), slog.Int64("quota", limit))
	}
}

// freePath returns dir/name, or dir/name-N.ext for the first N from 2 that
// does not exist yet.
func (i *Inbox) freePath(name string) (string, error) {
	path := filepath.Join(i.dir, name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 2; ; n++ {
		_, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", fmt.Errorf("inbox: stat %s: %w", path, err)
		}
		if n > 1000 {
			return "", fmt.Errorf("inbox: no free name for %q", name)
		}
		path = filepath.Join(i.dir, stem+"-"+strconv.Itoa(n)+ext)
	}
}

// Sweep deletes regular files in the inbox whose modification time is
// older than olderThan and returns how many went. Subdirectories and
// temp files of a Save in flight are left alone; a missing inbox counts
// as empty.
func (i *Inbox) Sweep(ctx context.Context, olderThan time.Duration) (int, error) {
	entries, err := os.ReadDir(i.dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("inbox: list %s: %w", i.dir, err)
	}
	cutoff := i.now().Add(-olderThan)
	deleted := 0
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		path := filepath.Join(i.dir, e.Name())
		if err := os.Remove(path); err != nil {
			i.log.Warn("inbox delete failed", slog.String("path", path), slog.String("err", err.Error()))
			continue
		}
		deleted++
		i.log.Debug("inbox deleted", slog.String("path", path), slog.Int64("age_h", int64(i.now().Sub(info.ModTime()).Hours())))
	}
	i.log.Info("inbox sweep", slog.Int("deleted", deleted), slog.Int("kept", len(entries)-deleted), slog.Int64("older_than_h", int64(olderThan.Hours())))
	return deleted, nil
}
