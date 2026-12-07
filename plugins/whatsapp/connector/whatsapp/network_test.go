// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mattv8/peppy/services/connector/bridge/network"
	"github.com/mattv8/peppy/services/connector/bridge/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	aliceJID = "15551234567@s.whatsapp.net"
	bobJID   = "15557654321@s.whatsapp.net"
)

// recordingSink records everything the network emits, in order.
type recordingSink struct {
	mu        sync.Mutex
	steps     []network.LoginStep
	stepLogin []string
	states    []network.AccountState
	events    []network.Event
	eventErr  error
}

func (s *recordingSink) LoginStep(_ context.Context, loginID string, step network.LoginStep) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, step)
	s.stepLogin = append(s.stepLogin, loginID)
	return nil
}

func (s *recordingSink) AccountState(_ context.Context, state network.AccountState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states = append(s.states, state)
	return nil
}

func (s *recordingSink) Event(_ context.Context, ev network.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.eventErr != nil {
		return s.eventErr
	}
	s.events = append(s.events, ev)
	return nil
}

func (s *recordingSink) allSteps() []network.LoginStep {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]network.LoginStep(nil), s.steps...)
}

func (s *recordingSink) allStates() []network.AccountState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]network.AccountState(nil), s.states...)
}

// lastFailure returns the code of the last failed step, or "" when none was emitted.
func (s *recordingSink) lastFailure() string {
	steps := s.allSteps()
	for i := len(steps) - 1; i >= 0; i-- {
		if f, ok := steps[i].(network.Failed); ok {
			return f.Code
		}
	}
	return ""
}

func (s *recordingSink) stateSequence() []network.AccountStatus {
	var out []network.AccountStatus
	for _, st := range s.allStates() {
		out = append(out, st.State)
	}
	return out
}

func testKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

// newTestAccounts opens the host's encrypted account store in a temp dir.
func newTestAccounts(t *testing.T) network.AccountStore {
	t.Helper()
	accounts, err := store.OpenAccounts(t.TempDir(), store.NewKeyring(testKey(t)))
	if err != nil {
		t.Fatal(err)
	}
	return accounts
}

