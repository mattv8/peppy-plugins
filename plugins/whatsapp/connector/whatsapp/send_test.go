// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/mattv8/peppy/services/connector/bridge/network"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const carolGroupJID = "120363000000000001@g.us"

// sendClient records every SendMessage call and returns a configured result.
type sendClient struct {
	*fakeClient
	sendMu sync.Mutex
	sends  []sentCall
	resp   whatsmeow.SendResponse
	err    error
}

type sentCall struct {
	to  types.JID
	msg *waE2E.Message
	id  types.MessageID
}

func (c *sendClient) SendMessage(_ context.Context, to types.JID, msg *waE2E.Message, id types.MessageID) (whatsmeow.SendResponse, error) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.sends = append(c.sends, sentCall{to: to, msg: msg, id: id})
	return c.resp, c.err
}

func (c *sendClient) sendCalls() []sentCall {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	return append([]sentCall(nil), c.sends...)
}

// newSendNetwork starts a send-enabled network with one account. The account is connected
// unless connected is false.
func newSendNetwork(t *testing.T, client *sendClient, connected bool) (*Network, *recordingSink) {
	t.Helper()
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	sink := &recordingSink{}
	n := New(WithSendSupported(true))
	n.factory = func(context.Context, *sql.DB) (waClient, error) { return client, nil }
	if err := n.Start(context.Background(), sink, accounts); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = n.Stop(context.Background()) })
	if connected {
		client.emit(&events.Connected{})
		waitUntil(t, "account connected", func() bool { return hasState(sink, network.AccountConnected) })
	}
	return n, sink
}

func hasState(sink *recordingSink, status network.AccountStatus) bool {
	for _, s := range sink.stateSequence() {
		if s == status {
			return true
		}
	}
	return false
}

// eventCount reports how many network events the host sink has persisted.
func (s *recordingSink) eventCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.events)
}

// lastEvent returns the most recently persisted event.
func (s *recordingSink) lastEvent() network.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events[len(s.events)-1]
}

func newSendClient() *sendClient {
	return &sendClient{fakeClient: newFakeClient(aliceJID)}
}

func sendReq(t *testing.T, conversation, text, replyTo string) network.SendRequest {
	t.Helper()
	req, err := network.NewSendRequest(uuid.NewString(), NetworkID, aliceJID, conversation, text, replyTo)
	if err != nil {
		t.Fatalf("NewSendRequest: %v", err)
	}
	return req
}

func TestSendSingleAttemptReportsSent(t *testing.T) {
	client := newSendClient()
	n, _ := newSendNetwork(t, client, true)
	req := sendReq(t, bobJID, "hello", "")

	res := n.Send(context.Background(), req)

	if res.Outcome != network.SendSent {
		t.Fatalf("outcome = %q (%s), want sent", res.Outcome, res.ErrorCode)
	}
	id := sendMessageID(req.RequestID)
	if want := bobJID + "/" + string(id); res.RemoteID != want {
		t.Fatalf("remote id = %q, want %q", res.RemoteID, want)
	}
	calls := client.sendCalls()
	if len(calls) != 1 {
		t.Fatalf("SendMessage calls = %d, want exactly 1", len(calls))
	}
	if calls[0].to.String() != bobJID || calls[0].id != id {
		t.Fatalf("sent to %s with id %s, want %s with %s", calls[0].to, calls[0].id, bobJID, id)
	}
	if got := calls[0].msg.GetConversation(); got != "hello" {
		t.Fatalf("conversation text = %q, want hello", got)
	}
}

func TestSendDisconnectAfterWriteIsUnknown(t *testing.T) {
	client := newSendClient()
	client.err = &whatsmeow.DisconnectedError{Action: "message send"}
	n, _ := newSendNetwork(t, client, true)
	result := n.Send(context.Background(), sendReq(t, bobJID, "hello", ""))
	if result.Outcome != network.SendUnknown || len(client.sendCalls()) != 1 {
		t.Fatalf("outcome = %q, calls = %d", result.Outcome, len(client.sendCalls()))
	}
}

func TestSendQuotesKnownSenderOfReplyTarget(t *testing.T) {
	client := newSendClient()
	n, sink := newSendNetwork(t, client, true)
	// An incoming message from Bob teaches the account index who wrote it.
	inbound := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: mustJID(bobJID), Sender: mustJID(bobJID)},
			ID:            "INBOUND1",
		},
		Message: &waE2E.Message{Conversation: sendStringPtr("question")},
	}
	client.emit(inbound)
	waitUntil(t, "inbound message stored", func() bool { return sink.eventCount() > 0 })

	req := sendReq(t, bobJID, "answer", bobJID+"/INBOUND1")
	res := n.Send(context.Background(), req)

	if res.Outcome != network.SendSent {
		t.Fatalf("outcome = %q (%s), want sent", res.Outcome, res.ErrorCode)
	}
	calls := client.sendCalls()
	if len(calls) != 1 {
		t.Fatalf("SendMessage calls = %d, want 1", len(calls))
	}
	ext := calls[0].msg.GetExtendedTextMessage()
	if ext == nil || ext.GetText() != "answer" {
		t.Fatalf("message = %v, want extended text answer", calls[0].msg)
	}
	ctxInfo := ext.GetContextInfo()
	if ctxInfo.GetStanzaID() != "INBOUND1" || ctxInfo.GetParticipant() != bobJID {
		t.Fatalf("quote = %q by %q, want INBOUND1 by %s", ctxInfo.GetStanzaID(), ctxInfo.GetParticipant(), bobJID)
	}
}

