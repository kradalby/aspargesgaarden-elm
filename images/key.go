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

// keyLen is what rand.Text gives: 128 bits.
const keyLen = 26

// Key keys every variant's name (see Key.id), so no address follows from
// another without it: a photo the pages show only cropped keeps the rest of
// its frame to itself. The zero Key is for pictures public whole, as
// BuildStatic's, and for tests.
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

// LoadKey reads the key in root, making one when there is none. A new key
// gives every variant a new name: at the next start the worker builds them
// all again and drops the old files, photo by photo.
func LoadKey(root string, log *slog.Logger) (Key, error) {
	path := filepath.Join(root, KeyFile)

	b, err := os.ReadFile(path) //nolint:gosec // our own file
	if errors.Is(err, fs.ErrNotExist) {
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

	k := strings.TrimSpace(string(b))
	if len(k) < keyLen {
		return "", fmt.Errorf("image key %s is damaged: restore it from the backup, or remove it to give every photo new addresses", path)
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
