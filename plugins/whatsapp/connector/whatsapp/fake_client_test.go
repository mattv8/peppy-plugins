// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

// fakeClient stands in for *whatsmeow.Client. Tests push QR items and events into it and read
// the calls it received.
type fakeClient struct {
	mu           sync.Mutex
	jid          types.JID
	pushName     string
	handlers     []func(any) bool
	failConnects int
	qr           chan whatsmeow.QRChannelItem
	qrErr        error
	connectErr   error
	pairCode     string
	pairErr      error
	loggedIn     bool
	connects     int
	disconnects  int
	logouts      int
	phones       []string
}

func newFakeClient(jid string) *fakeClient {
	c := &fakeClient{qr: make(chan whatsmeow.QRChannelItem, 8), pairCode: "ABCD-EFGH"}
	if jid != "" {
		c.jid = mustJID(jid)
	}
	return c
}

func mustJID(s string) types.JID {
	jid, err := types.ParseJID(s)
	if err != nil {
		panic(err)
	}
	return jid
}

func (c *fakeClient) Connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connects++
	if c.failConnects > 0 {
		c.failConnects--
		return errors.New("fakeClient: connect refused")
	}
	return c.connectErr
}

func (c *fakeClient) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.disconnects++
}

func (c *fakeClient) IsLoggedIn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loggedIn
}

func (c *fakeClient) GetQRChannel(context.Context) (<-chan whatsmeow.QRChannelItem, error) {
	if c.qrErr != nil {
		return nil, c.qrErr
	}
	return c.qr, nil
}

func (c *fakeClient) PairPhone(_ context.Context, phone string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.phones = append(c.phones, phone)
	return c.pairCode, c.pairErr
}

func (c *fakeClient) AddEventHandler(h func(any) bool) uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handlers = append(c.handlers, h)
	return uint32(len(c.handlers))
}

func (c *fakeClient) SendMessage(context.Context, types.JID, *waE2E.Message, types.MessageID) (whatsmeow.SendResponse, error) {
	return whatsmeow.SendResponse{}, errors.New("fakeClient: SendMessage not used by WA-A tests")
}

func (c *fakeClient) Download(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
	return nil, errors.New("fakeClient: Download not used by WA-A tests")
}

func (c *fakeClient) Logout(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logouts++
	return nil
}

func (c *fakeClient) OwnJID() types.JID {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.jid
}

func (c *fakeClient) PushName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pushName
}

// emit delivers an event to the registered handlers in order, as whatsmeow does. It stops at the
// first handler that reports failure and returns false then; the result is the ack whatsmeow
// would see.
func (c *fakeClient) emit(evt any) bool {
	c.mu.Lock()
	handlers := append([]func(any) bool{}, c.handlers...)
	c.mu.Unlock()
	for _, h := range handlers {
		if !h(evt) {
			return false
		}
	}
	return true
}

func (c *fakeClient) counts() (connects, disconnects, logouts int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connects, c.disconnects, c.logouts
}

func (c *fakeClient) phoneCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.phones...)
}

// factoryFor hands out the clients in order, one per call.
func factoryFor(clients ...*fakeClient) clientFactory {
	var mu sync.Mutex
	next := 0
	return func(context.Context, *sql.DB) (waClient, error) {
		mu.Lock()
		defer mu.Unlock()
		if next >= len(clients) {
			return nil, errors.New("factoryFor: no client left")
		}
		c := clients[next]
		next++
		return c, nil
	}
}
