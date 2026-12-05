// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"context"
	"database/sql"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// waClient is the slice of *whatsmeow.Client the network uses; tests fake it.
type waClient interface {
	Connect() error
	Disconnect()
	IsLoggedIn() bool
	GetQRChannel(ctx context.Context) (<-chan whatsmeow.QRChannelItem, error)
	PairPhone(ctx context.Context, phone string) (code string, err error) // adapter passes showPushNotification=true, PairClientChrome, "Chrome (Linux)"
	AddEventHandler(h func(evt any) bool) uint32                          // the result is the ack: false means not persisted
	SendMessage(ctx context.Context, to types.JID, msg *waE2E.Message, id types.MessageID) (whatsmeow.SendResponse, error)
	Download(ctx context.Context, msg whatsmeow.DownloadableMessage) ([]byte, error)
	Logout(ctx context.Context) error
	OwnJID() types.JID // Store.ID non-AD, empty before pairing
	PushName() string
}

// clientFactory builds a client over the account's device store (*sql.DB from the host AccountStore).
type clientFactory func(ctx context.Context, db *sql.DB) (waClient, error)

// pairDisplayName is what the linked device reports itself as during phone-number pairing.
const pairDisplayName = "Chrome (Linux)"

// whatsmeowClient adapts *whatsmeow.Client to waClient.
type whatsmeowClient struct {
	cli *whatsmeow.Client
}

// newWhatsmeowClient opens the device store over db and returns a client for its first device,
// creating an empty device when the store has none. Logging is disabled so no account data
// reaches the logs.
func newWhatsmeowClient(ctx context.Context, db *sql.DB) (waClient, error) {
	container := sqlstore.NewWithDB(db, "sqlite3", waLog.Noop)
	if err := container.Upgrade(ctx); err != nil {
		return nil, err
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return nil, err
	}
	return wrapWhatsmeowClient(whatsmeow.NewClient(device, waLog.Noop)), nil
}

// wrapWhatsmeowClient installs the capped media client before the client is used.
func wrapWhatsmeowClient(cli *whatsmeow.Client) *whatsmeowClient {
	cli.SetMediaHTTPClient(limitedMediaClient())
	return &whatsmeowClient{cli: cli}
}

func (c *whatsmeowClient) Connect() error { return c.cli.Connect() }

func (c *whatsmeowClient) Disconnect() { c.cli.Disconnect() }

func (c *whatsmeowClient) IsLoggedIn() bool { return c.cli.IsLoggedIn() }

func (c *whatsmeowClient) GetQRChannel(ctx context.Context) (<-chan whatsmeow.QRChannelItem, error) {
	return c.cli.GetQRChannel(ctx)
}

func (c *whatsmeowClient) PairPhone(ctx context.Context, phone string) (string, error) {
	return c.cli.PairPhone(ctx, phone, true, whatsmeow.PairClientChrome, pairDisplayName)
}

func (c *whatsmeowClient) AddEventHandler(h func(evt any) bool) uint32 {
	return c.cli.AddEventHandlerWithSuccessStatus(h)
}

func (c *whatsmeowClient) SendMessage(ctx context.Context, to types.JID, msg *waE2E.Message, id types.MessageID) (whatsmeow.SendResponse, error) {
	return c.cli.SendMessage(ctx, to, msg, whatsmeow.SendRequestExtra{ID: id})
}

func (c *whatsmeowClient) Download(ctx context.Context, msg whatsmeow.DownloadableMessage) ([]byte, error) {
	return c.cli.Download(ctx, msg)
}

func (c *whatsmeowClient) Logout(ctx context.Context) error { return c.cli.Logout(ctx) }

func (c *whatsmeowClient) OwnJID() types.JID {
	if c.cli.Store == nil || c.cli.Store.ID == nil {
		return types.JID{}
	}
	return c.cli.Store.ID.ToNonAD()
}

func (c *whatsmeowClient) PushName() string {
	if c.cli.Store == nil {
		return ""
	}
	return c.cli.Store.PushName
}
