// Package review tracks per-directory file changes since the last accepted
// baseline. Each directory has a single owner goroutine through which every
// read, write, git operation and lifecycle hook is serialized.
package review

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/files"
	"github.com/kheesu/tether/server/node/store"
	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

const (
	modeGit      = "git"
	modeSnapshot = "snapshot"
	// whole reads a file whole.
	whole = math.MaxInt64
)

// notifyDebounce coalesces FileChange tool completions in the same directory.
var notifyDebounce = 300 * time.Millisecond

var errClosed = connect.NewError(connect.CodeUnavailable, l10n.T("The review engine is closed"))

// Manager owns the per-directory review actors of a node.
type Manager struct {
	store   *store.Store
	blobs   *blobStore
	publish func(*nodev1.Event)
	// place gives the target a workspace's files are on.
	place func(workspace string) (target.Target, error)

	mu     sync.Mutex
	dirs   map[string]*dirActor
	closed bool
}

// NewManager creates a review Manager backed by st and blobsDir; place
// gives the target of a workspace's directory.
func NewManager(st *store.Store, blobsDir string, publish func(*nodev1.Event), place func(workspace string) (target.Target, error)) *Manager {
	return &Manager{
		store:   st,
		blobs:   &blobStore{dir: blobsDir},
		publish: publish,
		place:   place,
		dirs:    make(map[string]*dirActor),
	}
}

// Close stops the directories' owners, waiting for the requests they serve.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	actors := slices.Collect(maps.Values(m.dirs))
	m.mu.Unlock()
	for _, a := range actors {
		close(a.quit)
		<-a.stopped
	}
}

// actor is the owner of dir, the directory of workspace. A directory on
// another machine is told apart from the same path on this one.
func (m *Manager) actor(workspace, dir string) (*dirActor, error) {
	t, err := m.place(workspace)
	if err != nil {
		return nil, err
	}
	clean := filepath.Clean(dir)
	key := filepath.ToSlash(clean)
	if _, local := t.(target.Local); !local {
		key = t.ID() + ":" + key
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errClosed
	}
	a := m.dirs[key]
	if a == nil {
		a = &dirActor{
			mgr:     m,
			t:       t,
			dir:     clean,
			key:     key,
			cmds:    make(chan func()),
			quit:    make(chan struct{}),
			stopped: make(chan struct{}),
			lastFP:  fingerprint(nodev1.ReviewAvailability_REVIEW_AVAILABILITY_AVAILABLE, false, ""),
		}
		m.dirs[key] = a
		go a.run()
	}
	return a, nil
}

type result[T any] struct {
	v   T
	err error
}

