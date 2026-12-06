// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mattv8/peppy/services/connector/bridge/network"
	"github.com/mattv8/peppy/services/connector/bridge/protocol"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	flowQR   = "qr"
	flowCode = "code"
	// phoneField is the id of the phone number input of the pairing-code flow.
	phoneField = "phone"
	// maxPhoneInputChars bounds the typed phone number, which may contain separators.
	maxPhoneInputChars = 32
	// qrFallbackTTL is the lifetime shown for a QR code whose timeout is unknown.
	qrFallbackTTL = time.Minute
)

// login is one open sign-in. Its client is the pending device store until promotion.
type login struct {
	flow   string
	phase  loginPhase
	client waClient
	cancel context.CancelFunc
	timer  *time.Timer // pairing-code timeout, armed after display_code
}

type loginPhase int

const (
	phaseOpening loginPhase = iota
	phaseScanning
	phaseAwaitingPhone
	phasePairing
)

// LoginStart opens a sign-in on the "qr" or "code" flow and emits its first step.
func (n *Network) LoginStart(ctx context.Context, loginID, flow string) error {
	if err := checkLoginID(loginID); err != nil {
		return err
	}
	if flow != flowQR && flow != flowCode {
		return ErrUnsupportedFlow
	}
	n.mu.Lock()
	if !n.running {
		n.mu.Unlock()
		return ErrNotStarted
	}
	if _, open := n.logins[loginID]; open {
		n.mu.Unlock()
		return ErrLoginExists
	}
	if len(n.logins) >= protocol.MaxActiveLogins {
		n.mu.Unlock()
		return ErrLoginLimit
	}
	l := &login{flow: flow, phase: phaseOpening}
	n.logins[loginID] = l
	n.mu.Unlock()

	sess, err := n.session()
	if err != nil {
		return err
	}
	client, err := n.openPending(ctx, sess.store, loginID)
	if err != nil {
		logErr(n.abandonLogin(ctx, loginID))
		return err
	}
	n.mu.Lock()
	if n.logins[loginID] != l {
		n.mu.Unlock()
		client.Disconnect()
		return ErrUnknownLogin
	}
	l.client = client
	n.mu.Unlock()

	if flow == flowQR {
		return n.startQR(ctx, loginID, l, client)
	}
	return n.startCode(ctx, loginID, l, client)
}

// openPending opens the pending device store for a login and builds its client.
func (n *Network) openPending(ctx context.Context, accounts network.AccountStore, loginID string) (waClient, error) {
	db, err := accounts.OpenPending(ctx, NetworkID, loginID)
	if err != nil {
		return nil, err
	}
	return n.factory(ctx, db)
}

// startQR fetches the QR channel before connecting, as whatsmeow requires, then streams the codes.
func (n *Network) startQR(ctx context.Context, loginID string, l *login, client waClient) error {
	loginCtx, cancel := context.WithCancel(n.runCtx())
	items, err := client.GetQRChannel(loginCtx)
	if err != nil {
		cancel()
		logErr(n.abandonLogin(ctx, loginID))
		return err
	}
	client.AddEventHandler(func(evt any) bool { return n.onPendingEvent(loginID, evt) })

	n.mu.Lock()
	if n.logins[loginID] != l {
		n.mu.Unlock()
		cancel()
		client.Disconnect()
		return ErrUnknownLogin
	}
	l.cancel = cancel
	l.phase = phaseScanning
	n.mu.Unlock()

	if err := client.Connect(); err != nil {
		cancel()
		return n.failLogin(ctx, loginID, "network")
	}
	go n.runQR(loginCtx, loginID, items)
	return nil
}