func TestSendWithReplyTargetFromAnotherChatSendsWithoutQuote(t *testing.T) {
	client := newSendClient()
	n, sink := newSendNetwork(t, client, true)
	// Bob's message is indexed in his own chat; a reply to it must not quote into the group.
	client.emit(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: mustJID(bobJID), Sender: mustJID(bobJID)},
			ID:            "CROSS1",
		},
		Message: &waE2E.Message{Conversation: sendStringPtr("question")},
	})
	waitUntil(t, "inbound message stored", func() bool { return sink.eventCount() > 0 })

	res := n.Send(context.Background(), sendReq(t, carolGroupJID, "answer", bobJID+"/CROSS1"))

	if res.Outcome != network.SendSent {
		t.Fatalf("outcome = %q (%s), want sent", res.Outcome, res.ErrorCode)
	}
	calls := client.sendCalls()
	if len(calls) != 1 || calls[0].msg.GetExtendedTextMessage() != nil {
		t.Fatalf("want one plain send without a quote, got %d calls", len(calls))
	}
	if calls[0].msg.GetConversation() != "answer" {
		t.Fatalf("text = %q, want answer", calls[0].msg.GetConversation())
	}
}

func TestSendWithUnknownReplyTargetSendsWithoutQuote(t *testing.T) {
	client := newSendClient()
	n, _ := newSendNetwork(t, client, true)

	res := n.Send(context.Background(), sendReq(t, bobJID, "answer", bobJID+"/NOSUCH"))

	if res.Outcome != network.SendSent {
		t.Fatalf("outcome = %q (%s), want sent", res.Outcome, res.ErrorCode)
	}
	calls := client.sendCalls()
	if len(calls) != 1 || calls[0].msg.GetExtendedTextMessage() != nil {
		t.Fatalf("want one plain send without a quote, got %d calls", len(calls))
	}
	if calls[0].msg.GetConversation() != "answer" {
		t.Fatalf("text = %q, want answer", calls[0].msg.GetConversation())
	}
}

func TestSendRefusesUnsupportedConversations(t *testing.T) {
	cases := map[string]string{
		"status":     "status@broadcast",
		"broadcast":  "123456789@broadcast",
		"newsletter": "120363000000000002@newsletter",
		"garbage":    "not a jid",
	}
	for name, ref := range cases {
		t.Run(name, func(t *testing.T) {
			client := newSendClient()
			n, _ := newSendNetwork(t, client, true)
			req := sendReq(t, "x", "hello", "")
			req.ConversationRef = ref

			res := n.Send(context.Background(), req)

			if res.Outcome != network.SendFailed || res.ErrorCode != "conversation_unavailable" {
				t.Fatalf("result = %+v, want failed conversation_unavailable", res)
			}
			if got := len(client.sendCalls()); got != 0 {
				t.Fatalf("SendMessage calls = %d, want 0", got)
			}
		})
	}
}

func TestSendToGroupIsAllowed(t *testing.T) {
	client := newSendClient()
	n, _ := newSendNetwork(t, client, true)

	res := n.Send(context.Background(), sendReq(t, carolGroupJID, "hi group", ""))

	if res.Outcome != network.SendSent {
		t.Fatalf("outcome = %q (%s), want sent", res.Outcome, res.ErrorCode)
	}
}

func TestSendRejectsUnavailableAccount(t *testing.T) {
	t.Run("unknown account", func(t *testing.T) {
		client := newSendClient()
		n, _ := newSendNetwork(t, client, true)
		req := sendReq(t, bobJID, "hello", "")
		req.AccountID = "15550000000@s.whatsapp.net"

		res := n.Send(context.Background(), req)

		if res.Outcome != network.SendFailed || res.ErrorCode != "account_unavailable" {
			t.Fatalf("result = %+v, want failed account_unavailable", res)
		}
		if got := len(client.sendCalls()); got != 0 {
			t.Fatalf("SendMessage calls = %d, want 0", got)
		}
	})
	t.Run("not connected", func(t *testing.T) {
		client := newSendClient()
		n, _ := newSendNetwork(t, client, false)

		res := n.Send(context.Background(), sendReq(t, bobJID, "hello", ""))

		if res.Outcome != network.SendFailed || res.ErrorCode != "account_unavailable" {
			t.Fatalf("result = %+v, want failed account_unavailable", res)
		}
		if got := len(client.sendCalls()); got != 0 {
			t.Fatalf("SendMessage calls = %d, want 0", got)
		}
	})
}