// call runs f on the owner of dir, the directory of workspace, once the
// baseline is prepared, and gives what f gives. f's result comes back through
// a channel of its own, so a caller that stops waiting shares nothing with f.
func call[T any](ctx context.Context, m *Manager, workspace, dir string, f func(*dirActor, context.Context) (T, error)) (T, error) {
	var zero T
	a, err := m.actor(workspace, dir)
	if err != nil {
		return zero, err
	}
	ctx = target.WithContext(ctx, a.t)
	done := make(chan result[T], 1)
	cmd := func() {
		a.workspace = workspace
		var r result[T]
		if r.err = a.prepare(ctx); r.err == nil {
			r.v, r.err = f(a, ctx)
		}
		done <- r
	}
	select {
	case a.cmds <- cmd:
	case <-a.stopped:
		return zero, errClosed
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// GetReview returns the pending review summary for workspace at dir.
func (m *Manager) GetReview(ctx context.Context, workspace, dir string) (*nodev1.Review, error) {
	return call(ctx, m, workspace, dir, (*dirActor).computeReview)
}

// GetReviewFile returns both the baseline and current disk text of path.
func (m *Manager) GetReviewFile(ctx context.Context, workspace, dir, filePath string) (*nodev1.GetReviewFileResponse, error) {
	rel, err := resolveFile(dir, filePath)
	if err != nil {
		return nil, err
	}
	return call(ctx, m, workspace, dir, func(a *dirActor, ctx context.Context) (*nodev1.GetReviewFileResponse, error) {
		return a.getReviewFile(ctx, rel)
	})
}

// AcceptFiles makes the disk state of paths (or every pending file when empty)
// their new baseline.
func (m *Manager) AcceptFiles(ctx context.Context, workspace, dir string, paths []string) (*nodev1.Review, error) {
	rels, err := resolveFiles(dir, paths)
	if err != nil {
		return nil, err
	}
	return call(ctx, m, workspace, dir, func(a *dirActor, ctx context.Context) (*nodev1.Review, error) {
		return a.acceptFiles(ctx, rels)
	})
}

// RejectFiles restores paths (or every pending file when empty) to their
// baseline state, removing newly created files.
func (m *Manager) RejectFiles(ctx context.Context, workspace, dir string, paths []string) (*nodev1.Review, error) {
	rels, err := resolveFiles(dir, paths)
	if err != nil {
		return nil, err
	}
	return call(ctx, m, workspace, dir, func(a *dirActor, ctx context.Context) (*nodev1.Review, error) {
		return a.rejectFiles(ctx, rels)
	})
}

// SetReviewBase sets one file's baseline text after verifying expectedBaseSHA.
func (m *Manager) SetReviewBase(ctx context.Context, workspace, dir, filePath, baseText, expectedBaseSHA string) (*nodev1.SetReviewBaseResponse, error) {
	rel, err := resolveFile(dir, filePath)
	if err != nil {
		return nil, err
	}
	return call(ctx, m, workspace, dir, func(a *dirActor, ctx context.Context) (*nodev1.SetReviewBaseResponse, error) {
		return a.setReviewBase(ctx, rel, baseText, expectedBaseSHA)
	})
}

// ResetReview rebuilds the directory's baseline from the current disk state.
func (m *Manager) ResetReview(ctx context.Context, workspace, dir string) (*nodev1.Review, error) {
	return call(ctx, m, workspace, dir, (*dirActor).resetReview)
}

// WriteFile writes a file through the directory's owner. If the file matched
// its baseline before the write, its baseline moves to the new content so user
// edits do not appear as pending review.
func (m *Manager) WriteFile(ctx context.Context, workspace, dir, filePath, text, expectedSHA string, force bool) (*nodev1.WriteFileResponse, error) {
	rel, err := resolveFile(dir, filePath)
	if err != nil {
		return nil, err
	}
	return call(ctx, m, workspace, dir, func(a *dirActor, ctx context.Context) (*nodev1.WriteFileResponse, error) {
		return a.writeFile(ctx, rel, text, expectedSHA, force)
	})
}

// OnTurnStart initializes or advances the baseline if nothing awaits review.
func (m *Manager) OnTurnStart(ctx context.Context, workspace, dir string) {
	if _, err := call(ctx, m, workspace, dir, (*dirActor).advance); err != nil {
		slog.Warn("review on turn start", "dir", dir, "err", err)
	}
}

// NotifyFileChange checks dir notifyDebounce after a tool with FileChanges
// completes, once for all the tools completing meanwhile.
func (m *Manager) NotifyFileChange(workspace, dir string) {
	a, err := m.actor(workspace, dir)
	if err != nil {
		return
	}
	if a.checkDue.CompareAndSwap(false, true) {
		time.AfterFunc(notifyDebounce, func() {
			a.checkDue.Store(false)
			m.OnTurnEnd(workspace, dir)
		})
	}
}

// OnTurnEnd checks the directory immediately when a turn ends and emits
// ReviewChanged if anything changed.
func (m *Manager) OnTurnEnd(workspace, dir string) {
	if _, err := call(context.Background(), m, workspace, dir, (*dirActor).check); err != nil {
		slog.Warn("review check", "dir", dir, "err", err)
	}
}

// RunGitOp runs a mutating git operation through the directory owner. When
// nothing awaited review before fn, the baseline advances to the post-op state;
// otherwise the existing baseline is kept and ReviewChanged is emitted if
// anything changed.
func (m *Manager) RunGitOp(ctx context.Context, workspace, dir string, fn func() error) error {
	_, err := call(ctx, m, workspace, dir, func(a *dirActor, ctx context.Context) (*nodev1.Review, error) {
		before, err := a.computeReview(ctx)
		if err != nil {
			return nil, err
		}
		if err := fn(); err != nil {
			return nil, err
		}
		if len(before.Files) == 0 && !before.HeadDrifted {
			err = a.buildBaseline(ctx)
		} else {
			err = a.prepare(ctx)
		}
		if err != nil {
			return nil, err
		}
		return a.check(ctx)
	})
	return err
}

func resolveFile(dir, p string) (string, error) {
	rel, err := files.Resolve(dir, p)
	if err != nil {
		return "", err
	}
	if rel == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, l10n.T("The file path can't be empty"))
	}
	return rel, nil
}