// startCode asks for the phone number that the pairing code is sent to.
func (n *Network) startCode(ctx context.Context, loginID string, l *login, client waClient) error {
	client.AddEventHandler(func(evt any) bool { return n.onPendingEvent(loginID, evt) })
	n.mu.Lock()
	l.phase = phaseAwaitingPhone
	n.mu.Unlock()

	field, err := network.NewInputField(phoneField, "Phone number", network.FieldPhone, "+1 555 0100", maxPhoneInputChars, false)
	if err != nil {
		return err
	}
	step, err := network.NewUserInput([]network.InputField{field}, "Continue")
	if err != nil {
		return err
	}
	return n.emitLoginStep(ctx, loginID, step)
}

// LoginInput submits the phone number of the pairing-code flow. Pairing then runs, and the
// code arrives as a display_code step.
func (n *Network) LoginInput(ctx context.Context, loginID string, fields map[string]string) error {
	if err := checkLoginID(loginID); err != nil {
		return err
	}
	if err := checkFields(fields); err != nil {
		return err
	}
	n.mu.Lock()
	l, open := n.logins[loginID]
	if !open {
		n.mu.Unlock()
		return ErrUnknownLogin
	}
	if l.flow != flowCode || l.phase != phaseAwaitingPhone {
		n.mu.Unlock()
		return ErrBadInput
	}
	l.phase = phasePairing
	client := l.client
	n.mu.Unlock()

	phone, err := normalizePhone(fields[phoneField])
	if err != nil {
		n.setPhase(loginID, l, phaseAwaitingPhone)
		return err
	}
	if err := client.Connect(); err != nil {
		return n.failLogin(ctx, loginID, "network")
	}
	code, err := client.PairPhone(ctx, phone)
	if err != nil {
		return n.failLogin(ctx, loginID, "pairing_failed")
	}
	step, err := network.NewDisplayCode(code, "")
	if err != nil {
		return n.failLogin(ctx, loginID, "pairing_failed")
	}
	if err := n.emitLoginStep(ctx, loginID, step); err != nil {
		return err
	}
	n.armPairingTimeout(loginID, l)
	return nil
}

// armPairingTimeout fails the login with "timeout" if the code is not used in time. A login that
// has already ended is not affected.
func (n *Network) armPairingTimeout(loginID string, l *login) {
	timer := time.AfterFunc(pairingCodeTTL, func() {
		logErr(n.failLogin(n.runCtx(), loginID, "timeout"))
	})
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.logins[loginID] == l {
		l.timer = timer
		return
	}
	timer.Stop()
}

// LoginCancel ends an open sign-in, discards its pending device and reports it cancelled.
func (n *Network) LoginCancel(ctx context.Context, loginID string) error {
	if err := checkLoginID(loginID); err != nil {
		return err
	}
	l, ok := n.takeLogin(loginID)
	if !ok {
		return ErrUnknownLogin
	}
	if err := n.endLogin(ctx, l, loginID); err != nil {
		return err
	}
	sess, err := n.session()
	if err != nil {
		return err
	}
	return sess.sink.LoginStep(ctx, loginID, network.NewCancelled())
}

// onPendingEvent handles the pairing events of a pending device. Work that disconnects the
// client runs off the event goroutine, since whatsmeow waits for handlers to return.
// Pairing events are not persisted by the host, so they always report true.
func (n *Network) onPendingEvent(loginID string, evt any) bool {
	ctx := n.runCtx()
	switch evt.(type) {
	case *events.PairSuccess:
		go func() { logErr(n.promote(ctx, loginID)) }()
	case *events.PairError:
		go func() { logErr(n.failLogin(ctx, loginID, "pairing_failed")) }()
	}
	return true
}

// runQR streams QR codes to the host until the login ends.
// Steps and the cleanup they trigger run on the network context: cancelling the login is what
// ends this loop, and it must not cancel the work that finishes the login.
func (n *Network) runQR(loginCtx context.Context, loginID string, items <-chan whatsmeow.QRChannelItem) {
	ctx := n.runCtx()
	for {
		select {
		case <-loginCtx.Done():
			return
		case item, ok := <-items:
			if !ok {
				logErr(n.failLogin(ctx, loginID, "network"))
				return
			}
			if !n.handleQRItem(ctx, loginID, item) {
				return
			}
		}
	}
}

