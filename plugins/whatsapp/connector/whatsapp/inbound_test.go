// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mattv8/peppy/services/connector/bridge/network"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var (
	chatBob  = mustJID(bobJID)
	groupJID = mustJID("120363000000000001@g.us")
	ts       = time.UnixMilli(1700000000000)
)

// groupClient adds GetGroupInfo to the fake. The inbound lane looks it up by assertion.
type groupClient struct {
	*fakeClient
	mu    sync.Mutex
	info  *types.GroupInfo
	err   error
	calls int
}

func (g *groupClient) GetGroupInfo(context.Context, types.JID) (*types.GroupInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	return g.info, g.err
}

func (g *groupClient) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

// mediaClient serves fixed bytes from Download and records what it was asked for.
type mediaClient struct {
	*fakeClient
	mu         sync.Mutex
	data       []byte
	downloads  int
	downloaded whatsmeow.DownloadableMessage
}

func (m *mediaClient) Download(_ context.Context, msg whatsmeow.DownloadableMessage) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.downloads++
	m.downloaded = msg
	return m.data, nil
}

// inboundRig is a started network with one connected account (alice) and the sink that records
// what it emits.
type inboundRig struct {
	t      *testing.T
	net    *Network
	sink   *recordingSink
	client *fakeClient
}

func newInboundRig(t *testing.T) *inboundRig {
	t.Helper()
	sink := &recordingSink{}
	client := newFakeClient(aliceJID)
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	n := newTestNetwork(t, accounts, sink, client)
	return &inboundRig{t: t, net: n, sink: sink, client: client}
}

func (r *inboundRig) deliver(evt any) {
	r.client.emit(evt)
}

func (r *inboundRig) events() []network.Event {
	r.sink.mu.Lock()
	defer r.sink.mu.Unlock()
	return append([]network.Event(nil), r.sink.events...)
}

// kinds returns the event kinds in emission order.
func (r *inboundRig) kinds() []network.EventKind {
	var out []network.EventKind
	for _, ev := range r.events() {
		out = append(out, ev.Kind)
	}
	return out
}

// decode strictly decodes one event payload into T and validates it, as the host and Rust side do.
func decode[T interface{ Validate() error }](t *testing.T, ev network.Event) T {
	t.Helper()
	var out T
	dec := json.NewDecoder(bytes.NewReader(ev.Payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("strict decode of %s: %v", ev.Kind, err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("validate %s: %v", ev.Kind, err)
	}
	return out
}

func incomingDM(id, text string) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatBob, Sender: chatBob},
			ID:            id,
			PushName:      "Bob",
			Timestamp:     ts,
		},
		Message: &waE2E.Message{Conversation: strp(text)},
	}
}

func strp(s string) *string { return &s }