func TestSendRejectsInvalidRequest(t *testing.T) {
	client := newSendClient()
	n, _ := newSendNetwork(t, client, true)
	req := network.SendRequest{RequestID: "not-a-uuid", Network: NetworkID, AccountID: aliceJID, ConversationRef: bobJID, Text: "hi"}

	res := n.Send(context.Background(), req)

	if res.Outcome != network.SendFailed || res.ErrorCode != "invalid_request" {
		t.Fatalf("result = %+v, want failed invalid_request", res)
	}
	if got := len(client.sendCalls()); got != 0 {
		t.Fatalf("SendMessage calls = %d, want 0", got)
	}
}

func TestSendMapsPreSendErrorsToFailed(t *testing.T) {
	cases := map[string]struct {
		err  error
		code string
	}{
		"not logged in": {whatsmeow.ErrNotLoggedIn, "not_logged_in"},
		"not connected": {whatsmeow.ErrNotConnected, "not_connected"},
		"client is nil": {whatsmeow.ErrClientIsNil, "not_connected"},
		"wrapped login": {errors.Join(errors.New("ctx"), whatsmeow.ErrNotLoggedIn), "not_logged_in"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			client := newSendClient()
			client.err = tc.err
			n, _ := newSendNetwork(t, client, true)

			res := n.Send(context.Background(), sendReq(t, bobJID, "hello", ""))

			if res.Outcome != network.SendFailed || res.ErrorCode != tc.code {
				t.Fatalf("result = %+v, want failed %s", res, tc.code)
			}
			if got := len(client.sendCalls()); got != 1 {
				t.Fatalf("SendMessage calls = %d, want 1", got)
			}
		})
	}
}

func TestSendMapsAmbiguousErrorsToUnknown(t *testing.T) {
	cases := map[string]error{
		"deadline":      context.DeadlineExceeded,
		"cancelled":     context.Canceled,
		"message timed": whatsmeow.ErrMessageTimedOut,
		"disconnected":  whatsmeow.ErrIQDisconnected,
		"unexpected":    errors.New("socket reset"),
	}
	for name, sendErr := range cases {
		t.Run(name, func(t *testing.T) {
			client := newSendClient()
			client.err = sendErr
			n, _ := newSendNetwork(t, client, true)

			res := n.Send(context.Background(), sendReq(t, bobJID, "hello", ""))

			if res.Outcome != network.SendUnknown {
				t.Fatalf("outcome = %q, want unknown", res.Outcome)
			}
			if res.RemoteID != "" {
				t.Fatalf("remote id = %q on unknown outcome, want empty", res.RemoteID)
			}
			if got := len(client.sendCalls()); got != 1 {
				t.Fatalf("SendMessage calls = %d, want 1: an ambiguous send is never retried", got)
			}
		})
	}
}

func TestSentMessageEchoCarriesRequestID(t *testing.T) {
	client := newSendClient()
	n, sink := newSendNetwork(t, client, true)
	req := sendReq(t, bobJID, "hello", "")
	if res := n.Send(context.Background(), req); res.Outcome != network.SendSent {
		t.Fatalf("outcome = %q (%s), want sent", res.Outcome, res.ErrorCode)
	}

	// WhatsApp echoes the device's own message back to it, with the id of the send.
	client.emit(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: mustJID(bobJID), Sender: mustJID(aliceJID), IsFromMe: true},
			ID:            sendMessageID(req.RequestID),
		},
		Message: &waE2E.Message{Conversation: sendStringPtr("hello")},
	})
	waitUntil(t, "echo persisted", func() bool { return sink.eventCount() > 0 })

	var payload network.MessagePayload
	if err := json.Unmarshal(sink.lastEvent().Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.RequestID != req.RequestID || payload.Direction != network.DirectionOutgoing {
		t.Fatalf("echo request id = %q, direction = %q; want %q outgoing", payload.RequestID, payload.Direction, req.RequestID)
	}
}

func TestSendMessageIDIsDeterministic(t *testing.T) {
	first := uuid.NewString()
	second := uuid.NewString()

	id := sendMessageID(first)

	if again := sendMessageID(first); again != id {
		t.Fatalf("id changed between calls: %s then %s", id, again)
	}
	if other := sendMessageID(second); other == id {
		t.Fatalf("distinct request ids share id %s", id)
	}
	if !strings.HasPrefix(string(id), whatsmeow.WebMessageIDPrefix) {
		t.Fatalf("id %s lacks the web prefix %s", id, whatsmeow.WebMessageIDPrefix)
	}
	if len(id) != 22 {
		t.Fatalf("id %s has length %d, want 22", id, len(id))
	}
	if strings.ToUpper(string(id)) != string(id) {
		t.Fatalf("id %s is not upper case", id)
	}
}

func TestSendReusesDeterministicIDOnRepeatedRequest(t *testing.T) {
	client := newSendClient()
	client.err = errors.New("socket reset")
	n, _ := newSendNetwork(t, client, true)
	req := sendReq(t, bobJID, "hello", "")

	n.Send(context.Background(), req)
	n.Send(context.Background(), req)

	calls := client.sendCalls()
	if len(calls) != 2 || calls[0].id != calls[1].id {
		t.Fatalf("calls = %d, ids differ: a repeated request must carry the same WhatsApp id", len(calls))
	}
}
