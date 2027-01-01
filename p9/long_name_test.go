// Copyright 2027 The gVisor Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package p9_test

import (
	"errors"
	"math"
	"net"
	"reflect"
	"strings"
	"testing"

	"github.com/hugelgupf/p9/fsimpl/templatefs"
	"github.com/hugelgupf/p9/linux"
	"github.com/hugelgupf/p9/p9"
)

// longNameFile is a symlink if it has a target, and otherwise a directory that
// records the names it is asked to unlink.
type longNameFile struct {
	templatefs.NoopFile

	target   string
	unlinked []string
}

func (f *longNameFile) GetAttr(p9.AttrMask) (p9.QID, p9.AttrMask, p9.Attr, error) {
	if f.target != "" {
		return p9.QID{Type: p9.TypeSymlink, Path: 1}, p9.AttrMask{Mode: true}, p9.Attr{Mode: p9.ModeSymlink | 0o777}, nil
	}
	return p9.QID{Type: p9.TypeDir, Path: 1}, p9.AttrMask{Mode: true}, p9.Attr{Mode: p9.ModeDirectory | 0o755}, nil
}

func (f *longNameFile) UnlinkAt(name string, _ uint32) error {
	f.unlinked = append(f.unlinked, name)
	return nil
}

func (f *longNameFile) Readlink() (string, error) { return f.target, nil }

type longNameAttacher struct{ f *longNameFile }

func (a longNameAttacher) Attach() (p9.File, error) { return a.f, nil }

// attachLongName returns a client file for backend. The message size is large
// enough for a string that does not fit its 16-bit length.
func attachLongName(t *testing.T, backend *longNameFile) p9.File {
	t.Helper()

	srv, cli := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = p9.NewServer(longNameAttacher{backend}).Handle(srv, srv)
	}()
	t.Cleanup(func() {
		_ = cli.Close()
		<-done
	})

	c, err := p9.NewClient(cli, p9.WithMessageSize(1<<20))
	if err != nil {
		t.Fatalf("NewClient: got = %v, want = nil", err)
	}
	f, err := c.Attach("")
	if err != nil {
		t.Fatalf("Attach: got = %v, want = nil", err)
	}
	return f
}

// The length of this name is 1 when truncated to 16 bits, and the zeros after
// the "a" would pass for the flags of the Tunlinkat.
func TestClientRefusesNameOver16Bits(t *testing.T) {
	d := &longNameFile{}
	f := attachLongName(t, d)

	name := "a" + strings.Repeat("\x00", math.MaxUint16+1)
	if err := f.UnlinkAt(name, 0); !errors.Is(err, linux.ENAMETOOLONG) {
		t.Errorf("UnlinkAt of a %d byte name: got err = %v, want = ENAMETOOLONG", len(name), err)
	}

	// The connection is still good.
	if err := f.UnlinkAt("b", 0); err != nil {
		t.Errorf("UnlinkAt(b): got err = %v, want = nil", err)
	}
	if want := []string{"b"}; !reflect.DeepEqual(d.unlinked, want) {
		t.Errorf("the server unlinked %q, want %q", d.unlinked, want)
	}
}

func TestServerRefusesTargetOver16Bits(t *testing.T) {
	d := &longNameFile{target: "a" + strings.Repeat("b", math.MaxUint16+1)}
	f := attachLongName(t, d)

	if got, err := f.Readlink(); !errors.Is(err, linux.ENAMETOOLONG) {
		t.Errorf("Readlink of a %d byte target: got = %d bytes, %v, want = ENAMETOOLONG", len(d.target), len(got), err)
	}

	// The connection is still good.
	d.target = "b"
	if got, err := f.Readlink(); err != nil || got != "b" {
		t.Errorf("Readlink: got = %q, %v, want = b, nil", got, err)
	}
}
