package builder

import (
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tinygo-org/tinygo/goenv"
)

// A file that changed this recently can change again without a new
// modification time, so its hash is not saved. Git has the same rule, see
// https://git-scm.com/docs/racy-git.
const fileHashMinAge = 2 * time.Second

type savedFileHash struct {
	size    int64
	modTime int64
	hash    string
}

// libraryFileHashes holds the hashes of library files. It is saved in GOCACHE,
// so that a build only reads the files that changed.
var libraryFileHashes struct {
	sync.Mutex
	loaded  bool
	path    string
	header  string
	entries map[string]savedFileHash
	changed bool
}

// loadLibraryFileHashes reads the saved hashes for this TinyGo installation.
// The caller must hold the lock.
func loadLibraryFileHashes() error {
	h := &libraryFileHashes
	if h.loaded {
		return nil
	}
	buildID, err := ReadBuildID()
	if err != nil {
		return err
	}
	root := sha512.Sum512_224([]byte(goenv.Get("TINYGOROOT")))
	path := filepath.Join(goenv.Get("GOCACHE"), "library-hashes-"+hex.EncodeToString(root[:])+".txt")
	h.loaded = true
	h.path = path
	// A new TinyGo version can replace files and retain their modification times.
	h.header = fmt.Sprintf("v1 %x", buildID)
	h.entries = make(map[string]savedFileHash)
	h.changed = false
	data, _ := os.ReadFile(path) // a missing list is empty
	header, lines, _ := strings.Cut(string(data), "\n")
	if header != h.header {
		return nil
	}
	for line := range strings.Lines(lines) {
		fields := strings.SplitN(strings.TrimSuffix(line, "\n"), " ", 4)
		if len(fields) != 4 {
			continue
		}
		size, sizeErr := strconv.ParseInt(fields[1], 10, 64)
		modTime, timeErr := strconv.ParseInt(fields[2], 10, 64)
		if sizeErr != nil || timeErr != nil || len(fields[0]) != sha512.Size224*2 {
			continue
		}
		h.entries[fields[3]] = savedFileHash{size, modTime, fields[0]}
	}
	return nil
}

// hashLibraryFile is like hashFile, but uses the saved hash if the size and
// modification time in info did not change.
func hashLibraryFile(path string, info fs.FileInfo) (string, error) {
	h := &libraryFileHashes
	h.Lock()
	defer h.Unlock()
	if err := loadLibraryFileHashes(); err != nil {
		return "", err
	}
	size, modTime := info.Size(), info.ModTime()
	if saved, ok := h.entries[path]; ok && saved.size == size && saved.modTime == modTime.UnixNano() {
		return saved.hash, nil
	}
	old := time.Since(modTime) > fileHashMinAge
	hash, err := hashFile(path)
	if err != nil {
		return "", err
	}
	if old && !strings.Contains(path, "\n") {
		h.entries[path] = savedFileHash{size, modTime.UnixNano(), hash}
		h.changed = true
	}
	return hash, nil
}

// saveLibraryFileHashes writes the hashes to GOCACHE if there are new ones.
func saveLibraryFileHashes() error {
	h := &libraryFileHashes
	h.Lock()
	defer h.Unlock()
	if !h.changed {
		return nil
	}
	var buf strings.Builder
	buf.WriteString(h.header + "\n")
	for path, saved := range h.entries {
		fmt.Fprintf(&buf, "%s %d %d %s\n", saved.hash, saved.size, saved.modTime, path)
	}
	dir := filepath.Dir(h.path)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "library-hashes.tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(buf.String())
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := robustRename(f.Name(), h.path); err != nil {
		return err
	}
	h.changed = false
	return nil
}
