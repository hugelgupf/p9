//go:build linux || darwin || freebsd

package localfs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestStatFS(t *testing.T) {
	tempDir := t.TempDir()

	root, err := Attacher(tempDir).Attach()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	got, err := root.StatFS()
	if err != nil {
		t.Fatalf("StatFS() = %v, want nil", err)
	}

	var want unix.Statfs_t
	if err := unix.Statfs(tempDir, &want); err != nil {
		t.Fatal(err)
	}

	if got.Type != uint32(want.Type) {
		t.Errorf("StatFS().Type = %d, want %d", got.Type, uint32(want.Type))
	}
	if got.BlockSize == 0 || got.BlockSize != uint32(want.Bsize) {
		t.Errorf("StatFS().BlockSize = %d, want %d", got.BlockSize, uint32(want.Bsize))
	}
	if got.Blocks == 0 || got.Blocks != uint64(want.Blocks) {
		t.Errorf("StatFS().Blocks = %d, want %d", got.Blocks, uint64(want.Blocks))
	}
	if got.BlocksFree > got.Blocks {
		t.Errorf("StatFS().BlocksFree = %d > Blocks = %d", got.BlocksFree, got.Blocks)
	}
	if got.BlocksAvailable > got.Blocks {
		t.Errorf("StatFS().BlocksAvailable = %d > Blocks = %d", got.BlocksAvailable, got.Blocks)
	}
	if got.NameLength != 255 {
		t.Errorf("StatFS().NameLength = %d, want 255", got.NameLength)
	}

	// StatFS on a removed path returns ENOENT.
	sub := filepath.Join(tempDir, "gone")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	_, f, err := root.Walk([]string{"gone"})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Remove(sub); err != nil {
		t.Fatal(err)
	}
	if _, err := f.StatFS(); !errors.Is(err, unix.ENOENT) {
		t.Errorf("StatFS() on removed path = %v, want ENOENT", err)
	}
}