// handleQRItem reports whether the QR loop should continue.
func (n *Network) handleQRItem(ctx context.Context, loginID string, item whatsmeow.QRChannelItem) bool {
	switch item.Event {
	case whatsmeow.QRChannelEventCode:
		step, err := network.NewDisplayQR(item.Code, expiry(item.Timeout))
		if err != nil {
			logErr(n.failLogin(ctx, loginID, "network"))
			return false
		}
		logErr(n.emitLoginStep(ctx, loginID, step))
		return true
	case whatsmeow.QRChannelSuccess.Event:
		logErr(n.promote(ctx, loginID))
	case whatsmeow.QRChannelTimeout.Event:
		logErr(n.failLogin(ctx, loginID, "timeout"))
	default:
		logErr(n.failLogin(ctx, loginID, "network"))
	}
	return false
}

// promote turns a paired pending device into an account. A device whose account already exists
// is logged out and refused.
func (n *Network) promote(ctx context.Context, loginID string) error {
	l, ok := n.takeLogin(loginID)
	if !ok {
		return nil
	}
	if l.cancel != nil {
		l.cancel()
	}
	sess, err := n.session()
	if err != nil {
		return err
	}
	client := l.client
	jid := client.OwnJID()
	if jid.IsEmpty() {
		client.Disconnect()
		return n.failed(ctx, sess, loginID, "network", true)
	}
	accountID := accountIDOf(jid)
	if n.hasAccount(accountID) {
		_ = client.Logout(ctx)
		client.Disconnect()
		return n.failed(ctx, sess, loginID, "already_linked", true)
	}
	client.Disconnect()
	if err := sess.store.PromotePending(ctx, NetworkID, loginID, accountID); err != nil {
		return n.failed(ctx, sess, loginID, "storage", true)
	}
	return n.activate(ctx, sess, loginID, accountID, client.PushName(), client)
}

// activate indexes a promoted account, starts its live client and reports it complete. The
// account reports connected only when WhatsApp confirms the connection. A failure after promotion
// discards the account: its device is logged out and its store deleted.
func (n *Network) activate(ctx context.Context, sess session, loginID, accountID, pushName string, pending waClient) error {
	name := pushName
	if name == "" {
		name = accountID
	}
	db, err := sess.store.OpenAccount(ctx, NetworkID, accountID)
	if err != nil {
		return n.discardPromoted(ctx, sess, loginID, accountID, pending)
	}
	client, err := n.factory(ctx, db)
	if err != nil {
		return n.discardPromoted(ctx, sess, loginID, accountID, pending)
	}
	if _, err := sess.index.ExecContext(ctx, `INSERT OR REPLACE INTO accounts (id, display_name) VALUES (?, ?)`, accountID, name); err != nil {
		return n.discardPromoted(ctx, sess, loginID, accountID, client)
	}
	acct := &account{id: accountID, name: name, client: client, status: network.AccountConnecting}
	n.mu.Lock()
	n.accounts[accountID] = acct
	n.mu.Unlock()
	n.attach(client, acct)

	complete, err := network.NewComplete(accountID, name)
	if err != nil {
		return err
	}
	if err := sess.sink.LoginStep(ctx, loginID, complete); err != nil {
		return err
	}
	return n.startConnect(acct, client)
}

// discardPromoted undoes a promotion that could not be activated: the device is logged out
// (best effort, since the connection may be unavailable), the account store is deleted, and the
// login fails with "storage".
func (n *Network) discardPromoted(ctx context.Context, sess session, loginID, accountID string, client waClient) error {
	if client != nil {
		_ = client.Connect()
		_ = client.Logout(ctx)
		client.Disconnect()
	}
	if err := sess.store.DeleteAccount(ctx, NetworkID, accountID); err != nil {
		logf("failed to delete promoted account store")
	}
	n.mu.Lock()
	delete(n.accounts, accountID)
	n.mu.Unlock()
	return n.failed(ctx, sess, loginID, "storage", false)
}