// seedAccounts writes index rows for accounts that already exist, as an earlier run would.
func seedAccounts(t *testing.T, accounts network.AccountStore, rows map[string]string) {
	t.Helper()
	ctx := context.Background()
	index, err := accounts.OpenAccount(ctx, NetworkID, indexAccountID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := index.ExecContext(ctx, indexSchema); err != nil {
		t.Fatal(err)
	}
	for id, name := range rows {
		if _, err := index.ExecContext(ctx, `INSERT INTO accounts (id, display_name) VALUES (?, ?)`, id, name); err != nil {
			t.Fatal(err)
		}
		db, err := accounts.OpenAccount(ctx, NetworkID, id)
		if err != nil {
			t.Fatal(err)
		}
		client, err := newWhatsmeowClient(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		device := client.(*whatsmeowClient).cli.Store
		device.ID = ptrJID(mustJID(id))
		device.Account = &waAdv.ADVSignedDeviceIdentity{
			Details:             []byte("test"),
			AccountSignature:    bytes.Repeat([]byte{1}, 64),
			AccountSignatureKey: bytes.Repeat([]byte{2}, 32),
			DeviceSignature:     bytes.Repeat([]byte{3}, 64),
		}
		if err := device.Save(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// newTestNetwork starts a network over the given clients (in factory order) and stops it on
// cleanup.
func newTestNetwork(t *testing.T, accounts network.AccountStore, sink network.EventSink, clients ...*fakeClient) *Network {
	t.Helper()
	n := New()
	n.factory = factoryFor(clients...)
	if err := n.Start(context.Background(), sink, accounts); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = n.Stop(context.Background()) })
	return n
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func newLoginID(t *testing.T) string {
	t.Helper()
	return uuid.NewString()
}

func TestDescriptorAdvertisesQRAndCodeFlows(t *testing.T) {
	d := New().Descriptor()
	if d.ID != NetworkID || d.Name != "WhatsApp" {
		t.Fatalf("descriptor id/name = %q/%q", d.ID, d.Name)
	}
	if len(d.LoginFlows) != 2 || d.LoginFlows[0].ID != "qr" || d.LoginFlows[0].Kind != network.LoginFlowQR ||
		d.LoginFlows[1].ID != "code" || d.LoginFlows[1].Kind != network.LoginFlowCode {
		t.Fatalf("flows = %+v", d.LoginFlows)
	}
	if d.SendSupported {
		t.Fatal("WA-A must ship with send unsupported")
	}
	if got := New(WithSendSupported(true)).Descriptor().SendSupported; got != whatsmeow.PeppyMessageSendNoRetransmit {
		t.Fatalf("send support = %t, safety marker = %t", got, whatsmeow.PeppyMessageSendNoRetransmit)
	}
}

func TestStartWithNoAccountsEmitsNothing(t *testing.T) {
	sink := &recordingSink{}
	newTestNetwork(t, newTestAccounts(t), sink)
	if len(sink.allStates()) != 0 {
		t.Fatalf("states = %+v", sink.allStates())
	}
}

func TestStartConnectsEachAccountInSortedOrder(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{bobJID: "Bob", aliceJID: "Alice"})
	alice, bob := newFakeClient(aliceJID), newFakeClient(bobJID)
	sink := &recordingSink{}
	newTestNetwork(t, accounts, sink, alice, bob)

	if c, _, _ := alice.counts(); c != 1 {
		t.Fatalf("alice connects = %d", c)
	}
	if c, _, _ := bob.counts(); c != 1 {
		t.Fatalf("bob connects = %d", c)
	}
	states := sink.allStates()
	if len(states) != 2 || states[0].AccountID != aliceJID || states[1].AccountID != bobJID {
		t.Fatalf("states = %+v", states)
	}
	for _, st := range states {
		if st.State != network.AccountConnecting {
			t.Fatalf("start state = %s, want connecting (Connected arrives as an event)", st.State)
		}
	}
}

func TestStartMarksDeviceWithoutIDLoggedOut(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	sink := &recordingSink{}
	newTestNetwork(t, accounts, sink, newFakeClient(""))

	states := sink.allStates()
	if len(states) != 1 || states[0].State != network.AccountLoggedOut {
		t.Fatalf("states = %+v", states)
	}
}

func TestStartRemovesRolledBackAccountFromIndex(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	ctx := context.Background()
	if err := accounts.DeleteAccount(ctx, NetworkID, aliceJID); err != nil {
		t.Fatal(err)
	}
	client := newFakeClient(aliceJID)
	sink := &recordingSink{}
	newTestNetwork(t, accounts, sink, client)
	index, err := accounts.OpenAccount(ctx, NetworkID, indexAccountID)
	if err != nil {
		t.Fatal(err)
	}
	if got := countRows(t, index); got != 0 {
		t.Fatalf("index rows = %d, want 0", got)
	}
	states := sink.allStates()
	if len(states) != 1 || states[0].State != network.AccountLoggedOut || states[0].AccountID != aliceJID {
		t.Fatalf("states = %#v, want logged out", states)
	}
	if connects, _, _ := client.counts(); connects != 0 {
		t.Fatalf("connects = %d, want 0", connects)
	}
}

func TestQRLoginPromotesAndCompletes(t *testing.T) {
	accounts := newTestAccounts(t)
	pending := newFakeClient("")
	pending.jid = mustJID(aliceJID)
	pending.pushName = "Alice"
	account := newFakeClient(aliceJID)
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink, pending, account)

	loginID := newLoginID(t)
	if err := n.LoginStart(context.Background(), loginID, "qr"); err != nil {
		t.Fatalf("LoginStart: %v", err)
	}
	pending.qr <- whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode, Code: "qr-1", Timeout: 20 * time.Second}
	waitUntil(t, "first display_qr", func() bool { return len(sink.allSteps()) == 1 })
	pending.qr <- whatsmeow.QRChannelSuccess
	waitUntil(t, "complete", func() bool { return len(sink.allSteps()) == 2 })

	qr, ok := sink.allSteps()[0].(network.DisplayQR)
	if !ok || qr.Data != "qr-1" {
		t.Fatalf("first step = %#v", sink.allSteps()[0])
	}
	complete, ok := sink.allSteps()[1].(network.Complete)
	if !ok || complete.AccountID != aliceJID || complete.DisplayName != "Alice" {
		t.Fatalf("second step = %#v", sink.allSteps()[1])
	}
	waitUntil(t, "connecting state", func() bool { return len(sink.allStates()) == 1 })
	if st := sink.allStates()[0]; st.State != network.AccountConnecting || st.AccountID != aliceJID {
		t.Fatalf("state = %+v", st)
	}
	account.emit(&events.Connected{})
	if got := lastStatus(sink); got != network.AccountConnected {
		t.Fatalf("after Connected event, state = %s", got)
	}
	if _, disconnects, _ := pending.counts(); disconnects == 0 {
		t.Fatal("pending client was not disconnected before promotion")
	}
	if c, _, _ := account.counts(); c != 1 {
		t.Fatalf("promoted client connects = %d", c)
	}
	if _, ok := n.accountByID(aliceJID); !ok {
		t.Fatal("promoted account missing from the index")
	}
}

func TestQRRefreshEmitsEachCode(t *testing.T) {
	pending := newFakeClient("")
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending)

	loginID := newLoginID(t)
	if err := n.LoginStart(context.Background(), loginID, "qr"); err != nil {
		t.Fatal(err)
	}
	pending.qr <- whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode, Code: "qr-1", Timeout: time.Second}
	pending.qr <- whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode, Code: "qr-2", Timeout: time.Second}
	waitUntil(t, "two display_qr", func() bool { return len(sink.allSteps()) == 2 })

	first, second := sink.allSteps()[0].(network.DisplayQR), sink.allSteps()[1].(network.DisplayQR)
	if first.Data != "qr-1" || second.Data != "qr-2" {
		t.Fatalf("codes = %q, %q", first.Data, second.Data)
	}
}

func TestQRTimeoutFailsAndRemovesPending(t *testing.T) {
	pending := newFakeClient("")
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending)

	loginID := newLoginID(t)
	if err := n.LoginStart(context.Background(), loginID, "qr"); err != nil {
		t.Fatal(err)
	}
	pending.qr <- whatsmeow.QRChannelTimeout
	waitUntil(t, "failed step", func() bool { return sink.lastFailure() != "" })
	if got := sink.lastFailure(); got != "timeout" {
		t.Fatalf("failure code = %q", got)
	}
	if _, disconnects, _ := pending.counts(); disconnects == 0 {
		t.Fatal("pending client kept running after timeout")
	}
	if _, ok := n.logins[loginID]; ok {
		t.Fatal("login still open after timeout")
	}
}