func resolveFiles(dir string, paths []string) ([]string, error) {
	rels := make([]string, len(paths))
	for i, p := range paths {
		rel, err := resolveFile(dir, p)
		if err != nil {
			return nil, err
		}
		rels[i] = rel
	}
	return rels, nil
}

// dirActor is the single owner of one directory's review state.
type dirActor struct {
	mgr       *Manager
	t         target.Target
	dir       string
	key       string
	workspace string

	cmds    chan func()
	quit    chan struct{}
	stopped chan struct{}
	// checkDue is set while a check NotifyFileChange asked for waits.
	checkDue atomic.Bool

	// The baseline; mode is "" until it is loaded or taken. An override
	// without a BlobSHA stands for a file the baseline lacks.
	mode       string
	baseCommit string
	overrides  map[string]store.ReviewOverride
	tooLarge   bool
	// head is HEAD as the last check of the baseline found it.
	head string

	rev            uint64
	lastFP         string
	lastEmittedRev uint64
}

func (a *dirActor) run() {
	defer close(a.stopped)
	for {
		select {
		case f := <-a.cmds:
			f()
		case <-a.quit:
			return
		}
	}
}

// prepare loads the baseline from the store, or takes one when it holds none,
// and takes it anew when it no longer holds: the directory is no git work tree
// any more, or the baseline's commit is gone (amended or rebased away and
// pruned). Every request starts with it, so none reads from a commit that is
// gone.
func (a *dirActor) prepare(ctx context.Context) error {
	if a.mode == "" {
		b, ok, err := a.mgr.store.ReviewBaseline(a.key)
		if err != nil {
			return err
		}
		if !ok {
			return a.buildBaseline(ctx)
		}
		ovs, err := a.mgr.store.ReviewOverrides(a.key)
		if err != nil {
			return err
		}
		a.adopt(b.Mode, b.BaseCommit, ovs)
	}
	if a.mode != modeGit {
		return nil
	}
	head, isGit, err := findGit(ctx, a.dir)
	if err != nil {
		return err
	}
	if !isGit {
		return a.buildSnapshotBaseline()
	}
	exists, err := commitExists(ctx, a.dir, a.baseCommit)
	if err != nil {
		return err
	}
	if !exists {
		slog.Warn("review baseline commit missing, rebuilding", "dir", a.dir, "commit", a.baseCommit)
		return a.buildGitBaseline(ctx, head)
	}
	a.head = head
	return nil
}

func (a *dirActor) buildBaseline(ctx context.Context) error {
	head, isGit, err := findGit(ctx, a.dir)
	if err != nil {
		return err
	}
	if isGit {
		return a.buildGitBaseline(ctx, head)
	}
	return a.buildSnapshotBaseline()
}

// buildGitBaseline takes the baseline at head: the commit, and the files that
// differ from it as they are on disk.
func (a *dirActor) buildGitBaseline(ctx context.Context, head string) error {
	diff, err := gitDiff(ctx, a.dir, head)
	if err != nil {
		return err
	}
	untracked, err := gitUntracked(ctx, a.dir)
	if err != nil {
		return err
	}
	ovs, err := a.overridesOf(union(slices.Collect(maps.Keys(diff)), untracked))
	if err != nil {
		return err
	}
	a.head = head
	return a.setBaseline(modeGit, head, ovs)
}