// failLogin ends an open sign-in with a failed step. A login that already ended is a no-op.
func (n *Network) failLogin(ctx context.Context, loginID, code string) error {
	l, ok := n.takeLogin(loginID)
	if !ok {
		return nil
	}
	if err := n.endLogin(ctx, l, loginID); err != nil {
		return err
	}
	sess, err := n.session()
	if err != nil {
		return err
	}
	return n.failed(ctx, sess, loginID, code, false)
}

// failed reports a failed step. When discard is set, the pending device has already been
// taken out of the login table and is deleted here.
func (n *Network) failed(ctx context.Context, sess session, loginID, code string, discard bool) error {
	if discard {
		if err := sess.store.DeletePending(ctx, NetworkID, loginID); err != nil {
			logf("failed to delete pending login store")
		}
	}
	step, err := network.NewFailed(code, "")
	if err != nil {
		return err
	}
	return sess.sink.LoginStep(ctx, loginID, step)
}

// abandonLogin removes a login whose client could not be built, deleting any pending store.
func (n *Network) abandonLogin(ctx context.Context, loginID string) error {
	l, ok := n.takeLogin(loginID)
	if !ok {
		return nil
	}
	return n.endLogin(ctx, l, loginID)
}

// endLogin stops a login's QR loop and client and deletes its pending device store. After Stop
// the store is already cleaned up, so the deletion is skipped.
func (n *Network) endLogin(ctx context.Context, l login, loginID string) error {
	if l.timer != nil {
		l.timer.Stop()
	}
	if l.cancel != nil {
		l.cancel()
	}
	if l.client != nil {
		l.client.Disconnect()
	}
	sess, err := n.session()
	if err != nil {
		return nil
	}
	if err := sess.store.DeletePending(ctx, NetworkID, loginID); err != nil {
		logf("failed to delete pending login store")
	}
	return nil
}

// takeLogin removes a login from the table and returns it. Exactly one caller wins the race
// between cancel, failure and promotion.
func (n *Network) takeLogin(loginID string) (login, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	l, ok := n.logins[loginID]
	if !ok {
		return login{}, false
	}
	delete(n.logins, loginID)
	return *l, true
}

// setPhase moves a login to a phase, if it is still the open login l.
func (n *Network) setPhase(loginID string, l *login, phase loginPhase) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.logins[loginID] == l {
		l.phase = phase
	}
}

// emitLoginStep reports a step for an open login.
func (n *Network) emitLoginStep(ctx context.Context, loginID string, step network.LoginStep) error {
	sess, err := n.session()
	if err != nil {
		return err
	}
	n.mu.Lock()
	_, open := n.logins[loginID]
	n.mu.Unlock()
	if !open {
		return ErrUnknownLogin
	}
	return sess.sink.LoginStep(ctx, loginID, step)
}

// expiry is the RFC 3339 time at which a QR code stops being valid.
func expiry(timeout time.Duration) string {
	if timeout <= 0 {
		timeout = qrFallbackTTL
	}
	return time.Now().Add(timeout).UTC().Format(time.RFC3339)
}

// checkLoginID accepts only canonical UUIDs.
func checkLoginID(loginID string) error {
	id, err := uuid.Parse(loginID)
	if err != nil || id.String() != loginID {
		return ErrBadInput
	}
	return nil
}

// checkFields bounds the number and length of submitted values.
func checkFields(fields map[string]string) error {
	if len(fields) > protocol.LoginFieldsMax {
		return ErrBadInput
	}
	for _, value := range fields {
		if utf8.RuneCountInString(value) > protocol.LoginFieldValueMaxChars {
			return ErrBadInput
		}
	}
	return nil
}

func mustFlow(id, label string, kind network.LoginFlowKind) network.LoginFlow {
	flow, err := network.NewLoginFlow(id, label, kind)
	if err != nil {
		panic(err)
	}
	return flow
}