func TestQRErrorItemFailsWithNetwork(t *testing.T) {
	pending := newFakeClient("")
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending)

	loginID := newLoginID(t)
	if err := n.LoginStart(context.Background(), loginID, "qr"); err != nil {
		t.Fatal(err)
	}
	pending.qr <- whatsmeow.QRChannelClientOutdated
	waitUntil(t, "failed step", func() bool { return sink.lastFailure() != "" })
	if got := sink.lastFailure(); got != "network" {
		t.Fatalf("failure code = %q", got)
	}
}

func TestQRCancelEmitsCancelledOnce(t *testing.T) {
	pending := newFakeClient("")
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending)

	loginID := newLoginID(t)
	if err := n.LoginStart(context.Background(), loginID, "qr"); err != nil {
		t.Fatal(err)
	}
	if err := n.LoginCancel(context.Background(), loginID); err != nil {
		t.Fatalf("LoginCancel: %v", err)
	}
	steps := sink.allSteps()
	if _, ok := steps[len(steps)-1].(network.Cancelled); !ok {
		t.Fatalf("last step = %#v", steps[len(steps)-1])
	}
	if _, disconnects, _ := pending.counts(); disconnects == 0 {
		t.Fatal("cancel did not disconnect the pending client")
	}
	if err := n.LoginCancel(context.Background(), loginID); !errors.Is(err, ErrUnknownLogin) {
		t.Fatalf("second cancel err = %v", err)
	}
}

func TestCodeLoginSequence(t *testing.T) {
	pending := newFakeClient("")
	pending.pairCode = "ABCD-EFGH"
	account := newFakeClient(aliceJID)
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending, account)

	loginID := newLoginID(t)
	ctx := context.Background()
	if err := n.LoginStart(ctx, loginID, "code"); err != nil {
		t.Fatalf("LoginStart: %v", err)
	}
	input, ok := sink.allSteps()[0].(network.UserInput)
	if !ok || len(input.Fields) != 1 || input.Fields[0].ID != "phone" || input.Fields[0].Kind != network.FieldPhone {
		t.Fatalf("first step = %#v", sink.allSteps()[0])
	}
	if err := n.LoginInput(ctx, loginID, map[string]string{"phone": "+1 (555) 123-4567"}); err != nil {
		t.Fatalf("LoginInput: %v", err)
	}
	if got := pending.phoneCalls(); len(got) != 1 || got[0] != "15551234567" {
		t.Fatalf("PairPhone calls = %v", got)
	}
	if c, _, _ := pending.counts(); c != 1 {
		t.Fatalf("pending connects = %d", c)
	}
	code, ok := sink.allSteps()[1].(network.DisplayCode)
	if !ok || code.Code != "ABCD-EFGH" {
		t.Fatalf("second step = %#v", sink.allSteps()[1])
	}

	account.pushName = "Alice"
	pending.jid = mustJID(aliceJID)
	pending.emit(&events.PairSuccess{ID: mustJID(aliceJID)})
	waitUntil(t, "complete", func() bool { return len(sink.allSteps()) == 3 })
	if c, ok := sink.allSteps()[2].(network.Complete); !ok || c.AccountID != aliceJID {
		t.Fatalf("third step = %#v", sink.allSteps()[2])
	}
}

func TestCodeLoginRejectsBadPhoneAndAcceptsRetry(t *testing.T) {
	pending := newFakeClient("")
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending)

	loginID := newLoginID(t)
	ctx := context.Background()
	if err := n.LoginStart(ctx, loginID, "code"); err != nil {
		t.Fatal(err)
	}
	if err := n.LoginInput(ctx, loginID, map[string]string{"phone": "12"}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("short phone err = %v", err)
	}
	if err := n.LoginInput(ctx, loginID, map[string]string{"phone": "15551234567"}); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := pending.phoneCalls(); len(got) != 1 {
		t.Fatalf("PairPhone calls = %v", got)
	}
	if err := n.LoginInput(ctx, loginID, map[string]string{"phone": "15551234567"}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("second input err = %v", err)
	}
}

func TestPairingFailureFailsLogin(t *testing.T) {
	pending := newFakeClient("")
	pending.pairErr = errors.New("rejected")
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending)

	loginID := newLoginID(t)
	ctx := context.Background()
	if err := n.LoginStart(ctx, loginID, "code"); err != nil {
		t.Fatal(err)
	}
	if err := n.LoginInput(ctx, loginID, map[string]string{"phone": "15551234567"}); err != nil {
		t.Fatalf("LoginInput: %v", err)
	}
	if got := sink.lastFailure(); got != "pairing_failed" {
		t.Fatalf("failure code = %q", got)
	}
}

type fencedLoginStore struct {
	network.AccountStore
	promoteErr       error
	deleteAccountErr error
}

func (s *fencedLoginStore) DeletePending(context.Context, string, string) error {
	return network.ErrAccountFenced
}

