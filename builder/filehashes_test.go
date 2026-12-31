package builder

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLibraryFileHashes(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, home)
	}
	path := filepath.Join(t.TempDir(), "value.h")
	old := time.Now().Add(-time.Hour)
	// hash writes the file and returns the result of a new TinyGo process.
	hash := func(contents string, modTime time.Time) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		libraryFileHashes.loaded = false
		hash, err := hashLibraryFile(path, info)
		if err != nil {
			t.Fatal(err)
		}
		if err := saveLibraryFileHashes(); err != nil {
			t.Fatal(err)
		}
		return hash
	}
	t.Cleanup(func() { libraryFileHashes.loaded = false })

	first := hash("1", old)
	if hash("2", old) != first {
		t.Error("the saved hash was not used")
	}
	if hash("22", old) == first {
		t.Error("a new size did not change the hash")
	}
	second := hash("1", old.Add(time.Second))
	if second != first {
		t.Error("the same contents have a different hash")
	}
	if hash("3", old.Add(2*time.Second)) == first {
		t.Error("a new modification time did not change the hash")
	}

	// A list that is not valid must be ignored.
	list := fmt.Sprintf("%s\nx 1 %d %s\nshort\n", libraryFileHashes.header, old.UnixNano(), path)
	if err := os.WriteFile(libraryFileHashes.path, []byte(list), 0o666); err != nil {
		t.Fatal(err)
	}
	if hash("1", old) != first {
		t.Error("a list that is not valid changed the hash")
	}

	// A file that changed recently must be read again.
	now := time.Now()
	recent := hash("4", now)
	if hash("5", now) == recent {
		t.Error("the hash of a recent file was saved")
	}
}
