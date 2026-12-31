// Copyright 2026 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package p9

import (
	"errors"
	"net"
	"testing"

	"github.com/hugelgupf/p9/linux"
)

// treadBoundFile is a regular file whose contents are endless: every
// ReadAt fills the whole buffer it is given.
type treadBoundFile struct {
	File
}

func (f *treadBoundFile) Walk(names []string) ([]QID, File, error) {
	return nil, f, nil
}

func (f *treadBoundFile) GetAttr(AttrMask) (QID, AttrMask, Attr, error) {
	return QID{Type: TypeRegular, Path: 1}, AttrMask{Mode: true},
		Attr{Mode: ModeRegular | 0o644}, nil
}

func (f *treadBoundFile) Open(OpenFlags) (QID, uint32, error) {
	return QID{Type: TypeRegular, Path: 1}, 0, nil
}

func (f *treadBoundFile) ReadAt(p []byte, _ int64) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func (f *treadBoundFile) Close() error { return nil }

type treadBoundAttacher struct{ f File }

func (a treadBoundAttacher) Attach() (File, error) { return a.f, nil }

// A Tread count is a uint32 off the wire. The server sized its read
// buffer from the msize negotiated in Tversion, so a count larger than
// that msize (but no larger than maximumLength) sliced past the buffer
// and panicked in the handler, which the server recovered as EFAULT.
// A count that fits the buffer but leaves no room for the Rread header
// and count field produced a reply larger than the negotiated msize,
// which a conforming client then rejects as a connection error.
//
// The bound is the negotiated msize minus the Rread overhead, and
// ENOBUFS is what the server already answered for a count over
// maximumLength.
func TestTreadCountBoundedByNegotiatedMSize(t *testing.T) {
	const msize = 8192
	// headerLength + the Rread count field.
	const maxCount = int(msize - headerLength - 4)

	srv, cli := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = NewServer(treadBoundAttacher{&treadBoundFile{}}).Handle(srv, srv)
	}()
	defer func() {
		_ = cli.Close()
		<-done
	}()

	c, err := NewClient(cli, WithMessageSize(msize))
	if err != nil {
		t.Fatalf("NewClient: got = %v, want = nil", err)
	}
	attached, err := c.Attach("")
	if err != nil {
		t.Fatalf("Attach: got = %v, want = nil", err)
	}
	if _, _, err := attached.Open(ReadOnly); err != nil {
		t.Fatalf("Open: got = %v, want = nil", err)
	}
	fid := attached.(*clientFile).fid

	read := func(count uint32) (int, error) {
		rread := rread{}
		if err := c.sendRecv(&tread{fid: fid, Offset: 0, Count: count}, &rread); err != nil {
			return 0, err
		}
		return len(rread.Data), nil
	}

	// The largest count whose reply still fits the negotiated msize
	// must keep working, so the bound cannot be off by one.
	if n, err := read(uint32(maxCount)); err != nil || n != maxCount {
		t.Errorf("Tread count %d (largest that fits): got = %d, %v, want = %d, nil", maxCount, n, err, maxCount)
	}

	for _, tt := range []struct {
		name  string
		count uint32
	}{
		{"one byte over the largest reply that fits", uint32(maxCount) + 1},
		{"the whole negotiated msize", msize},
		{"far over the msize but under maximumLength", 1 << 20},
		{"the largest count the old bound allowed", maximumLength},
	} {
		t.Run(tt.name, func(t *testing.T) {
			n, err := read(tt.count)
			if !errors.Is(err, linux.ENOBUFS) {
				t.Errorf("Tread count %d with msize %d: got = %d, %v, want = 0, ENOBUFS", tt.count, msize, n, err)
			}
		})
	}

	// Rejecting an over-large count must not break the connection: an
	// ordinary read afterwards still works.
	if n, err := read(100); err != nil || n != 100 {
		t.Errorf("Tread count 100 after rejections: got = %d, %v, want = 100, nil", n, err)
	}
}