func (s *fencedLoginStore) PromotePending(ctx context.Context, networkID, loginID, accountID string) error {
	if s.promoteErr != nil {
		return s.promoteErr
	}
	return s.AccountStore.PromotePending(ctx, networkID, loginID, accountID)
}

func (s *fencedLoginStore) DeleteAccount(ctx context.Context, networkID, accountID string) error {
	if s.deleteAccountErr != nil {
		return s.deleteAccountErr
	}
	return s.AccountStore.DeleteAccount(ctx, networkID, accountID)
}

func TestLoginFailureSendsTerminalStepWhenPendingDeletionFenced(t *testing.T) {
	for _, promote := range []bool{false, true} {
		t.Run(map[bool]string{false: "failure", true: "promotion failure"}[promote], func(t *testing.T) {
			accounts := &fencedLoginStore{AccountStore: newTestAccounts(t), promoteErr: network.ErrAccountFenced}
			pending := newFakeClient(aliceJID)
			sink := &recordingSink{}
			n := newTestNetwork(t, accounts, sink, pending)
			ctx := context.Background()
			loginID := newLoginID(t)
			if err := n.LoginStart(ctx, loginID, "code"); err != nil {
				t.Fatal(err)
			}
			var err error
			if promote {
				err = n.promote(ctx, loginID)
			} else {
				err = n.failLogin(ctx, loginID, "network")
			}
			if err != nil {
				t.Fatalf("ending login: %v", err)
			}
			steps := sink.allSteps()
			if len(steps) != 2 {
				t.Fatalf("steps = %#v, want initial step and one failure", steps)
			}
			failure, ok := steps[1].(network.Failed)
			want := "network"
			if promote {
				want = "storage"
			}
			if !ok || failure.Code != want {
				t.Fatalf("terminal step = %#v, want failure %q", steps[1], want)
			}
		})
	}
}

func TestLoginCancelSendsTerminalStepWhenPendingDeletionFenced(t *testing.T) {
	accounts := &fencedLoginStore{AccountStore: newTestAccounts(t)}
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink, newFakeClient(""))
	ctx := context.Background()
	loginID := newLoginID(t)
	if err := n.LoginStart(ctx, loginID, "code"); err != nil {
		t.Fatal(err)
	}
	if err := n.LoginCancel(ctx, loginID); err != nil {
		t.Fatal(err)
	}
	steps := sink.allSteps()
	if len(steps) != 2 {
		t.Fatalf("steps = %#v, want initial step and one cancellation", steps)
	}
	if _, ok := steps[1].(network.Cancelled); !ok {
		t.Fatalf("terminal step = %#v, want cancellation", steps[1])
	}
}

func TestDiscardPromotedSendsFailureWhenAccountDeletionFenced(t *testing.T) {
	accounts := &fencedLoginStore{AccountStore: newTestAccounts(t), deleteAccountErr: network.ErrAccountFenced}
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink)
	sess, err := n.session()
	if err != nil {
		t.Fatal(err)
	}
	if err := n.discardPromoted(context.Background(), sess, newLoginID(t), aliceJID, nil); err != nil {
		t.Fatal(err)
	}
	steps := sink.allSteps()
	if len(steps) != 1 {
		t.Fatalf("steps = %#v, want one failure", steps)
	}
	if failure, ok := steps[0].(network.Failed); !ok || failure.Code != "storage" {
		t.Fatalf("terminal step = %#v, want storage failure", steps[0])
	}
}

func TestDuplicateAccountIsRefused(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	existing := newFakeClient(aliceJID)
	pending := newFakeClient("")
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink, existing, pending)

	loginID := newLoginID(t)
	if err := n.LoginStart(context.Background(), loginID, "qr"); err != nil {
		t.Fatal(err)
	}
	pending.jid = mustJID(aliceJID)
	pending.emit(&events.PairSuccess{ID: mustJID(aliceJID)})
	waitUntil(t, "already_linked", func() bool { return sink.lastFailure() != "" })

	if got := sink.lastFailure(); got != "already_linked" {
		t.Fatalf("failure code = %q", got)
	}
	if _, _, logouts := pending.counts(); logouts != 1 {
		t.Fatalf("new device logouts = %d, want 1", logouts)
	}
	index, err := accounts.OpenAccount(context.Background(), NetworkID, indexAccountID)
	if err != nil {
		t.Fatal(err)
	}
	if rows := countRows(t, index); rows != 1 {
		t.Fatalf("index rows = %d, want 1", rows)
	}
}

func countRows(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestConnectionEventsMapToStates(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	sink := &recordingSink{}
	newTestNetwork(t, accounts, sink, alice)

	alice.emit(&events.Connected{})
	alice.emit(&events.Disconnected{})
	alice.emit(&events.StreamReplaced{})
	alice.emit(&events.LoggedOut{})

	want := []network.AccountStatus{
		network.AccountConnecting, // start
		network.AccountConnected,
		network.AccountConnecting,
		network.AccountConnecting,
		network.AccountLoggedOut,
	}
	got := sink.stateSequence()
	if len(got) != len(want) {
		t.Fatalf("states = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("states = %v, want %v", got, want)
		}
	}
}

func TestLogoutIsIdempotent(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink, alice)

	ctx := context.Background()
	if err := n.Logout(ctx, aliceJID); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if err := n.Logout(ctx, aliceJID); !errors.Is(err, network.ErrUnknownAccount) {
		t.Fatalf("second Logout err = %v, want ErrUnknownAccount", err)
	}
	if _, _, logouts := alice.counts(); logouts != 1 {
		t.Fatalf("device logouts = %d, want 1", logouts)
	}
	if _, ok := n.accountByID(aliceJID); ok {
		t.Fatal("account still indexed after logout")
	}
	index, err := accounts.OpenAccount(ctx, NetworkID, indexAccountID)
	if err != nil {
		t.Fatal(err)
	}
	if rows := countRows(t, index); rows != 0 {
		t.Fatalf("index rows = %d", rows)
	}
	last := sink.allStates()[len(sink.allStates())-1]
	if last.State != network.AccountLoggedOut {
		t.Fatalf("last state = %s", last.State)
	}
}

