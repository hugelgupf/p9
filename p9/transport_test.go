// Copyright 2018 The gVisor Authors.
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
	"bytes"
	"errors"
	"math"
	"net"
	"reflect"
	"strings"
	"testing"

	"github.com/hugelgupf/p9/linux"
	"github.com/u-root/uio/ulog"
	"github.com/u-root/uio/ulog/ulogtest"
)

const (
	msgTypeBadEncode = iota + 252
	msgTypeBadDecode
	msgTypeUnregistered
)

// badDecode overruns on decode.
type badDecode struct{}

func (*badDecode) decode(b *buffer) { b.markOverrun() }
func (*badDecode) encode(b *buffer) {}
func (*badDecode) typ() msgType     { return msgTypeBadDecode }
func (*badDecode) String() string   { return "badDecode{}" }

// unregistered is not registered on decode.
type unregistered struct{}

func (*unregistered) decode(b *buffer) {}
func (*unregistered) encode(b *buffer) {}
func (*unregistered) typ() msgType     { return msgTypeUnregistered }
func (*unregistered) String() string   { return "unregistered{}" }

func DISABLEDTestRecvClosed(t *testing.T) {
	server, client := net.Pipe()

	defer server.Close()
	client.Close()

	l := ulogtest.Logger{TB: t}
	_, _, err := recv(l, server, maximumLength, msgDotLRegistry.get)
	if err == nil {
		t.Fatalf("got err nil expected non-nil")
	}
	if _, ok := err.(ConnError); !ok {
		t.Fatalf("got err %v expected ErrSocket", err)
	}
}

func DISABLEDTestSendClosed(t *testing.T) {
	server, client := net.Pipe()

	server.Close()
	defer client.Close()

	l := ulogtest.Logger{TB: t}
	err := send(l, client, tag(1), &tlopen{})
	if err == nil {
		t.Fatalf("send got err nil expected non-nil")
	}
	if _, ok := err.(ConnError); !ok {
		t.Fatalf("got err %v expected ErrSocket", err)
	}
}

func init() {
	msgDotLRegistry.register(msgTypeBadDecode, func() message { return &badDecode{} })
}

func TestSendAndRecv(t *testing.T) {
	type args struct {
		tag tag
		m   message
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		{
			name: "Valid",
			args: args{
				tag(1), &tlopen{},
			},
			wantErr: false,
		},
		{
			name: "InvalidType",
			args: args{
				tag(1), &unregistered{},
			},
			wantErr: true,
		},
		{
			name: "RecvOverrun",
			args: args{
				tag(1), &badDecode{},
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()

			l := ulogtest.Logger{TB: t}
			fin := make(chan struct{})
			go func() {
				defer func() {
					fin <- struct{}{}
				}()
				tagg, m, err := recv(l, server, maximumLength, msgDotLRegistry.get)
				if (err != nil) != tt.wantErr {
					t.Errorf("recv() error = %v, wantRecvErr %v", err, tt.wantErr)
					return
				}
				if !tt.wantErr && tagg != tag(1) {
					t.Errorf("got tag %v expected 1", tagg)
				}
				expectedType := reflect.TypeOf(tt.args.m)
				recievedType := reflect.TypeOf(m)
				if !tt.wantErr && expectedType != recievedType {
					t.Errorf("got message %v expected %v", recievedType, expectedType)
				}

			}()
			if err := send(l, client, tag(1), tt.args.m); err != nil {
				t.Fatalf("got err nil expected non-nil")
			}
			<-fin
		})
	}
}

func TestSendRefusesLengthsOver16Bits(t *testing.T) {
	const tooMany = math.MaxUint16 + 1
	long := strings.Repeat("a", tooMany)

	for _, tt := range []struct {
		name string
		m    message
	}{
		{"string", &tunlinkat{Name: long}},
		{"Twalk names", &twalk{Names: make([]string, tooMany)}},
		{"Rwalk QIDs", &rwalk{QIDs: make([]QID, tooMany)}},
		{"Twalkgetattr names", &twalkgetattr{Names: make([]string, tooMany)}},
		{"Rwalkgetattr QIDs", &rwalkgetattr{QIDs: make([]QID, tooMany)}},
		{"Rreaddir entry", &rreaddir{Count: maximumLength, Entries: []Dirent{{Name: long}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var w bytes.Buffer
			if err := send(ulog.Null, &w, tag(1), tt.m); !errors.Is(err, linux.ENAMETOOLONG) {
				t.Errorf("send: got err = %v, want = ENAMETOOLONG", err)
			}
			if w.Len() != 0 {
				t.Errorf("send wrote %d bytes, want none", w.Len())
			}
		})
	}
}