func TestIncomingTextEmitsConversationThenMessage(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(incomingDM("M1", "hello"))

	if got, want := r.kinds(), []network.EventKind{network.EventConversation, network.EventMessage}; !equalKinds(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	conv := decode[network.ConversationPayload](t, r.events()[0])
	if conv.ConversationRef != bobJID || conv.Type != network.ConversationDirect || conv.Title != "Bob" {
		t.Fatalf("conversation = %+v", conv)
	}
	msg := decode[network.MessagePayload](t, r.events()[1])
	if msg.MessageRef != bobJID+"/M1" || msg.ConversationRef != bobJID || msg.SenderRef != bobJID {
		t.Fatalf("message refs = %+v", msg)
	}
	if msg.Direction != network.DirectionIncoming || msg.Text != "hello" || msg.Placeholder != network.PlaceholderNone {
		t.Fatalf("message = %+v", msg)
	}
	if msg.SentAtMs != ts.UnixMilli() || msg.Imported || msg.RequestID != "" {
		t.Fatalf("message metadata = %+v", msg)
	}
}

func TestConversationIsEmittedOnlyWhenUnseenOrChanged(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(incomingDM("M1", "one"))
	r.deliver(incomingDM("M2", "two"))
	if got := countKind(r.kinds(), network.EventConversation); got != 1 {
		t.Fatalf("conversation events = %d, want 1", got)
	}
	renamed := incomingDM("M3", "three")
	renamed.Info.PushName = "Robert"
	r.deliver(renamed)
	if got := countKind(r.kinds(), network.EventConversation); got != 2 {
		t.Fatalf("conversation events after rename = %d, want 2", got)
	}
	if conv := decode[network.ConversationPayload](t, r.events()[len(r.events())-2]); conv.Title != "Robert" {
		t.Fatalf("renamed title = %q", conv.Title)
	}
}

func TestOwnPhoneMessageIsOutgoingWithReplyRef(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("M9", "reply")
	evt.Info.IsFromMe = true
	evt.Info.Sender = mustJID(aliceJID)
	evt.Message.ExtendedTextMessage = &waE2E.ExtendedTextMessage{
		Text:        strp("reply"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: strp("M1")},
	}
	evt.Message.Conversation = nil
	r.deliver(evt)

	msg := decode[network.MessagePayload](t, r.events()[len(r.events())-1])
	if msg.Direction != network.DirectionOutgoing || msg.SenderRef != aliceJID {
		t.Fatalf("direction/sender = %s/%s", msg.Direction, msg.SenderRef)
	}
	if msg.ReplyToRef != bobJID+"/M1" || msg.Text != "reply" {
		t.Fatalf("reply = %q text = %q", msg.ReplyToRef, msg.Text)
	}
}

func TestEditEmitsMessageUpdateWithNewText(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(incomingDM("M1", "original"))
	evt := incomingDM("E1", "")
	evt.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key:           &waCommon.MessageKey{ID: strp("M1")},
		EditedMessage: &waE2E.Message{Conversation: strp("fixed")},
	}}
	r.deliver(evt)

	if got, want := r.kinds(), []network.EventKind{network.EventConversation, network.EventMessage, network.EventMessageUpdate}; !equalKinds(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	up := decode[network.MessageUpdatePayload](t, r.events()[2])
	if up.MessageRef != bobJID+"/M1" || up.Text == nil || *up.Text != "fixed" || up.Deleted {
		t.Fatalf("update = %+v", up)
	}
}

func TestRevokeEmitsDeletedUpdate(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(incomingDM("M1", "original"))
	evt := incomingDM("R1", "")
	evt.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(),
		Key:  &waCommon.MessageKey{ID: strp("M1")},
	}}
	r.deliver(evt)

	up := decode[network.MessageUpdatePayload](t, r.events()[len(r.events())-1])
	if !up.Deleted || up.Text != nil || up.MessageRef != bobJID+"/M1" {
		t.Fatalf("revoke = %+v", up)
	}
}

func TestEphemeralProtocolTrafficEmitsNothing(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("P1", "")
	evt.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_EPHEMERAL_SETTING.Enum(),
	}}
	r.deliver(evt)
	keyOnly := incomingDM("P2", "")
	keyOnly.Message = &waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{}}
	r.deliver(keyOnly)

	if n := len(r.events()); n != 0 {
		t.Fatalf("protocol-only traffic emitted %d events", n)
	}
}

func TestReactionSetIsMaintainedAndRemoved(t *testing.T) {
	r := newInboundRig(t)
	react := func(id, sender, emoji string) *events.Message {
		evt := incomingDM(id, "")
		evt.Info.Sender = mustJID(sender)
		evt.Info.PushName = ""
		evt.Message = &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
			Key:  &waCommon.MessageKey{ID: strp("M1")},
			Text: strp(emoji),
		}}
		return evt
	}
	carol := "15550000003@s.whatsapp.net"
	r.deliver(react("X1", bobJID, "👍"))
	r.deliver(react("X2", carol, "❤️"))
	r.deliver(react("X3", bobJID, "😂")) // replaces Bob's reaction
	r.deliver(react("X4", carol, ""))   // removes Carol's reaction

	last := decode[network.ReactionsPayload](t, r.events()[len(r.events())-1])
	if last.MessageRef != bobJID+"/M1" || len(last.Reactions) != 1 {
		t.Fatalf("reaction set = %+v", last)
	}
	if last.Reactions[0].SenderRef != bobJID || last.Reactions[0].Emoji != "😂" {
		t.Fatalf("remaining reaction = %+v", last.Reactions[0])
	}
}

func TestDuplicateReactionIsIdempotent(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("X1", "")
	evt.Message = &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key: &waCommon.MessageKey{ID: strp("M1")}, Text: strp("👍"),
	}}
	r.deliver(evt)
	r.deliver(evt)
	sets := []network.ReactionsPayload{}
	for _, ev := range r.events() {
		if ev.Kind == network.EventReactions {
			sets = append(sets, decode[network.ReactionsPayload](t, ev))
		}
	}
	if len(sets) != 2 || len(sets[1].Reactions) != 1 {
		t.Fatalf("duplicate reaction sets = %+v", sets)
	}
}

