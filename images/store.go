package images

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	// jobs is how many vips processes run at once: the worker's and an
	// upload's, each a group build or a probe. Every child has vipsThreads
	// threads and counts against the unit's MemoryMax.
	jobs    = 2
	dirPerm = 0o750
)

// Store owns the image folders below root:
//
//	originals/<sha[0:2]>/<sha256>.<ext>   uploads as received; never served
//	variants/v<pipeline>/<sha[0:2]>/<sha256>/<kind>-<crop>-<width>.<ext>
//	tmp/                                  work files; same filesystem as the rest
type Store struct {
	root      string
	cat       Catalog
	key       Key // for the photos Intake makes; the catalogue's carry it
	log       *slog.Logger
	vips      *vips
	maxUpload int64
	slots     chan struct{} // see jobs
	builds    atomic.Int64  // group builds started; tests read it
	// stopped closes when Run returns: an upload's vips must not outlive
	// the service, whatever its request does.
	stopped chan struct{}

	mu      sync.Mutex
	queue   []string // photos for the worker, next first; see Enqueue
	asked   int      // how many at the front of queue someone asked for
	running string   // the photo the worker is on
	// runningAsked says whether someone asked for running; see yield.
	runningAsked bool
	failed       map[string]error // a photo's last failure, until a success or Enqueue
	// scanned says Run has queued every photo: until then a photo with
	// files missing is about to be built, not failed.
	scanned bool
	wake    chan struct{}

	// files orders Intake's storing of an original against forget.
	files sync.Mutex
	held  map[string]int // uploads from writing their marker to writing their row; see forget
}

// Option configures a Store.
type Option func(*Store) error

// WithLogger sets the logger; the default discards.
func WithLogger(l *slog.Logger) Option {
	return func(s *Store) error { s.log = l; return nil }
}

// WithKey sets the key the catalogue's photos carry (LoadKey); the default
// is the zero Key.
func WithKey(k Key) Option {
	return func(s *Store) error { s.key = k; return nil }
}

// New opens the store at root, creating its folders, and empties tmp/: the
// caller holds Claim(root) while it uses the store. It fails when the vips
// CLI is missing, so a broken deploy stops at start rather than on the first
// photo.
func New(root string, cat Catalog, opts ...Option) (*Store, error) {
	s := &Store{
		root:      root,
		cat:       cat,
		log:       slog.New(slog.DiscardHandler),
		maxUpload: MaxUpload,
		slots:     make(chan struct{}, jobs),
		failed:    map[string]error{},
		held:      map[string]int{},
		wake:      make(chan struct{}, 1),
		stopped:   make(chan struct{}),
	}

	for _, o := range opts {
		if err := o(s); err != nil {
			return nil, err
		}
	}

	if err := clean(root); err != nil {
		return nil, err
	}

	v, err := newVips(filepath.Join(root, "tmp"))
	if err != nil {
		return nil, err
	}

	s.vips = v

	return s, nil
}

// ErrInUse means another process has the data directory.
var ErrInUse = errors.New("another asparges uses the data directory; stop it first")

// Claim locks the data directory root for this process until the returned
// lock is closed or the process ends. It comes before anything else there:
// a second start must not migrate a running service's database, make its
// key, or empty its tmp/ of uploads.
func Claim(root string) (io.Closer, error) {
	dir := filepath.Join(root, "tmp")
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("create image folder: %w", err)
	}

	f, err := os.Open(dir) //nolint:gosec // our own folder
	if err != nil {
		return nil, fmt.Errorf("lock data directory: %w", err)
	}

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return f, nil
	}

	_ = f.Close()

	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, fmt.Errorf("%w: %s", ErrInUse, root)
	}

	return nil, fmt.Errorf("lock data directory: %w", err)
}

// clean creates the folders and empties what no running process can own
// before New returns: work files of a killed one, and variants of another
// pipeline version, which nothing links to.
func clean(root string) error {
	for _, d := range []string{"originals", "variants", "tmp"} {
		if err := os.MkdirAll(filepath.Join(root, d), dirPerm); err != nil {
			return fmt.Errorf("create image folder: %w", err)
		}
	}

	for _, d := range []string{"tmp", "variants"} {
		entries, err := os.ReadDir(filepath.Join(root, d))
		if err != nil {
			return fmt.Errorf("clean image folder: %w", err)
		}

		for _, e := range entries {
			if d == "variants" && e.Name() == fmt.Sprintf("v%d", PipelineVersion) {
				continue
			}

			if err := os.RemoveAll(filepath.Join(root, d, e.Name())); err != nil {
				return fmt.Errorf("clean image folder: %w", err)
			}
		}
	}

	return nil
}

func (s *Store) path(spec VariantSpec) string { return filepath.Join(s.root, spec.Path()) }

func (s *Store) originalPath(sha, mime string) string {
	return filepath.Join(s.root, "originals", sha[:2], sha+"."+extOf(mime))
}

// exists reports whether path is a built file. An empty one is what a
// damaged disk or restore leaves, never a build: missing, so it is built
// again.
func exists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}

// buildGroup builds specs, all of group g of photo p, from the original at
// orig, in a job slot, to the files dst names.
func (s *Store) buildGroup(ctx context.Context, p Photo, orig string, g group, specs []VariantSpec, dst func(VariantSpec) string) error {
	if err := s.take(ctx); err != nil {
		return err
	}
	defer func() { <-s.slots }()

	s.builds.Add(1)
	start := time.Now()

	err := s.vips.build(ctx, p, orig, g, specs, dst)

	metricBuildSeconds.WithLabelValues(string(g.kind)).Observe(time.Since(start).Seconds())

	for _, sp := range specs {
		if exists(dst(sp)) {
			metricBuilt.WithLabelValues(string(sp.Kind), string(sp.Format)).Inc()
		}
	}

	if err != nil && ctx.Err() == nil {
		metricBuildErrors.WithLabelValues(string(g.kind)).Inc()
	}

	s.log.Debug("images: group built", "photo", p.SHA256, "kind", g.kind, "variants", len(specs), "took", time.Since(start), "err", err)

	return err
}

// preflight is vips.preflight in a job slot: a batch of uploads must not
// start more decoders than the builds may.
func (s *Store) preflight(ctx context.Context, path, mime string) (header, error) {
	if err := s.take(ctx); err != nil {
		return header{}, err
	}
	defer func() { <-s.slots }()

	return s.vips.preflight(ctx, path, mime)
}

// take waits for a job slot; the caller gives it back.
func (s *Store) take(ctx context.Context) error {
	select {
	case s.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
