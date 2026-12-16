package images

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// KeyFile is the install's image key, in the data directory.
const KeyFile = "image.key"

// keyLen and keyAlphabet are what rand.Text gives: 128 bits, base32.
const (
	keyLen      = 26
	keyAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
)

// Key keys every variant's name (see Key.id), so no address follows from
// another without it: a photo the pages show only cropped keeps the rest of
// its frame to itself. It keys a crop, not a file: every width and format
// of one crop share its id, so one of them gives away the others, never
// another crop or the whole frame. The zero Key is for pictures public
// whole, as BuildStatic's, and for tests.
type Key string

// String keeps the key out of logs and error texts that print a Photo.
func (Key) String() string { return "[image key]" }

// id names crop r of kind of photo sha in file names. A new crop gives new
// names, so a stale picture is never served under a current URL. 64 bits:
// past guessing over HTTP.
func (k Key) id(sha string, kind Kind, r Rect) string {
	m := hmac.New(sha256.New, []byte(k))
	fmt.Fprintf(m, "%s/%s/%d,%d,%d,%d", sha, kind, r.X, r.Y, r.W, r.H)

	return hex.EncodeToString(m.Sum(nil)[:8])
}

// LoadKey reads the key in root, making one when there is none and no
// variant is built yet. A new key gives every variant a new name, so beside
// built ones it would end every address shared so far: that start fails
// instead.
func LoadKey(root string, log *slog.Logger) (Key, error) {
	path := filepath.Join(root, KeyFile)

	b, err := os.ReadFile(path) //nolint:gosec // our own file
	if errors.Is(err, fs.ErrNotExist) {
		built, derr := os.ReadDir(filepath.Join(root, "variants", fmt.Sprintf("v%d", PipelineVersion)))
		if derr != nil && !errors.Is(derr, fs.ErrNotExist) {
			return "", fmt.Errorf("image key: %w", derr)
		}

		if len(built) > 0 {
			return "", fmt.Errorf("image key %s is missing beside built photo sizes: restore it from the backup, or remove variants/ to give every photo new addresses", path)
		}

		made, merr := makeKey(root, path)
		if merr != nil {
			return "", fmt.Errorf("make image key: %w", merr)
		}

		if made {
			log.Warn("images: made a new image key; every photo gets new addresses and is built again", "file", path)
		}

		b, err = os.ReadFile(path) //nolint:gosec // our own file
	}

	if err != nil {
		return "", fmt.Errorf("image key: %w", err)
	}

	// Exactly what makeKey writes: two keys run together, or a cut one, are
	// another key.
	k := strings.TrimSuffix(string(b), "\n")
	if len(k) != keyLen || strings.Trim(k, keyAlphabet) != "" {
		return "", fmt.Errorf("image key %s is damaged: restore it from the backup, or remove it and variants/ to give every photo new addresses", path)
	}

	// A copy or a restore may have widened it.
	if err := os.Chmod(path, 0o600); err != nil {
		return "", fmt.Errorf("image key: %w", err)
	}

	return Key(k), nil
}

// makeKey writes a key in full beside path, then links it there: a crash
// leaves no half key, and of two starts at once, one key wins for both;
// made says it was this one.
func makeKey(root, path string) (made bool, err error) {
	tmp := filepath.Join(root, "tmp")
	if err := os.MkdirAll(tmp, dirPerm); err != nil {
		return false, err
	}

	f, err := os.CreateTemp(tmp, "key-")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())

	_, err = f.WriteString(rand.Text() + "\n")
	if err == nil {
		err = f.Sync()
	}

	if cerr := f.Close(); err == nil {
		err = cerr
	}

	if err != nil {
		return false, err
	}

	err = os.Link(f.Name(), path)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	return true, syncDir(root)
}
