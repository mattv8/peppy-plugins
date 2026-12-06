// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"reflect"
	"syscall"
	"testing"
	"time"

	"github.com/mattv8/peppy/services/connector/bridge/plugin/sdk"
	"github.com/mattv8/peppy/services/connector/bridge/plugin/wire"
)

const testTimeout = 10 * time.Second

func TestNewNetworkDescriptor(t *testing.T) {
	d := newNetwork().Descriptor()
	if d.ID != "whatsapp" {
		t.Fatalf("descriptor id = %q, want whatsapp", d.ID)
	}
	if !d.SendSupported {
		t.Fatal("send support is off, want on")
	}
}

// TestInitRoundTrip serves the program's network over a socketpair and checks that init replies
// with the network's own descriptor.
func TestInitRoundTrip(t *testing.T) {
	hostEnd, pluginEnd := socketPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	n := newNetwork()
	served := make(chan error, 1)
	go func() { served <- sdk.ServeConn(ctx, pluginEnd, n) }()
	t.Cleanup(func() {
		cancel()
		_ = hostEnd.Close()
		<-served
	})

	conn := wire.NewConn(hostEnd, wire.Options{Handler: func(context.Context, string, json.RawMessage) (any, error) {
		return nil, errors.New("unexpected host call")
	}})
	t.Cleanup(func() { _ = conn.Close() })

	callCtx, callCancel := context.WithTimeout(context.Background(), testTimeout)
	defer callCancel()
	var reply wire.InitReply
	req := wire.InitRequest{
		API:         wire.Version,
		PluginID:    "pro.peppy.whatsapp",
		Version:     "0.2.0",
		Network:     "whatsapp",
		AccountsDir: t.TempDir(),
	}
	if err := conn.Call(callCtx, wire.MInit, req, &reply); err != nil {
		t.Fatalf("init: %v", err)
	}
	got, err := wire.DescriptorFromWire(reply.Descriptor)
	if err != nil {
		t.Fatalf("descriptor from wire: %v", err)
	}
	if want := n.Descriptor(); !reflect.DeepEqual(got, want) {
		t.Fatalf("init descriptor = %+v, want %+v", got, want)
	}
}

// socketPair returns both ends of a connected unix stream socket.
func socketPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	a := os.NewFile(uintptr(fds[0]), "host")
	b := os.NewFile(uintptr(fds[1]), "plugin")
	defer func() { _ = a.Close(); _ = b.Close() }()
	ca, err := net.FileConn(a)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := net.FileConn(b)
	if err != nil {
		_ = ca.Close()
		t.Fatal(err)
	}
	return ca, cb
}