func (a *dirActor) buildSnapshotBaseline() error {
	snap, err := walkSnapshot(a.t, a.dir)
	if errors.Is(err, errTooLarge) {
		a.setTooLarge()
		return nil
	}
	if err != nil {
		return err
	}
	var ovs []store.ReviewOverride
	for p, data := range snap {
		sha, err := a.mgr.blobs.put(data)
		if err != nil {
			return err
		}
		ovs = append(ovs, store.ReviewOverride{Path: p, Present: true, BlobSHA: sha})
	}
	return a.setBaseline(modeSnapshot, "", ovs)
}

// overridesOf takes paths as they are on disk, leaving out what is there but
// no regular file.
func (a *dirActor) overridesOf(paths []string) ([]store.ReviewOverride, error) {
	root, err := a.t.OpenRoot(a.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var ovs []store.ReviewOverride
	for _, p := range paths {
		data, exists, regular, err := readDisk(root, p, whole)
		if err != nil {
			return nil, err
		}
		if exists && !regular {
			continue
		}
		o := store.ReviewOverride{Path: p, Present: exists}
		if exists {
			if o.BlobSHA, err = a.mgr.blobs.put(data); err != nil {
				return nil, err
			}
		}
		ovs = append(ovs, o)
	}
	return ovs, nil
}

func (a *dirActor) setBaseline(mode, commit string, ovs []store.ReviewOverride) error {
	if err := a.mgr.store.PutReviewBaseline(store.ReviewBaseline{Dir: a.key, Mode: mode, BaseCommit: commit}, ovs); err != nil {
		return err
	}
	a.adopt(mode, commit, ovs)
	return nil
}

func (a *dirActor) adopt(mode, commit string, ovs []store.ReviewOverride) {
	a.mode, a.baseCommit, a.overrides, a.tooLarge = mode, commit, make(map[string]store.ReviewOverride, len(ovs)), false
	for _, o := range ovs {
		a.overrides[o.Path] = o
	}
}

// setTooLarge marks the directory too large to snapshot: nothing is tracked.
func (a *dirActor) setTooLarge() {
	a.mode, a.baseCommit, a.overrides, a.tooLarge = modeSnapshot, "", nil, true
}

// putOverrides sets the baselines of the files ovs stand for.
func (a *dirActor) putOverrides(ovs ...store.ReviewOverride) error {
	for _, o := range ovs {
		a.overrides[o.Path] = o
	}
	return a.mgr.store.UpdateReviewOverrides(a.key, ovs)
}

func fingerprint(avail nodev1.ReviewAvailability, drifted bool, files string) string {
	return fmt.Sprintf("%v %t\n%s", avail, drifted, files)
}

func (a *dirActor) computeReview(ctx context.Context) (*nodev1.Review, error) {
	var l listing
	var err error
	switch {
	case a.tooLarge:
	case a.mode == modeGit:
		err = a.listGit(ctx, &l)
	default:
		err = a.listSnapshot(&l)
	}
	if err != nil {
		return nil, err
	}
	avail := nodev1.ReviewAvailability_REVIEW_AVAILABILITY_AVAILABLE
	if a.tooLarge {
		avail = nodev1.ReviewAvailability_REVIEW_AVAILABILITY_TOO_LARGE
	}
	drifted := a.mode == modeGit && a.head != a.baseCommit
	if fp := fingerprint(avail, drifted, l.fp.String()); fp != a.lastFP {
		a.rev++
		a.lastFP = fp
	}
	return &nodev1.Review{Workspace: a.workspace, Rev: a.rev, Availability: avail, Files: l.files, HeadDrifted: drifted}, nil
}

// listing collects the files awaiting review and a fingerprint of their state.
type listing struct {
	files []*nodev1.ReviewFile
	fp    strings.Builder
}

func (l *listing) add(f *nodev1.ReviewFile, baseID, diskID string) {
	l.files = append(l.files, f)
	fmt.Fprintf(&l.fp, "%s|%d|%d|%d|%t|%s|%s\n", f.Path, f.Kind, f.Added, f.Removed, f.Binary, baseID, diskID)
}

// compare adds p when disk differs from its baseline, whose sha256 is baseSHA
// ("" when the baseline lacks p) and whose bytes base reads.
func (l *listing) compare(p, baseSHA string, base func() ([]byte, error), disk []byte, onDisk bool) error {
	diskSHA := ""
	if onDisk {
		diskSHA = files.SHA256(disk)
	}
	if baseSHA == diskSHA {
		return nil
	}
	var b []byte
	if baseSHA != "" {
		var err error
		if b, err = base(); err != nil {
			return err
		}
	}
	kind, added, removed, binary := diffStats(b, baseSHA != "", disk, onDisk)
	l.add(&nodev1.ReviewFile{Path: p, Kind: kind, Added: added, Removed: removed, Binary: binary}, baseSHA, diskSHA)
	return nil
}

func (a *dirActor) blob(sha string) func() ([]byte, error) {
	return func() ([]byte, error) { return a.mgr.blobs.get(sha, whole) }
}

// listGit lists what differs from the baseline: what git finds changed since
// the baseline's commit and the untracked files, compared with the overrides
// where there are any.
func (a *dirActor) listGit(ctx context.Context, l *listing) error {
	diff, err := gitDiff(ctx, a.dir, a.baseCommit)
	if err != nil {
		return err
	}
	untracked, err := gitUntracked(ctx, a.dir)
	if err != nil {
		return err
	}
	root, err := a.t.OpenRoot(a.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, p := range union(slices.Collect(maps.Keys(diff)), untracked, slices.Collect(maps.Keys(a.overrides))) {
		d, inDiff := diff[p]
		o, hasOv := a.overrides[p]
		if inDiff && !hasOv {
			sum, err := diskSum(root, p)
			if err != nil {
				return err
			}
			// A file git finds deleted that is still on disk was only removed
			// from the index; it is compared below.
			if d.kind != nodev1.FileChangeKind_FILE_CHANGE_KIND_DELETE || sum == "" {
				l.add(&nodev1.ReviewFile{Path: p, Kind: d.kind, Added: d.added, Removed: d.removed, Binary: d.binary}, d.srcOID, sum)
				continue
			}
		}
		disk, onDisk, regular, err := readDisk(root, p, whole)
		switch {
		case err != nil:
			return err
		case onDisk && !regular:
		case hasOv:
			err = l.compare(p, o.BlobSHA, a.blob(o.BlobSHA), disk, onDisk)
		case !inDiff: // untracked
			err = l.compare(p, "", nil, disk, onDisk)
		default: // removed from the index but still on disk
			var base []byte
			if base, _, err = catFile(ctx, a.dir, a.baseCommit, p, whole); err == nil {
				err = l.compare(p, files.SHA256(base), func() ([]byte, error) { return base, nil }, disk, true)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *dirActor) listSnapshot(l *listing) error {
	snap, err := walkSnapshot(a.t, a.dir)
	if errors.Is(err, errTooLarge) {
		a.setTooLarge()
		return nil
	}
	if err != nil {
		return err
	}
	for _, p := range union(slices.Collect(maps.Keys(snap)), slices.Collect(maps.Keys(a.overrides))) {
		disk, onDisk := snap[p]
		sha := a.overrides[p].BlobSHA
		if err := l.compare(p, sha, a.blob(sha), disk, onDisk); err != nil {
			return err
		}
	}
	return nil
}

// readBase reads at most limit bytes of rel's baseline; ok is false when the
// baseline lacks rel.
func (a *dirActor) readBase(ctx context.Context, rel string, limit int64) (data []byte, ok bool, err error) {
	o, hasOv := a.overrides[rel]
	if !hasOv && a.mode == modeGit {
		return catFile(ctx, a.dir, a.baseCommit, rel, limit)
	}
	if o.BlobSHA == "" {
		return nil, false, nil
	}
	data, err = a.mgr.blobs.get(o.BlobSHA, limit)
	return data, err == nil, err
}

// orPending gives rels, or the files awaiting review when rels is empty.
func (a *dirActor) orPending(ctx context.Context, rels []string) ([]string, error) {
	if len(rels) > 0 {
		return rels, nil
	}
	rev, err := a.computeReview(ctx)
	if err != nil {
		return nil, err
	}
	for _, f := range rev.Files {
		rels = append(rels, f.Path)
	}
	return rels, nil
}

func (a *dirActor) getReviewFile(ctx context.Context, rel string) (*nodev1.GetReviewFileResponse, error) {
	base, baseOK, err := a.readBase(ctx, rel, files.MaxText+1)
	if err != nil {
		return nil, err
	}
	root, err := a.t.OpenRoot(a.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	disk, diskOK, regular, err := readDisk(root, rel, files.MaxText+1)
	if err != nil {
		return nil, err
	}
	if diskOK && !regular {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s isn't a regular file"), rel)
	}
	res := &nodev1.GetReviewFileResponse{BaseExists: baseOK, Exists: diskOK}
	switch {
	case len(base) > files.MaxText || len(disk) > files.MaxText:
		res.Truncated = true
	case files.IsBinary(base, false) || files.IsBinary(disk, false):
		res.Binary = true
	default:
		res.BaseText, res.Text = string(base), string(disk)
		if baseOK {
			res.BaseSha256 = files.SHA256(base)
		}
		if diskOK {
			res.Sha256 = files.SHA256(disk)
		}
	}
	return res, nil
}

func (a *dirActor) acceptFiles(ctx context.Context, rels []string) (*nodev1.Review, error) {
	if a.tooLarge {
		return a.computeReview(ctx)
	}
	rels, err := a.orPending(ctx, rels)
	if err != nil {
		return nil, err
	}
	ovs, err := a.overridesOf(rels)
	if err != nil {
		return nil, err
	}
	if err := a.putOverrides(ovs...); err != nil {
		return nil, err
	}
	return a.emit(a.advance(ctx))
}

func (a *dirActor) rejectFiles(ctx context.Context, rels []string) (*nodev1.Review, error) {
	if a.tooLarge {
		return a.computeReview(ctx)
	}
	rels, err := a.orPending(ctx, rels)
	if err != nil {
		return nil, err
	}
	root, err := a.t.OpenRoot(a.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, rel := range rels {
		base, ok, err := a.readBase(ctx, rel, whole)
		if err != nil {
			return nil, err
		}
		osRel := filepath.FromSlash(rel)
		if !ok {
			if err := root.Remove(osRel); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			continue
		}
		info, err := root.Lstat(osRel)
		keepPerm := err == nil && info.Mode().IsRegular()
		perm := fs.FileMode(0o644)
		if keepPerm {
			perm = info.Mode().Perm()
		}
		if err := files.WriteBytes(root, osRel, base, perm, keepPerm); err != nil {
			return nil, err
		}
	}
	return a.check(ctx)
}

func (a *dirActor) setReviewBase(ctx context.Context, rel, baseText, expectedBaseSHA string) (*nodev1.SetReviewBaseResponse, error) {
	if a.tooLarge {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("This directory can't be reviewed"))
	}
	base, ok, err := a.readBase(ctx, rel, whole)
	if err != nil {
		return nil, err
	}
	cur := ""
	if ok {
		cur = files.SHA256(base)
	}
	if cur != expectedBaseSHA {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The review base changed; reload"))
	}
	o := store.ReviewOverride{Path: rel, Present: true}
	if o.BlobSHA, err = a.mgr.blobs.put([]byte(baseText)); err != nil {
		return nil, err
	}
	if err := a.putOverrides(o); err != nil {
		return nil, err
	}
	rev, err := a.emit(a.advance(ctx))
	if err != nil {
		return nil, err
	}
	return &nodev1.SetReviewBaseResponse{Review: rev, BaseSha256: o.BlobSHA}, nil
}

func (a *dirActor) resetReview(ctx context.Context) (*nodev1.Review, error) {
	if err := a.buildBaseline(ctx); err != nil {
		return nil, err
	}
	return a.check(ctx)
}

// writeFile writes rel. A file that matched its baseline keeps matching it:
// what the person saves is no change to review.
func (a *dirActor) writeFile(ctx context.Context, rel, text, expectedSHA string, force bool) (*nodev1.WriteFileResponse, error) {
	root, err := a.t.OpenRoot(a.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	matched := false
	if !a.tooLarge && !(a.mode == modeSnapshot && snapshotIgnored(root, rel)) {
		base, baseOK, err := a.readBase(ctx, rel, whole)
		if err != nil {
			return nil, err
		}
		disk, diskOK, regular, err := readDisk(root, rel, whole)
		if err != nil {
			return nil, err
		}
		matched = baseOK == diskOK && (!diskOK || regular) && bytes.Equal(base, disk)
	}
	res, err := files.Write(ctx, a.dir, rel, text, expectedSHA, force)
	if err != nil {
		return nil, err
	}
	if matched {
		if _, err := a.mgr.blobs.put([]byte(text)); err != nil {
			return nil, err
		}
		if err := a.putOverrides(store.ReviewOverride{Path: rel, Present: true, BlobSHA: res.Sha256}); err != nil {
			return nil, err
		}
	}
	if _, err := a.check(ctx); err != nil {
		return nil, err
	}
	return res, nil
}

// advance takes the baseline anew when nothing awaits review.
func (a *dirActor) advance(ctx context.Context) (*nodev1.Review, error) {
	rev, err := a.computeReview(ctx)
	if err != nil || len(rev.Files) > 0 {
		return rev, err
	}
	if err := a.buildBaseline(ctx); err != nil {
		return nil, err
	}
	return a.computeReview(ctx)
}

// check computes the review and emits ReviewChanged if it changed.
func (a *dirActor) check(ctx context.Context) (*nodev1.Review, error) {
	return a.emit(a.computeReview(ctx))
}

// emit emits ReviewChanged for rev unless it was emitted already.
func (a *dirActor) emit(rev *nodev1.Review, err error) (*nodev1.Review, error) {
	if err != nil || rev.Rev == a.lastEmittedRev {
		return rev, err
	}
	a.lastEmittedRev = rev.Rev
	ev := &nodev1.ReviewChanged{Workspace: rev.Workspace, Rev: rev.Rev, Files: int32(len(rev.Files))}
	for _, f := range rev.Files {
		ev.Added += f.Added
		ev.Removed += f.Removed
	}
	a.mgr.publish(&nodev1.Event{Kind: &nodev1.Event_Review{Review: ev}})
	return rev, nil
}

// union gives the paths of lists sorted, each once.
func union(lists ...[]string) []string {
	all := slices.Concat(lists...)
	slices.Sort(all)
	return slices.Compact(all)
}

// readDisk reads at most limit bytes of rel. exists is true for anything
// there, regular only for a regular file, which is all it reads.
func readDisk(root target.Root, rel string, limit int64) (data []byte, exists, regular bool, err error) {
	f, exists, err := openRegular(root, rel)
	if f == nil {
		return nil, exists, false, err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, limit))
	return data, true, true, err
}

// diskSum is the sha256 of rel, "" when it is no regular file.
func diskSum(root target.Root, rel string) (string, error) {
	f, _, err := openRegular(root, rel)
	if f == nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// openRegular opens rel when it is a regular file; f is nil when it is not,
// exists false when nothing is there.
func openRegular(root target.Root, rel string) (f target.File, exists bool, err error) {
	osRel := filepath.FromSlash(rel)
	info, err := root.Lstat(osRel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, err == nil, err
	}
	f, err = root.Open(osRel)
	return f, true, err
}