func TestLogoutUnknownAccountReturnsSentinel(t *testing.T) {
	accounts := newTestAccounts(t)
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink)

	ctx := context.Background()
	if err := n.Logout(ctx, aliceJID); !errors.Is(err, network.ErrUnknownAccount) {
		t.Fatalf("Logout of unknown account err = %v, want ErrUnknownAccount", err)
	}
	if len(sink.allStates()) != 0 {
		t.Fatalf("unknown logout emitted states: %+v", sink.allStates())
	}
}

func TestPauseQueuesEventsUntilResume(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink, alice)

	ctx := context.Background()
	if err := n.Pause(ctx); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if !n.isPaused() {
		t.Fatal("network not paused")
	}
	alice.emit(&events.Connected{})
	alice.emit(&events.Connected{})
	if got := len(n.queue); got != 2 {
		t.Fatalf("queued = %d, want 2", got)
	}
	if last := sink.allStates()[len(sink.allStates())-1]; last.State != network.AccountPaused {
		t.Fatalf("paused state = %s", last.State)
	}

	if err := n.Resume(ctx); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if got := len(n.queue); got != 0 || n.isPaused() {
		t.Fatalf("after resume queued = %d paused = %v", got, n.isPaused())
	}
	if last := sink.allStates()[len(sink.allStates())-1]; last.State != network.AccountConnected {
		t.Fatalf("resumed state = %s", last.State)
	}
}

func TestPauseQueueOverflowDisconnectsAndResumeReconnects(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink, alice)

	ctx := context.Background()
	if err := n.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	for range maxQueuedEvents + 1 {
		alice.emit(&events.Connected{})
	}
	if got := len(n.queue); got != maxQueuedEvents {
		t.Fatalf("queued = %d, want %d", got, maxQueuedEvents)
	}
	waitUntil(t, "overflow disconnect", func() bool {
		_, disconnects, _ := alice.counts()
		return disconnects > 0
	})

	before, _, _ := alice.counts()
	if err := n.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	after, _, _ := alice.counts()
	if after != before+1 {
		t.Fatalf("connects before = %d after = %d, want one reconnect", before, after)
	}
}

func TestEmitFullHostPausesNetwork(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	sink := &recordingSink{eventErr: store.ErrFull}
	n := newTestNetwork(t, accounts, sink, newFakeClient(aliceJID))

	ev, err := network.NewEvent(NetworkID, aliceJID, network.EventRead, []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := n.emit(context.Background(), ev); !errors.Is(err, store.ErrFull) {
		t.Fatalf("emit err = %v", err)
	}
	if !n.isPaused() {
		t.Fatal("host-full error did not pause the network")
	}
}

func TestStopDisconnectsAndIsIdempotent(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice", bobJID: "Bob"})
	alice, bob := newFakeClient(aliceJID), newFakeClient(bobJID)
	sink := &recordingSink{}
	n := New()
	n.factory = factoryFor(alice, bob)
	if err := n.Start(context.Background(), sink, accounts); err != nil {
		t.Fatal(err)
	}
	if err := n.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := n.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	for _, c := range []*fakeClient{alice, bob} {
		if _, disconnects, _ := c.counts(); disconnects == 0 {
			t.Fatal("Stop left a client connected")
		}
	}
}

// setFastTimers shortens the retry backoff and pairing timeout for one test.
func setFastTimers(t *testing.T, pairingTTL time.Duration) {
	t.Helper()
	oldBase, oldTTL := connectRetryBase, pairingCodeTTL
	connectRetryBase, pairingCodeTTL = time.Millisecond, pairingTTL
	t.Cleanup(func() { connectRetryBase, pairingCodeTTL = oldBase, oldTTL })
}

func lastStatus(s *recordingSink) network.AccountStatus {
	states := s.allStates()
	if len(states) == 0 {
		return ""
	}
	return states[len(states)-1].State
}

// recordingStore wraps an AccountStore and records the accounts deleted through it.
type recordingStore struct {
	network.AccountStore
	mu      sync.Mutex
	deleted []string
}

func (s *recordingStore) DeleteAccount(ctx context.Context, networkID, accountID string) error {
	s.mu.Lock()
	s.deleted = append(s.deleted, accountID)
	s.mu.Unlock()
	return s.AccountStore.DeleteAccount(ctx, networkID, accountID)
}

func (s *recordingStore) deletedIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.deleted...)
}

