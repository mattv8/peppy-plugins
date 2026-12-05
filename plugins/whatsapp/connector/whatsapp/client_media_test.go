// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"reflect"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// whatsmeow exposes no getter for its media client, so the installed transport is read by
// reflection: every media download must pass through capTransport.
func TestWrappedClientDownloadsMediaThroughTheCap(t *testing.T) {
	wrapped := wrapWhatsmeowClient(whatsmeow.NewClient(&store.Device{}, waLog.Noop))
	media := reflect.ValueOf(wrapped.cli).Elem().FieldByName("mediaHTTP")
	if !media.IsValid() || media.IsNil() {
		t.Fatal("whatsmeow client has no media HTTP client")
	}
	transport := media.Elem().FieldByName("Transport")
	if transport.IsNil() || transport.Elem().Type() != reflect.TypeOf(capTransport{}) {
		t.Fatalf("media transport is %v, want capTransport", transport.Elem().Type())
	}
}
