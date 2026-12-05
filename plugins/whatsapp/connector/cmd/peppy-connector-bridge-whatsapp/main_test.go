// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"slices"
	"testing"

	"github.com/mattv8/peppy/services/connector/bridge/registry"
)

// The WhatsApp image must serve only the WhatsApp network. Peppy's fake test network signs in
// without a real service, so it must never be registered here.
func TestRegisterNetworksServesOnlyWhatsApp(t *testing.T) {
	registerNetworks()

	var ids []string
	for _, n := range registry.All() {
		ids = append(ids, n.Descriptor().ID)
	}
	if want := []string{"whatsapp"}; !slices.Equal(ids, want) {
		t.Fatalf("registered networks = %v, want %v", ids, want)
	}
}
