// Copyright 2026 The gVisor Authors.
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

package p9

import (
	"errors"
	"net"
	"testing"

	"github.com/hugelgupf/p9/linux"
	"github.com/u-root/uio/ulog/ulogtest"
)

// countLyingServer answers just enough of the protocol to get a client to
// Tread and Twrite, then reports extra more bytes than each request carried:
// an Rread with Count+extra bytes of payload and an Rwrite whose count is
// len(Data)+extra. A negative extra is the short read or write a server is
// allowed to give.
//
// It is hand-rolled rather than built on p9.NewServer because the real server
// never produces these replies, so it cannot produce the reply under test.
func countLyingServer(t *testing.T, conn net.Conn, extra int) {
	t.Helper()

	l := ulogtest.Logger{TB: t}
	for {
		tg, m, err := recv(l, conn, maximumLength, msgDotLRegistry.get)
		if err != nil {
			// The client hung up, which is how this ends.
			return
		}

		var reply message
		switch msg := m.(type) {
		case *tversion:
			reply = &rversion{MSize: msg.MSize, Version: msg.Version}
		case *tattach:
			reply = &rattach{QID: QID{Type: TypeRegular, Path: 1}}
		case *tlopen:
			reply = &rlopen{QID: QID{Type: TypeRegular, Path: 1}}
		case *tread:
			reply = &rread{Data: make([]byte, int(msg.Count)+extra)}
		case *twrite:
			reply = &rwrite{Count: uint32(len(msg.Data) + extra)}
		case *tclunk:
			reply = &rclunk{}
		default:
			reply = &rlerror{Error: uint32(linux.ENOSYS)}
		}
		if err := send(l, conn, tg, reply); err != nil {
			return
		}
	}
}

// An Rread may carry fewer bytes than the Tread asked for, never more. The
// count is the only thing telling the client how much of p is file data, so
// a server reporting more than len(p) must be refused rather than passed up
// as an n past the end of the caller's buffer.
func TestReadAtRefusesACountLargerThanRequested(t *testing.T) {
	f, cleanup := serveCountLying(t, 1)
	defer cleanup()

	p := make([]byte, 4)
	n, err := f.ReadAt(p, 0)
	var bad *ErrBadCount
	if !errors.As(err, &bad) {
		t.Fatalf("ReadAt against a server returning %d bytes: got err = %v, want ErrBadCount", len(p)+1, err)
	}
	if n != 0 {
		t.Errorf("ReadAt against a server returning %d bytes: got n = %d, want 0", len(p)+1, n)
	}
}

// The same holds for an Rwrite: the server cannot have written more than the
// Twrite carried.
func TestWriteAtRefusesACountLargerThanSent(t *testing.T) {
	f, cleanup := serveCountLying(t, 1)
	defer cleanup()

	p := make([]byte, 4)
	n, err := f.WriteAt(p, 0)
	var bad *ErrBadCount
	if !errors.As(err, &bad) {
		t.Fatalf("WriteAt against a server answering count %d: got err = %v, want ErrBadCount", len(p)+1, err)
	}
	if n != 0 {
		t.Errorf("WriteAt against a server answering count %d: got n = %d, want 0", len(p)+1, n)
	}
}

// The bound must not turn the short read or write a server is allowed to
// give, or an exact one, into an error.
func TestReadAtAndWriteAtAcceptCountsUpToTheRequest(t *testing.T) {
	for _, tt := range []struct {
		name  string
		extra int
		want  int
	}{
		{"exactly the request", 0, 4},
		{"one byte short", -1, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, cleanup := serveCountLying(t, tt.extra)
			defer cleanup()

			p := make([]byte, 4)
			if n, err := f.ReadAt(p, 0); err != nil || n != tt.want {
				t.Errorf("ReadAt: got = %d, %v, want = %d, nil", n, err, tt.want)
			}
			if n, err := f.WriteAt(p, 0); err != nil || n != tt.want {
				t.Errorf("WriteAt: got = %d, %v, want = %d, nil", n, err, tt.want)
			}
		})
	}
}

// serveCountLying stands up a client against a server that misreports every
// Rread and Rwrite count by extra, opens the attached file for reading and
// writing, and returns a cleanup that closes both and waits for the server
// goroutine (see serveLying for why the waiting matters).
func serveCountLying(t *testing.T, extra int) (File, func()) {
	t.Helper()

	srv, cli := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		countLyingServer(t, srv, extra)
	}()

	c, err := NewClient(cli)
	if err != nil {
		_ = srv.Close()
		<-done
		t.Fatalf("NewClient: got = %v, want = nil", err)
	}
	f, err := c.Attach("")
	if err != nil {
		_ = c.Close()
		_ = srv.Close()
		<-done
		t.Fatalf("Attach: got = %v, want = nil", err)
	}
	if _, _, err := f.Open(ReadWrite); err != nil {
		_ = f.Close()
		_ = c.Close()
		_ = srv.Close()
		<-done
		t.Fatalf("Open: got = %v, want = nil", err)
	}
	return f, func() {
		_ = f.Close()
		_ = c.Close()
		_ = srv.Close()
		<-done
	}
}