func TestFailedInitialConnectIsRetried(t *testing.T) {
	setFastTimers(t, time.Minute)
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	alice.failConnects = 2
	sink := &recordingSink{}
	newTestNetwork(t, accounts, sink, alice)

	waitUntil(t, "third connect", func() bool { c, _, _ := alice.counts(); return c == 3 })
	for _, st := range sink.allStates() {
		if st.State == network.AccountBadCredentials {
			t.Fatalf("bad_credentials after a retry that succeeded: %v", sink.stateSequence())
		}
	}
}

func TestConnectGivesUpAfterFiveAttempts(t *testing.T) {
	setFastTimers(t, time.Minute)
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	alice.failConnects = 100
	sink := &recordingSink{}
	newTestNetwork(t, accounts, sink, alice)

	waitUntil(t, "retry budget exhausted", func() bool { c, _, _ := alice.counts(); return c == maxConnectAttempts })
	time.Sleep(30 * time.Millisecond)
	if got := lastStatus(sink); got != network.AccountConnecting {
		t.Fatalf("state = %s, want connecting", got)
	}
	if c, _, _ := alice.counts(); c != maxConnectAttempts {
		t.Fatalf("connect attempts = %d, want %d", c, maxConnectAttempts)
	}
}

func TestActivationAfterQRReportsConnectingUntilConnectedEvent(t *testing.T) {
	pending := newFakeClient("")
	pending.jid = mustJID(aliceJID)
	account := newFakeClient(aliceJID)
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending, account)

	if err := n.LoginStart(context.Background(), newLoginID(t), "qr"); err != nil {
		t.Fatal(err)
	}
	pending.qr <- whatsmeow.QRChannelSuccess
	waitUntil(t, "complete", func() bool { return len(sink.allSteps()) == 1 })
	waitUntil(t, "connecting state", func() bool { return lastStatus(sink) == network.AccountConnecting })
	if got := lastStatus(sink); got != network.AccountConnecting {
		t.Fatalf("activation reported %s before the Connected event", got)
	}
	account.emit(&events.Connected{})
	if got := lastStatus(sink); got != network.AccountConnected {
		t.Fatalf("state after Connected = %s", got)
	}
}

func TestActivationFactoryFailureDiscardsAccount(t *testing.T) {
	accounts := &recordingStore{AccountStore: newTestAccounts(t)}
	pending := newFakeClient("")
	pending.jid = mustJID(aliceJID)
	pending.pushName = "Alice"
	sink := &recordingSink{}
	n := New()
	n.factory = factoryFor(pending) // the second factory call (the account) fails
	if err := n.Start(context.Background(), sink, accounts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Stop(context.Background()) })

	if err := n.LoginStart(context.Background(), newLoginID(t), "qr"); err != nil {
		t.Fatal(err)
	}
	pending.qr <- whatsmeow.QRChannelSuccess
	waitUntil(t, "storage failure", func() bool { return sink.lastFailure() != "" })
	if got := sink.lastFailure(); got != "storage" {
		t.Fatalf("failure code = %q", got)
	}
	waitUntil(t, "account deleted", func() bool { return len(accounts.deletedIDs()) == 1 })
	if _, ok := n.accountByID(aliceJID); ok {
		t.Fatal("failed activation left the account indexed")
	}
}