func TestImageAttachmentCarriesMediaRefNotBytes(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("I1", "")
	evt.Message = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Caption:       strp("look"),
		Mimetype:      strp("image/jpeg"),
		FileLength:    proto.Uint64(2048),
		DirectPath:    strp("/v/t62/abc"),
		MediaKey:      bytes.Repeat([]byte{1}, 32),
		FileSHA256:    bytes.Repeat([]byte{2}, 32),
		FileEncSHA256: bytes.Repeat([]byte{3}, 32),
	}}
	r.deliver(evt)

	msg := decode[network.MessagePayload](t, r.events()[len(r.events())-1])
	if msg.Text != "look" || len(msg.Attachments) != 1 {
		t.Fatalf("message = %+v", msg)
	}
	att := msg.Attachments[0]
	if att.MediaRef == "" || len(att.MediaRef) > 256 || att.MediaType != "image/jpeg" || att.ByteSize != 2048 {
		t.Fatalf("attachment = %+v", att)
	}
	if att.Name != "image.jpeg" || att.Slot != 0 {
		t.Fatalf("attachment name/slot = %q/%d", att.Name, att.Slot)
	}
}

func TestPlaceholdersForDisappearingViewOnceAndUnsupported(t *testing.T) {
	r := newInboundRig(t)

	ephemeral := incomingDM("D1", "secret")
	ephemeral.IsEphemeral = true
	r.deliver(ephemeral)

	viewOnce := incomingDM("V1", "")
	viewOnce.IsViewOnce = true
	viewOnce.Message = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Mimetype: strp("image/png"), FileLength: proto.Uint64(10),
	}}
	r.deliver(viewOnce)

	unsupported := incomingDM("U1", "")
	unsupported.Message = &waE2E.Message{LocationMessage: &waE2E.LocationMessage{}}
	r.deliver(unsupported)

	want := []network.MessagePlaceholder{network.PlaceholderDisappearing, network.PlaceholderViewOnce, network.PlaceholderUnsupported}
	var got []network.MessagePlaceholder
	for _, ev := range r.events() {
		if ev.Kind == network.EventMessage {
			msg := decode[network.MessagePayload](t, ev)
			got = append(got, msg.Placeholder)
			if msg.Text != "" && msg.Placeholder != network.PlaceholderNone {
				t.Fatalf("placeholder %s carries text %q", msg.Placeholder, msg.Text)
			}
			if len(msg.Attachments) != 0 && msg.Placeholder != network.PlaceholderNone {
				t.Fatalf("placeholder %s carries attachments", msg.Placeholder)
			}
		}
	}
	if len(got) != len(want) {
		t.Fatalf("placeholders = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("placeholder %d = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestDisappearingContextExpirationIsPlaceholder(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("D2", "")
	evt.Message = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        strp("hidden"),
		ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(86400)},
	}}
	r.deliver(evt)
	msg := decode[network.MessagePayload](t, r.events()[len(r.events())-1])
	if msg.Placeholder != network.PlaceholderDisappearing || msg.Text != "" {
		t.Fatalf("message = %+v", msg)
	}
}

func TestGroupTitleComesFromGroupInfoAndIsCached(t *testing.T) {
	sink := &recordingSink{}
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	client := &groupClient{fakeClient: newFakeClient(aliceJID), info: &types.GroupInfo{
		JID:       groupJID,
		GroupName: types.GroupName{Name: "Team"},
		Participants: []types.GroupParticipant{
			{JID: mustJID("15550000004@s.whatsapp.net"), DisplayName: "Dana"},
			{JID: mustJID("15550000003@s.whatsapp.net"), DisplayName: "Carol"},
		},
	}}
	n := New()
	n.factory = func(context.Context, *sql.DB) (waClient, error) { return client, nil }
	if err := n.Start(context.Background(), sink, accounts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Stop(context.Background()) })

	for _, id := range []string{"G1", "G2"} {
		evt := incomingDM(id, "hi group")
		evt.Info.Chat = groupJID
		evt.Info.IsGroup = true
		evt.Info.Sender = mustJID("15550000003@s.whatsapp.net")
		client.emit(evt)
	}
	if calls := client.callCount(); calls != 1 {
		t.Fatalf("GetGroupInfo calls = %d, want 1 (cached for an hour)", calls)
	}
	var conv network.ConversationPayload
	for _, ev := range sink.allEvents() {
		if ev.Kind == network.EventConversation {
			conv = decode[network.ConversationPayload](t, ev)
			break
		}
	}
	if conv.Type != network.ConversationGroup || conv.Title != "Team" {
		t.Fatalf("group conversation = %+v", conv)
	}
	if len(conv.Participants) != 2 || conv.Participants[0].Ref != "15550000003@s.whatsapp.net" {
		t.Fatalf("participants not sorted by JID: %+v", conv.Participants)
	}
}

