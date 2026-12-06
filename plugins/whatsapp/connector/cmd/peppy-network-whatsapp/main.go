// SPDX-License-Identifier: GPL-3.0-or-later

// Command peppy-network-whatsapp is the WhatsApp network plugin program. The Peppy connector bridge
// launches it from a plugin package's server/ folder and talks to it over fd 3.
package main

import (
	"log"

	"github.com/mattv8/peppy-plugins/plugins/whatsapp/connector/whatsapp"
	"github.com/mattv8/peppy/services/connector/bridge/network"
	"github.com/mattv8/peppy/services/connector/bridge/plugin/sdk"
)

func main() {
	if err := sdk.Serve(newNetwork()); err != nil {
		log.Fatal(err)
	}
}

// newNetwork returns the WhatsApp network with sending enabled, as the retired bridge command
// registered it.
func newNetwork() network.Network {
	return whatsapp.New(whatsapp.WithSendSupported(true))
}