func TestIndexInsertFailureDiscardsAccount(t *testing.T) {
	ctx := context.Background()
	accounts := &recordingStore{AccountStore: newTestAccounts(t)}
	pending := newFakeClient("")
	pending.jid = mustJID(aliceJID)
	account := newFakeClient(aliceJID)
	sink := &recordingSink{}
	n := newTestNetworkNoLogin(t, accounts, sink, pending, account)

	index, err := accounts.OpenAccount(ctx, NetworkID, indexAccountID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := index.ExecContext(ctx, `DROP TABLE accounts`); err != nil {
		t.Fatal(err)
	}
	if err := n.LoginStart(ctx, newLoginID(t), "qr"); err != nil {
		t.Fatal(err)
	}
	pending.qr <- whatsmeow.QRChannelSuccess
	waitUntil(t, "storage failure", func() bool { return sink.lastFailure() != "" })
	if got := sink.lastFailure(); got != "storage" {
		t.Fatalf("failure code = %q", got)
	}
	waitUntil(t, "account deleted", func() bool { return len(accounts.deletedIDs()) == 1 })
	if _, _, logouts := account.counts(); logouts != 1 {
		t.Fatalf("account device logouts = %d, want 1", logouts)
	}
}

// newTestNetworkNoLogin starts a network like newTestNetwork; it exists so a test can alter the
// index before a login starts.
func newTestNetworkNoLogin(t *testing.T, accounts network.AccountStore, sink network.EventSink, clients ...*fakeClient) *Network {
	t.Helper()
	return newTestNetwork(t, accounts, sink, clients...)
}

func TestPairingCodeTimesOut(t *testing.T) {
	setFastTimers(t, 20*time.Millisecond)
	pending := newFakeClient("")
	sink := &recordingSink{}
	n := newTestNetwork(t, newTestAccounts(t), sink, pending)

	loginID := newLoginID(t)
	ctx := context.Background()
	if err := n.LoginStart(ctx, loginID, "code"); err != nil {
		t.Fatal(err)
	}
	if err := n.LoginInput(ctx, loginID, map[string]string{"phone": "15551234567"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "timeout", func() bool { return sink.lastFailure() != "" })
	if got := sink.lastFailure(); got != "timeout" {
		t.Fatalf("failure code = %q", got)
	}
	if _, disconnects, _ := pending.counts(); disconnects == 0 {
		t.Fatal("timed-out pairing left its client running")
	}
}

func TestConnectFailureAndBanMapping(t *testing.T) {
	cases := []struct {
		name string
		evt  any
		want network.AccountStatus
	}{
		{"service unavailable retries", &events.ConnectFailure{Reason: events.ConnectFailureServiceUnavailable}, network.AccountConnecting},
		{"logged out", &events.ConnectFailure{Reason: events.ConnectFailureLoggedOut}, network.AccountLoggedOut},
		{"temporary ban", &events.TemporaryBan{}, network.AccountConnecting},
		{"client outdated", &events.ClientOutdated{}, network.AccountConnecting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setFastTimers(t, time.Minute)
			accounts := newTestAccounts(t)
			seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
			alice := newFakeClient(aliceJID)
			sink := &recordingSink{}
			newTestNetwork(t, accounts, sink, alice)

			alice.emit(tc.evt)
			if tc.name == "service unavailable retries" {
				waitUntil(t, "retry connect", func() bool { c, _, _ := alice.counts(); return c == 2 })
			}
			waitUntil(t, "state", func() bool { return lastStatus(sink) == tc.want })
		})
	}
}

func TestPermanentDisconnectHoldsScheduledRetryAndOverflowResume(t *testing.T) {
	for _, evt := range []any{&events.StreamReplaced{}, &events.TemporaryBan{}, &events.ClientOutdated{}} {
		t.Run(fmt.Sprintf("%T", evt), func(t *testing.T) {
			setFastTimers(t, time.Minute)
			accounts := &recordingStore{AccountStore: newTestAccounts(t)}
			seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
			alice := newFakeClient(aliceJID)
			sink := &recordingSink{}
			n := newTestNetwork(t, accounts, sink, alice)
			retryReady := make(chan struct{})
			releaseRetry := make(chan struct{})
			retryFired := make(chan struct{})
			n.runRetry = func(ctx context.Context, _ time.Duration, retry func()) {
				close(retryReady)
				select {
				case <-ctx.Done():
					return
				case <-releaseRetry:
					retry()
					close(retryFired)
				}
			}
			alice.emit(&events.Connected{})
			alice.emit(&events.ConnectFailure{Reason: events.ConnectFailureServiceUnavailable})
			<-retryReady
			if err := n.Pause(context.Background()); err != nil {
				t.Fatal(err)
			}
			acct, _ := n.accountByID(aliceJID)
			alice.emit(&events.Connected{})
			for i := 1; i < maxQueuedEvents; i++ {
				alice.emit(&events.Disconnected{})
			}
			alice.emit(evt)
			close(releaseRetry)
			<-retryFired
			if c, _, _ := alice.counts(); c != 1 {
				t.Fatalf("connects after paused retry = %d, want 1", c)
			}
			if n.canReconnect(acct, alice) {
				t.Fatal("held account can reconnect while paused")
			}
			if err := n.Resume(context.Background()); err != nil {
				t.Fatal(err)
			}
			alice.emit(&events.Connected{})
			if c, _, _ := alice.counts(); c != 1 {
				t.Fatalf("connects = %d, want 1", c)
			}
			if got := lastStatus(sink); got != network.AccountConnecting {
				t.Fatalf("state = %s, want connecting", got)
			}
			db, err := accounts.OpenAccount(context.Background(), NetworkID, aliceJID)
			if err != nil {
				t.Fatal(err)
			}
			var devices int
			if err := db.QueryRow(`SELECT COUNT(*) FROM whatsmeow_device`).Scan(&devices); err != nil || devices != 1 {
				t.Fatalf("held identity count = %d, error = %v", devices, err)
			}
			alice.emit(&events.LoggedOut{})
			alice.emit(&events.Connected{})
			if got := lastStatus(sink); got != network.AccountLoggedOut {
				t.Fatalf("provider logout state = %s", got)
			}
			if err := n.Logout(context.Background(), aliceJID); err != nil {
				t.Fatal(err)
			}
			if got := lastStatus(sink); got != network.AccountLoggedOut {
				t.Fatalf("explicit logout state = %s", got)
			}
			if ids := accounts.deletedIDs(); len(ids) != 1 || ids[0] != aliceJID {
				t.Fatalf("deleted accounts = %v", ids)
			}
		})
	}
}

func TestConfirmedLogoutSurvivesFullPauseQueue(t *testing.T) {
	for _, evt := range []any{
		&events.LoggedOut{},
		&events.ConnectFailure{Reason: events.ConnectFailureLoggedOut},
	} {
		t.Run(fmt.Sprintf("%T", evt), func(t *testing.T) {
			accounts := &recordingStore{AccountStore: newTestAccounts(t)}
			seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
			alice := newFakeClient(aliceJID)
			sink := &recordingSink{}
			n := newTestNetwork(t, accounts, sink, alice)
			alice.emit(&events.Connected{})
			alice.emit(&events.StreamReplaced{})
			if err := n.Pause(context.Background()); err != nil {
				t.Fatal(err)
			}
			alice.emit(&events.Connected{})
			for i := 1; i < maxQueuedEvents; i++ {
				alice.emit(&events.Disconnected{})
			}
			alice.emit(evt)
			alice.emit(&events.TemporaryBan{})
			if err := n.Resume(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := lastStatus(sink); got != network.AccountLoggedOut {
				t.Fatalf("state on resume = %s, want logged out", got)
			}
			alice.emit(&events.Connected{})
			if got := lastStatus(sink); got != network.AccountLoggedOut {
				t.Fatalf("state after delayed connected = %s", got)
			}
			if err := n.Logout(context.Background(), aliceJID); err != nil {
				t.Fatal(err)
			}
			if ids := accounts.deletedIDs(); len(ids) != 1 || ids[0] != aliceJID {
				t.Fatalf("deleted accounts = %v", ids)
			}
		})
	}
}

type blockingConnectedSink struct {
	*recordingSink
	entered chan struct{}
	release chan struct{}
}

func (s *blockingConnectedSink) AccountState(ctx context.Context, state network.AccountState) error {
	if state.State == network.AccountConnected {
		close(s.entered)
		<-s.release
	}
	return s.recordingSink.AccountState(ctx, state)
}

func TestHoldPublicationWaitsForInFlightConnected(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	sink := &blockingConnectedSink{recordingSink: &recordingSink{}, entered: make(chan struct{}), release: make(chan struct{})}
	n := newTestNetwork(t, accounts, sink, alice)
	connectedDone := make(chan struct{})
	go func() { alice.emit(&events.Connected{}); close(connectedDone) }()
	<-sink.entered
	holdDone := make(chan struct{})
	go func() { alice.emit(&events.StreamReplaced{}); close(holdDone) }()
	acct, _ := n.accountByID(aliceJID)
	waitUntil(t, "hold intake", func() bool {
		n.mu.Lock()
		defer n.mu.Unlock()
		return acct.held
	})
	close(sink.release)
	<-connectedDone
	<-holdDone
	if got := lastStatus(sink.recordingSink); got != network.AccountConnecting {
		t.Fatalf("state immediately after hold publication = %s", got)
	}
	alice.emit(&events.Connected{})
	if got := lastStatus(sink.recordingSink); got != network.AccountConnecting {
		t.Fatalf("state after delayed connected = %s", got)
	}
}

func TestPushNameUpdatesIndexAndState(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	sink := &recordingSink{}
	newTestNetwork(t, accounts, sink, alice)

	alice.emit(&events.PushName{JID: mustJID(aliceJID), NewPushName: "Alice Smith"})
	waitUntil(t, "renamed state", func() bool {
		states := sink.allStates()
		return len(states) > 0 && states[len(states)-1].DisplayName == "Alice Smith"
	})
	index, err := accounts.OpenAccount(context.Background(), NetworkID, indexAccountID)
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if err := index.QueryRow(`SELECT display_name FROM accounts WHERE id = ?`, aliceJID).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "Alice Smith" {
		t.Fatalf("index display name = %q", name)
	}
}

func TestOneAccountFailureDoesNotAbortStart(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice", bobJID: "Bob"})
	bob := newFakeClient(bobJID)
	sink := &recordingSink{}
	n := New()
	var mu sync.Mutex
	calls := 0
	n.factory = func(context.Context, *sql.DB) (waClient, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return nil, errors.New("corrupt account store")
		}
		return bob, nil
	}
	if err := n.Start(context.Background(), sink, accounts); err != nil {
		t.Fatalf("Start aborted on one account: %v", err)
	}
	t.Cleanup(func() { _ = n.Stop(context.Background()) })

	if c, _, _ := bob.counts(); c != 1 {
		t.Fatalf("bob connects = %d", c)
	}
	var aliceConnecting bool
	for _, st := range sink.allStates() {
		if st.AccountID == aliceJID && st.State == network.AccountConnecting {
			aliceConnecting = true
		}
	}
	if !aliceConnecting {
		t.Fatalf("alice not reported connecting: %+v", sink.allStates())
	}
}

func TestQueuedAndHostFullEventsAreNotAcked(t *testing.T) {
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	alice := newFakeClient(aliceJID)
	sink := &recordingSink{}
	n := newTestNetwork(t, accounts, sink, alice)

	if !alice.emit(&events.Connected{}) {
		t.Fatal("a live connection event was not acked")
	}
	sink.mu.Lock()
	sink.eventErr = store.ErrFull
	sink.mu.Unlock()
	if alice.emit(messageEventFor(aliceJID, "M-full")) {
		t.Fatal("host-full event was acked")
	}
	if !n.isPaused() {
		t.Fatal("host-full did not pause the network")
	}

	// Paused: every event is held and must not be acked, including the overflow drops.
	if err := n.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	sink.eventErr = nil
	sink.mu.Unlock()
	if err := n.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := range maxQueuedEvents + 1 {
		if alice.emit(&events.Connected{}) {
			t.Fatalf("paused event %d was acked", i)
		}
	}
}

// messageEventFor is a direct text message from a contact, so the inbound lane emits an event.
func messageEventFor(accountID, id string) *events.Message {
	text := "hello"
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: mustJID(bobJID), Sender: mustJID(bobJID)},
			ID:            id,
			Timestamp:     time.Now(),
		},
		Message: &waE2E.Message{Conversation: &text},
	}
}
