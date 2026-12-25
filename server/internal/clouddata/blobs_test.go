package clouddata

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBlobs(t *testing.T) {
	if _, err := OpenBlobs("relative"); err == nil {
		t.Fatal("relative directory accepted")
	}
	b := testBlobs(t)
	read := func(rev int64, want string) {
		t.Helper()
		f, err := b.open(rev)
		must(t, err)
		defer f.Close()
		got, err := io.ReadAll(f)
		must(t, err)
		if string(got) != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	must(t, b.write(1007, strings.NewReader("first")))
	read(1007, "first")
	part := make([]byte, 3)
	if n, err := b.readAt(1007, part, 3); err != nil || string(part[:n]) != "st" {
		t.Fatal(n, err)
	}
	// A database restored from a backup still finds removed contents.
	must(t, os.Rename(b.path(1007), b.trash(1007)))
	read(1007, "first")
	must(t, b.write(1007, strings.NewReader("second")))
	read(1007, "second")
	_, err := b.open(8)
	want(t, err, ErrQuarantine)

	// A failed upload leaves nothing behind.
	broken := errors.New("broken")
	want(t, b.write(8, io.MultiReader(strings.NewReader("half"), failingReader{broken})), broken)
	_, err = b.open(8)
	want(t, err, ErrQuarantine)
	left, err := filepath.Glob(filepath.Join(b.dir, "new-*"))
	if err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }
