// SPDX-License-Identifier: GPL-3.0-or-later

// Package whatsapp is the WhatsApp network for the Peppy connector bridge. It links a WhatsApp
// account as a companion device with whatsmeow and reports its conversations through the host's
// event sink. The account database is the host's SQLCipher store; this package never opens a
// plaintext file.
package whatsapp

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/mattv8/peppy/services/connector/bridge/network"
	"github.com/mattv8/peppy/services/connector/bridge/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// NetworkID is the registry id of the WhatsApp network.
const NetworkID = "whatsapp"

const (
	networkName    = "WhatsApp"
	indexAccountID = "_index"
	// maxQueuedEvents bounds the events held while the network is paused. Overflow disconnects the
	// client; WhatsApp redelivers its unacknowledged events after the reconnect.
	maxQueuedEvents = 1024
	// indexSchema is the reserved index database that lists the linked accounts.
	indexSchema = `CREATE TABLE IF NOT EXISTS accounts (id TEXT PRIMARY KEY, display_name TEXT NOT NULL)`
)

// Connection retries and the pairing timeout. They are variables so tests can shorten them.
var (
	// maxConnectAttempts bounds the failed connection attempts in a row.
	maxConnectAttempts = 5
	// connectRetryBase is the first backoff; each later retry doubles it.
	connectRetryBase = time.Second
	// pairingCodeTTL is how long a displayed pairing code stays open.
	pairingCodeTTL = 3 * time.Minute
)

// connectBackoff is the wait before retry number retries (retries >= 1).
func connectBackoff(retries int) time.Duration {
	return connectRetryBase << (retries - 1)
}

// Errors returned by the network. Each one names the failed rule.
var (
	ErrNotStarted      = errors.New("whatsapp network not started")
	ErrAlreadyStarted  = errors.New("whatsapp network already started")
	ErrUnknownLogin    = errors.New("whatsapp network: unknown login")
	ErrLoginExists     = errors.New("whatsapp network: login already open")
	ErrLoginLimit      = errors.New("whatsapp network: too many active logins")
	ErrUnsupportedFlow = errors.New("whatsapp network: unsupported login flow")
	ErrBadInput        = errors.New("whatsapp network: input rejected")
)

// Option configures a Network.
type Option func(*Network)

// WithSendSupported sets whether the descriptor advertises sending. The default is false; the
// bridge command enables it only once the send path ships.
func WithSendSupported(supported bool) Option {
	return func(n *Network) { n.sendSupported = supported && whatsmeow.PeppyMessageSendNoRetransmit }
}

// Network is the WhatsApp network. It is safe for concurrent use.
type Network struct {
	sendSupported bool
	factory       clientFactory
	runRetry      func(context.Context, time.Duration, func())

	mu       sync.Mutex
	running  bool
	paused   bool
	ctx      context.Context
	cancel   context.CancelFunc
	sink     network.EventSink
	store    network.AccountStore
	index    *sql.DB
	accounts map[string]*account
	logins   map[string]*login
	queue    []queued
}

// account is one linked device. Its client is built over the account's store; status is the
// last state reported to the host, and overflowed marks a client disconnected by queue overflow.
type account struct {
	publishMu  sync.Mutex
	id         string
	name       string
	client     waClient
	status     network.AccountStatus
	overflowed bool
	held       bool
	retries    int // failed connection attempts in a row
}

// queued is one whatsmeow event held while the network is paused.
type queued struct {
	acct *account
	evt  any
}

// session is the host wiring captured under the lock, so no call holds the lock while it
// talks to the sink or the store.
type session struct {
	sink  network.EventSink
	store network.AccountStore
	index *sql.DB
}

// New returns a stopped WhatsApp network.
func New(opts ...Option) *Network {
	n := &Network{
		factory:  newWhatsmeowClient,
		runRetry: runAfterRetryDelay,
		accounts: map[string]*account{},
		logins:   map[string]*login{},
	}
	for _, opt := range opts {
		opt(n)
	}
	return n
}

// Descriptor advertises the QR and pairing-code flows.
func (n *Network) Descriptor() network.NetworkDescriptor {
	flows := []network.LoginFlow{
		mustFlow(flowQR, "Scan QR code", network.LoginFlowQR),
		mustFlow(flowCode, "Link with phone number", network.LoginFlowCode),
	}
	d, err := network.NewNetworkDescriptor(NetworkID, networkName, flows, n.sendSupported)
	if err != nil {
		panic(err)
	}
	return d
}

// Start loads the account index, builds a client for each account and connects it. Accounts
// whose device store holds no device are reported logged out.
func (n *Network) Start(ctx context.Context, sink network.EventSink, accounts network.AccountStore) error {
	if sink == nil || accounts == nil {
		return errors.New("whatsapp network: sink and store are required")
	}
	n.mu.Lock()
	if n.running {
		n.mu.Unlock()
		return ErrAlreadyStarted
	}
	index, err := accounts.OpenAccount(ctx, NetworkID, indexAccountID)
	if err != nil {
		n.mu.Unlock()
		return err
	}
	rows, err := loadIndex(ctx, index)
	if err != nil {
		_ = index.Close()
		n.mu.Unlock()
		return err
	}
	runCtx, cancel := context.WithCancel(context.Background())
	n.running, n.paused = true, false
	n.ctx, n.cancel = runCtx, cancel
	n.sink, n.store, n.index = sink, accounts, index
	n.accounts = make(map[string]*account, len(rows))
	n.logins = map[string]*login{}
	n.queue = nil
	for id, name := range rows {
		n.accounts[id] = &account{id: id, name: name, status: network.AccountConnecting}
	}
	started := n.sortedAccountsLocked()
	n.mu.Unlock()

	for _, acct := range started {
		if err := n.openAccount(ctx, acct); err != nil {
			// One unusable account must not stop the others from connecting.
			logf("open account: %v", err)
			logErr(n.setStatus(n.runCtx(), acct, network.AccountConnecting))
		}
	}
	return nil
}

// openAccount builds the account's client and connects it. Connection results arrive as events.
func (n *Network) openAccount(ctx context.Context, acct *account) error {
	sess, err := n.session()
	if err != nil {
		return err
	}
	db, err := sess.store.OpenAccount(ctx, NetworkID, acct.id)
	if err != nil {
		return err
	}
	container := sqlstore.NewWithDB(db, "sqlite3", waLog.Noop)
	if err := container.Upgrade(ctx); err != nil {
		return err
	}
	devices, err := container.GetAllDevices(ctx)
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		logf("removing indexed account without device identity")
		if err := sess.store.DeleteAccount(ctx, NetworkID, acct.id); err != nil {
			return err
		}
		if _, err := sess.index.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, acct.id); err != nil {
			return err
		}
		n.mu.Lock()
		delete(n.accounts, acct.id)
		n.mu.Unlock()
		return n.setStatus(ctx, acct, network.AccountLoggedOut)
	}
	client, err := n.factory(ctx, db)
	if err != nil {
		return err
	}
	n.mu.Lock()
	acct.client = client
	n.mu.Unlock()

	if client.OwnJID().IsEmpty() {
		return n.setStatus(ctx, acct, network.AccountLoggedOut)
	}
	n.attach(client, acct)
	return n.startConnect(acct, client)
}

// startConnect reports the account connecting and makes the first connection attempt.
func (n *Network) startConnect(acct *account, client waClient) error {
	if err := n.setStatus(n.runCtx(), acct, network.AccountConnecting); err != nil {
		return err
	}
	return n.connectNow(acct, client)
}

// connectNow makes one Connect call. A failure counts toward the retry budget and is retried.
func (n *Network) connectNow(acct *account, client waClient) error {
	err := client.Connect()
	if err == nil {
		return nil
	}
	logf("connect: %v", err)
	return n.connectFailed(acct, client)
}

// connectFailed counts one more failed attempt and schedules the next one.
func (n *Network) connectFailed(acct *account, client waClient) error {
	n.mu.Lock()
	if acct.held {
		n.mu.Unlock()
		return nil
	}
	acct.retries++
	retries := acct.retries
	n.mu.Unlock()
	return n.retryConnect(acct, client, retries)
}

// retryConnect reports connecting and runs the next Connect after a backoff. It stops as soon as
// the account is no longer current (logged out, stopped, or replaced).
func (n *Network) retryConnect(acct *account, client waClient, retries int) error {
	ctx := n.runCtx()
	if !n.canReconnect(acct, client) {
		return nil
	}
	if retries >= maxConnectAttempts {
		return n.setStatus(ctx, acct, network.AccountConnecting)
	}
	if err := n.setStatus(ctx, acct, network.AccountConnecting); err != nil {
		return err
	}
	wait := connectBackoff(retries)
	go n.runRetry(ctx, wait, func() {
		if !n.canReconnect(acct, client) {
			return
		}
		if err := client.Connect(); err != nil {
			logf("connect retry: %v", err)
			logErr(n.connectFailed(acct, client))
		}
	})
	return nil
}

func runAfterRetryDelay(ctx context.Context, wait time.Duration, retry func()) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
		retry()
	}
}

// canReconnect reports whether this client is still indexed and allowed to reconnect.
func (n *Network) canReconnect(acct *account, client waClient) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.running && n.accounts[acct.id] == acct && acct.client == client && !acct.held && acct.status != network.AccountLoggedOut
}

// attach routes every event from the account's client through the pause queue. The handler's
// result is the ack whatsmeow sees: false means the event was not persisted.
func (n *Network) attach(client waClient, acct *account) {
	client.AddEventHandler(func(evt any) bool { return n.onAccountEvent(acct, evt) })
}

// onAccountEvent dispatches the event, or holds it while paused. It reports false for anything
// not yet persisted (held, dropped by overflow, or failed), so WhatsApp redelivers it.
func (n *Network) onAccountEvent(acct *account, evt any) bool {
	n.mu.Lock()
	if !n.running {
		n.mu.Unlock()
		return false
	}
	switch e := evt.(type) {
	case *events.LoggedOut:
		acct.status = network.AccountLoggedOut
	case *events.ConnectFailure:
		if e.Reason.IsLoggedOut() {
			acct.status = network.AccountLoggedOut
		}
	case *events.StreamReplaced, *events.TemporaryBan, *events.ClientOutdated:
		acct.held = true
		if acct.status != network.AccountLoggedOut {
			acct.status = network.AccountConnecting
		}
	}
	if !n.paused {
		n.mu.Unlock()
		return n.dispatch(acct, evt)
	}
	if len(n.queue) >= maxQueuedEvents {
		if !acct.overflowed {
			acct.overflowed = true
			if acct.status != network.AccountLoggedOut {
				acct.status = network.AccountConnecting
			}
			client := acct.client
			go client.Disconnect()
		}
		n.mu.Unlock()
		return false
	}
	n.queue = append(n.queue, queued{acct: acct, evt: evt})
	n.mu.Unlock()
	return false
}

// dispatch maps connection events to account states and hands everything else to handleEvent.
// It reports whether the event was handled completely.
func (n *Network) dispatch(acct *account, evt any) bool {
	ctx := n.runCtx()
	switch e := evt.(type) {
	case *events.Connected:
		n.mu.Lock()
		acct.retries = 0
		n.mu.Unlock()
		ok := n.report(ctx, acct, network.AccountConnected)
		return ok && n.renameIfChanged(ctx, acct, n.clientOf(acct).PushName()) == nil
	case *events.Disconnected:
		return n.report(ctx, acct, network.AccountConnecting)
	case *events.LoggedOut:
		return n.report(ctx, acct, network.AccountLoggedOut)
	case *events.StreamReplaced, *events.TemporaryBan, *events.ClientOutdated:
		return n.report(ctx, acct, network.AccountConnecting)
	case *events.ConnectFailure:
		if e.Reason.IsLoggedOut() {
			return n.report(ctx, acct, network.AccountLoggedOut)
		}
		return n.connectFailed(acct, n.clientOf(acct)) == nil
	case *events.PushName:
		if e.JID.IsEmpty() || e.JID.ToNonAD().String() != acct.id {
			return true
		}
		return n.renameIfChanged(ctx, acct, e.NewPushName) == nil
	default:
		return n.handleEvent(ctx, acct, evt)
	}
}

// report sets an account state and returns whether it reached the host.
func (n *Network) report(ctx context.Context, acct *account, status network.AccountStatus) bool {
	err := n.setStatus(ctx, acct, status)
	logErr(err)
	return err == nil
}

// setStatus records the account's state and reports it to the host.
func (n *Network) setStatus(ctx context.Context, acct *account, status network.AccountStatus) error {
	acct.publishMu.Lock()
	defer acct.publishMu.Unlock()
	n.mu.Lock()
	if acct.status == network.AccountLoggedOut {
		status = network.AccountLoggedOut
	} else if acct.held && status == network.AccountConnected {
		status = network.AccountConnecting
	}
	acct.status = status
	name := acct.name
	n.mu.Unlock()
	return n.emitState(ctx, acct.id, name, status)
}

// renameIfChanged stores a new push name in the index and reports the account's state again with
// it. An empty or unchanged name does nothing.
func (n *Network) renameIfChanged(ctx context.Context, acct *account, name string) error {
	acct.publishMu.Lock()
	defer acct.publishMu.Unlock()
	n.mu.Lock()
	if name == "" || name == acct.name {
		n.mu.Unlock()
		return nil
	}
	acct.name = name
	status := acct.status
	n.mu.Unlock()

	sess, err := n.session()
	if err != nil {
		return err
	}
	if _, err := sess.index.ExecContext(ctx, `UPDATE accounts SET display_name = ? WHERE id = ?`, name, acct.id); err != nil {
		return err
	}
	return n.emitState(ctx, acct.id, name, status)
}

// clientOf returns the account's client under the lock.
func (n *Network) clientOf(acct *account) waClient {
	n.mu.Lock()
	defer n.mu.Unlock()
	return acct.client
}

// Logout asks WhatsApp to unlink the device, closes it, and removes the account from the index
// and the store. An unknown account returns network.ErrUnknownAccount after purging any leftover
// store, so a retry after a lost confirmation is safe.
func (n *Network) Logout(ctx context.Context, accountID string) error {
	sess, err := n.session()
	if err != nil {
		return err
	}
	n.mu.Lock()
	acct, known := n.accounts[accountID]
	var client waClient
	if known {
		client = acct.client
	}
	n.mu.Unlock()

	if known && client != nil {
		_ = client.Logout(ctx)
		client.Disconnect()
	}
	if _, err := sess.index.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, accountID); err != nil {
		return err
	}
	if err := sess.store.DeleteAccount(ctx, NetworkID, accountID); err != nil {
		return err
	}
	n.mu.Lock()
	delete(n.accounts, accountID)
	n.mu.Unlock()
	if !known {
		return network.ErrUnknownAccount
	}
	return n.setStatus(ctx, acct, network.AccountLoggedOut)
}

// Pause holds incoming events in the queue and reports every account paused.
func (n *Network) Pause(ctx context.Context) error {
	return n.setPaused(ctx, true)
}

// Resume dispatches the queued events in order, reconnects any client that overflowed, and
// reports every account's last known state.
func (n *Network) Resume(ctx context.Context) error {
	if _, err := n.session(); err != nil {
		return err
	}
	for {
		n.mu.Lock()
		if len(n.queue) == 0 {
			n.paused = false
			n.mu.Unlock()
			break
		}
		item := n.queue[0]
		n.queue = n.queue[1:]
		n.mu.Unlock()
		n.dispatch(item.acct, item.evt)
	}

	n.mu.Lock()
	accts := n.sortedAccountsLocked()
	var reconnect []*account
	for _, acct := range accts {
		if acct.overflowed {
			acct.overflowed = false
			if !acct.held {
				reconnect = append(reconnect, acct)
			}
		}
	}
	n.mu.Unlock()

	for _, acct := range accts {
		acct.publishMu.Lock()
		n.mu.Lock()
		status := acct.status
		name := acct.name
		n.mu.Unlock()
		err := n.emitState(ctx, acct.id, name, status)
		acct.publishMu.Unlock()
		if err != nil {
			return err
		}
	}
	for _, acct := range reconnect {
		client := n.clientOf(acct)
		if !n.canReconnect(acct, client) {
			continue
		}
		if err := client.Connect(); err != nil {
			logf("reconnect: %v", err)
		}
	}
	return nil
}

func (n *Network) setPaused(ctx context.Context, paused bool) error {
	n.mu.Lock()
	if !n.running {
		n.mu.Unlock()
		return ErrNotStarted
	}
	n.paused = paused
	accts := n.sortedAccountsLocked()
	n.mu.Unlock()

	if !paused {
		return nil
	}
	for _, acct := range accts {
		acct.publishMu.Lock()
		n.mu.Lock()
		name := acct.name
		n.mu.Unlock()
		err := n.emitState(ctx, acct.id, name, network.AccountPaused)
		acct.publishMu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// Stop cancels open logins, disconnects every client and closes the index. It is idempotent.
func (n *Network) Stop(ctx context.Context) error {
	n.mu.Lock()
	if !n.running {
		n.mu.Unlock()
		return nil
	}
	logins := maps.Clone(n.logins)
	var clients []waClient
	for _, acct := range n.sortedAccountsLocked() {
		if acct.client != nil {
			clients = append(clients, acct.client)
		}
	}
	accountStore, index, cancel := n.store, n.index, n.cancel
	n.running, n.paused = false, false
	n.sink, n.store, n.index, n.cancel, n.ctx = nil, nil, nil, nil, nil
	n.logins = map[string]*login{}
	n.accounts = map[string]*account{}
	n.queue = nil
	n.mu.Unlock()

	cancel()
	var errs []error
	for id, l := range logins {
		if l.timer != nil {
			l.timer.Stop()
		}
		if l.cancel != nil {
			l.cancel()
		}
		if l.client != nil {
			l.client.Disconnect()
		}
		errs = append(errs, accountStore.DeletePending(ctx, NetworkID, id))
	}
	for _, client := range clients {
		client.Disconnect()
	}
	errs = append(errs, index.Close())
	return errors.Join(errs...)
}

// emit reports a network event after the host has persisted it. A full host store pauses the
// network, so no more events are produced until Resume.
func (n *Network) emit(ctx context.Context, ev network.Event) error {
	sess, err := n.session()
	if err != nil {
		return err
	}
	err = sess.sink.Event(ctx, ev)
	if errors.Is(err, store.ErrFull) {
		_ = n.setPaused(ctx, true)
	}
	return err
}

// accountByID returns the indexed account with the given id.
func (n *Network) accountByID(id string) (*account, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	acct, ok := n.accounts[id]
	return acct, ok
}

// isPaused reports whether events are held.
func (n *Network) isPaused() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.paused
}

// session returns the host wiring, or ErrNotStarted when the network is not running.
func (n *Network) session() (session, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.running {
		return session{}, ErrNotStarted
	}
	return session{sink: n.sink, store: n.store, index: n.index}, nil
}

// runCtx is the context for work the network starts itself. It ends at Stop.
func (n *Network) runCtx() context.Context {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ctx == nil {
		return context.Background()
	}
	return n.ctx
}

func (n *Network) hasAccount(id string) bool {
	_, ok := n.accountByID(id)
	return ok
}

func (n *Network) sortedAccountsLocked() []*account {
	ids := slices.Sorted(maps.Keys(n.accounts))
	out := make([]*account, 0, len(ids))
	for _, id := range ids {
		out = append(out, n.accounts[id])
	}
	return out
}

// emitState reports one account's state to the host.
func (n *Network) emitState(ctx context.Context, accountID, name string, status network.AccountStatus) error {
	sess, err := n.session()
	if err != nil {
		return err
	}
	state, err := network.NewAccountState(NetworkID, accountID, status, name)
	if err != nil {
		return err
	}
	return sess.sink.AccountState(ctx, state)
}

// loadIndex creates the account index if needed and returns its rows.
func loadIndex(ctx context.Context, index *sql.DB) (map[string]string, error) {
	if _, err := index.ExecContext(ctx, indexSchema); err != nil {
		return nil, err
	}
	rows, err := index.QueryContext(ctx, `SELECT id, display_name FROM accounts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	accounts := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		accounts[id] = name
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return accounts, nil
}

// logErr logs a failure that no caller can act on. Messages carry no account data.
func logErr(err error) {
	if err != nil && !errors.Is(err, ErrUnknownLogin) {
		logf("%v", err)
	}
}

func logf(format string, args ...any) {
	log.Printf("whatsapp: "+format, args...)
}

// Compile-time check that Network implements the host contract.
var _ network.Network = (*Network)(nil)