func TestGroupWithoutInfoFallsBackToChatUser(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("G3", "hi")
	evt.Info.Chat = groupJID
	evt.Info.IsGroup = true
	r.deliver(evt)
	conv := decode[network.ConversationPayload](t, r.events()[0])
	if conv.Type != network.ConversationGroup || conv.Title != "120363000000000001" {
		t.Fatalf("fallback group = %+v", conv)
	}
}

func TestTenThousandMemberGroupIsTruncatedToTwoFiftySix(t *testing.T) {
	sink := &recordingSink{}
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	info := &types.GroupInfo{JID: groupJID, GroupName: types.GroupName{Name: "Huge"}}
	for i := 0; i < 10000; i++ {
		info.Participants = append(info.Participants, types.GroupParticipant{
			JID: mustJID(fmt.Sprintf("1555%07d@s.whatsapp.net", i)), DisplayName: strings.Repeat("n", 500),
		})
	}
	client := &groupClient{fakeClient: newFakeClient(aliceJID), info: info}
	n := New()
	n.factory = func(context.Context, *sql.DB) (waClient, error) { return client, nil }
	if err := n.Start(context.Background(), sink, accounts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Stop(context.Background()) })
	evt := incomingDM("H1", "hi")
	evt.Info.Chat = groupJID
	evt.Info.IsGroup = true
	client.emit(evt)

	conv := decode[network.ConversationPayload](t, sink.allEvents()[0])
	if len(conv.Participants) != 256 {
		t.Fatalf("participants = %d, want 256", len(conv.Participants))
	}
	for i := 1; i < len(conv.Participants); i++ {
		if conv.Participants[i-1].Ref >= conv.Participants[i].Ref {
			t.Fatalf("participants not in JID order at %d", i)
		}
	}
}

func TestDirectTitleFallsBackToPhoneNumber(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("T1", "hi")
	evt.Info.PushName = ""
	r.deliver(evt)
	conv := decode[network.ConversationPayload](t, r.events()[0])
	if conv.Title != "15557654321" {
		t.Fatalf("title = %q, want the phone number", conv.Title)
	}
}

func TestOversizedTextIsTruncatedOnRuneBoundary(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("L1", strings.Repeat("é", 70000))
	r.deliver(evt)
	msg := decode[network.MessagePayload](t, r.events()[len(r.events())-1])
	if n := utf8.RuneCountInString(msg.Text); n != 65536 {
		t.Fatalf("text runes = %d, want 65536", n)
	}
	if !utf8.ValidString(msg.Text) {
		t.Fatal("truncated text is not valid UTF-8")
	}
}

func TestHostileInputIsDroppedWithoutPanic(t *testing.T) {
	r := newInboundRig(t)
	nilMessage := incomingDM("H1", "")
	nilMessage.Message = nil
	r.deliver(nilMessage)

	noChat := incomingDM("H2", "x")
	noChat.Info.Chat = types.JID{}
	r.deliver(noChat)

	longEmoji := incomingDM("H4", "")
	longEmoji.Message = &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key: &waCommon.MessageKey{ID: strp("M1")}, Text: strp(strings.Repeat("x", 17)),
	}}
	r.deliver(longEmoji)

	noTarget := incomingDM("H5", "")
	noTarget.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(),
	}}
	r.deliver(noTarget)

	bigID := incomingDM(strings.Repeat("Z", 300), "x")
	r.deliver(bigID)

	for _, ev := range r.events() {
		if ev.Kind == network.EventMessage || ev.Kind == network.EventReactions {
			t.Fatalf("hostile input emitted %s: %s", ev.Kind, ev.Payload)
		}
	}

	// Invalid UTF-8 and NUL bytes are sanitised, not rejected.
	sanitised := incomingDM("H3", "")
	sanitised.Message = &waE2E.Message{Conversation: strp("a\xffb\x00c")}
	r.deliver(sanitised)
	msg := decode[network.MessagePayload](t, r.events()[len(r.events())-1])
	if strings.ContainsRune(msg.Text, 0) || !utf8.ValidString(msg.Text) || msg.Text != "a\uFFFDbc" {
		t.Fatalf("sanitised text = %q", msg.Text)
	}
}

