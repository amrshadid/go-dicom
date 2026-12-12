//go:build !windows

package dcmstore_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dcmstore"
)

// TestStoredFilesAreReadableByTheOwnerAlone: an instance holds patient
// data, and so does the index naming the patients, so the store writes both
// readable and writable by its owner alone (0600), when first written and
// when written again.
func TestStoredFilesAreReadableByTheOwnerAlone(t *testing.T) {
	store := openWithCorpus(t)
	inst, ok := store.Instance(corpus[0].sopInstanceUID)
	if !ok {
		t.Fatal("the stored instance is not in the index")
	}
	path := filepath.Join(store.Root(), filepath.FromSlash(inst.Path))
	index := filepath.Join(store.Root(), "index.json")

	check := func(when string) {
		t.Helper()
		for _, p := range []string{path, index} {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatalf("%s: %v", when, err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Errorf("%s: %s is %v, want -rw-------", when, filepath.Base(p), got)
			}
		}
	}

	// The snapshot is written on Open; Rebuild writes it again.
	if err := store.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	check("first written")

	// Stored again, the instance replaces its file.
	if _, err := store.Store(context.Background(), corpus[0].dataset()); err != nil {
		t.Fatal(err)
	}
	if err := store.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	check("written again")

	_ = store.Close() // one Store holds a directory at a time
	reopened, err := dcmstore.Open(store.Root())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if reopened.Count() != len(corpus) {
		t.Errorf("reopened, the store holds %d instances, want %d", reopened.Count(), len(corpus))
	}
}