func TestOwnDeviceReadReceiptEmitsRead(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(&events.Receipt{
		MessageSource: types.MessageSource{Chat: chatBob, Sender: chatBob, IsFromMe: true},
		MessageIDs:    []types.MessageID{"M1", "M2"},
		Timestamp:     ts,
		Type:          types.ReceiptTypeRead,
	})
	r.deliver(&events.Receipt{
		MessageSource: types.MessageSource{Chat: chatBob, Sender: chatBob, IsFromMe: false},
		MessageIDs:    []types.MessageID{"M3"},
		Timestamp:     ts,
		Type:          types.ReceiptTypeRead,
	})

	if got, want := r.kinds(), []network.EventKind{network.EventRead}; !equalKinds(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	read := decode[network.ReadPayload](t, r.events()[0])
	if read.ConversationRef != bobJID || read.ReadThroughRef != bobJID+"/M2" || read.ReadAtMs != ts.UnixMilli() {
		t.Fatalf("read = %+v", read)
	}
}

func TestSentRequestIDIsCarriedOnEcho(t *testing.T) {
	r := newInboundRig(t)
	requestID := uuid.NewString()
	acct, ok := r.net.accountByID(aliceJID)
	if !ok {
		t.Fatal("account not indexed")
	}
	if err := r.net.rememberSend(context.Background(), acct, bobJID+"/E9", requestID); err != nil {
		t.Fatal(err)
	}
	evt := incomingDM("E9", "sent by peppy")
	evt.Info.IsFromMe = true
	evt.Info.Sender = mustJID(aliceJID)
	r.deliver(evt)

	msg := decode[network.MessagePayload](t, r.events()[len(r.events())-1])
	if msg.RequestID != requestID || msg.Direction != network.DirectionOutgoing {
		t.Fatalf("echo = %+v", msg)
	}
}

func TestLookupSenderReturnsIndexedSender(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(incomingDM("Q1", "quote me"))
	acct, _ := r.net.accountByID(aliceJID)
	sender, ok := r.net.lookupSender(context.Background(), acct, bobJID+"/Q1")
	if !ok || sender.ToNonAD().String() != bobJID {
		t.Fatalf("lookupSender = %v, %v", sender, ok)
	}
	if _, ok := r.net.lookupSender(context.Background(), acct, bobJID+"/missing"); ok {
		t.Fatal("unknown message resolved to a sender")
	}
}

func TestBroadcastAndStatusChatsAreIgnored(t *testing.T) {
	r := newInboundRig(t)
	status := incomingDM("S1", "status")
	status.Info.Chat = types.StatusBroadcastJID
	r.deliver(status)
	if n := len(r.events()); n != 0 {
		t.Fatalf("status broadcast emitted %d events", n)
	}
}

func equalKinds(a, b []network.EventKind) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func countKind(kinds []network.EventKind, kind network.EventKind) int {
	n := 0
	for _, k := range kinds {
		if k == kind {
			n++
		}
	}
	return n
}

func (s *recordingSink) allEvents() []network.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]network.Event(nil), s.events...)
}

// handle delivers one event straight to handleEvent and returns its result.
func (r *inboundRig) handle(evt any) bool {
	r.t.Helper()
	acct, ok := r.net.accountByID(aliceJID)
	if !ok {
		r.t.Fatal("account not indexed")
	}
	return r.net.handleEvent(context.Background(), acct, evt)
}

func editOf(id, sender string, chat types.JID, target, text string) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: mustJID(sender), IsGroup: chat.Server == types.GroupServer},
			ID:            id,
			Timestamp:     ts,
		},
		Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key:           &waCommon.MessageKey{ID: strp(target)},
			EditedMessage: &waE2E.Message{Conversation: strp("forged")},
		}},
	}
}

func revokeOf(id, sender string, chat types.JID, target string) *events.Message {
	evt := editOf(id, sender, chat, target, "")
	evt.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(),
		Key:  &waCommon.MessageKey{ID: strp(target)},
	}}
	return evt
}

func countUpdates(t *testing.T, r *inboundRig) int {
	t.Helper()
	return countKind(r.kinds(), network.EventMessageUpdate)
}

func TestForgedDMEditIsIgnored(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(incomingDM("M1", "bob wrote this"))
	carol := "15550000003@s.whatsapp.net"

	if ok := r.handle(editOf("E1", carol, chatBob, "M1", "")); !ok {
		t.Fatal("ignored edit must be acked (true)")
	}
	if n := countUpdates(t, r); n != 0 {
		t.Fatalf("forged edit emitted %d updates", n)
	}
}

func TestForgedDMRevokeIsIgnored(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(incomingDM("M1", "bob wrote this"))
	carol := "15550000003@s.whatsapp.net"

	if ok := r.handle(revokeOf("R1", carol, chatBob, "M1")); !ok {
		t.Fatal("ignored revoke must be acked (true)")
	}
	if n := countUpdates(t, r); n != 0 {
		t.Fatalf("forged revoke emitted %d updates", n)
	}
}

func TestDMRevokeOfUnknownMessageIsIgnored(t *testing.T) {
	r := newInboundRig(t)
	r.handle(revokeOf("R2", bobJID, chatBob, "NEVER-SEEN"))
	if n := countUpdates(t, r); n != 0 {
		t.Fatalf("revoke of unknown DM message emitted %d updates", n)
	}
}

func TestForgedGroupRevokeWithKnownAuthorIsIgnored(t *testing.T) {
	r := newInboundRig(t)
	grp := incomingDM("G1", "group text")
	grp.Info.Chat = groupJID
	grp.Info.IsGroup = true
	grp.Info.Sender = chatBob
	r.deliver(grp)
	carol := "15550000003@s.whatsapp.net"

	r.handle(revokeOf("R3", carol, groupJID, "G1"))
	if n := countUpdates(t, r); n != 0 {
		t.Fatalf("forged group revoke emitted %d updates", n)
	}
}

func TestGroupRevokeWithUnknownAuthorApplies(t *testing.T) {
	r := newInboundRig(t)
	admin := "15550000003@s.whatsapp.net"
	r.handle(revokeOf("R4", admin, groupJID, "NEVER-SEEN"))
	if n := countUpdates(t, r); n != 1 {
		t.Fatalf("group revoke of unknown author emitted %d updates, want 1", n)
	}
}

func TestLegitimateEditAndRevokeApply(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(incomingDM("M1", "original"))
	r.handle(editOf("E2", bobJID, chatBob, "M1", ""))
	r.handle(revokeOf("R5", bobJID, chatBob, "M1"))
	if n := countUpdates(t, r); n != 2 {
		t.Fatalf("legitimate updates = %d, want 2", n)
	}
}

func TestEmitFailureReturnsFalse(t *testing.T) {
	r := newInboundRig(t)
	r.sink.mu.Lock()
	r.sink.eventErr = errors.New("host store full")
	r.sink.mu.Unlock()
	if ok := r.handle(incomingDM("F1", "lost")); ok {
		t.Fatal("handleEvent acked an event the host did not persist")
	}
}

func TestInvalidPayloadIsDroppedAndAcked(t *testing.T) {
	r := newInboundRig(t)
	if ok := r.handle(incomingDM(strings.Repeat("Z", 300), "too long an id")); !ok {
		t.Fatal("an event that can never be valid must be acked, not redelivered forever")
	}
}

func TestLongReplyRefIsOmittedNotFatal(t *testing.T) {
	r := newInboundRig(t)
	evt := incomingDM("LR1", "reply to a long id")
	evt.Message.ExtendedTextMessage = &waE2E.ExtendedTextMessage{
		Text:        strp("reply to a long id"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: strp(strings.Repeat("S", 300))},
	}
	evt.Message.Conversation = nil
	if ok := r.handle(evt); !ok {
		t.Fatal("message with an over-long reply ref was not acked")
	}
	msg := decode[network.MessagePayload](t, r.events()[len(r.events())-1])
	if msg.ReplyToRef != "" || msg.Text != "reply to a long id" {
		t.Fatalf("message = %+v; want the message without replyToRef", msg)
	}
}
