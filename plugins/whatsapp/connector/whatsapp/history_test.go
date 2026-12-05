// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"fmt"
	"testing"

	"github.com/mattv8/peppy/services/connector/bridge/network"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// historyMessage is one entry of a history conversation, sent at the given unix second.
func historyMessage(id string, chat string, second uint64, text string) *waHistorySync.HistorySyncMsg {
	return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String(chat),
			FromMe:    proto.Bool(false),
			ID:        proto.String(id),
		},
		Message:          &waE2E.Message{Conversation: proto.String(text)},
		MessageTimestamp: proto.Uint64(second),
		PushName:         proto.String("Peer"),
	}}
}

func historyConversation(chat string, name string, msgs ...*waHistorySync.HistorySyncMsg) *waHistorySync.Conversation {
	return &waHistorySync.Conversation{ID: proto.String(chat), Name: proto.String(name), Messages: msgs}
}

func deliverHistory(r *inboundRig, convs ...*waHistorySync.Conversation) {
	r.deliver(&events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: convs}})
}

func importedMessages(t *testing.T, r *inboundRig) []network.MessagePayload {
	t.Helper()
	var out []network.MessagePayload
	for _, ev := range r.events() {
		if ev.Kind == network.EventMessage {
			out = append(out, decode[network.MessagePayload](t, ev))
		}
	}
	return out
}

func TestHistoryImportsNewestMessagesInOrderWithinConversationBound(t *testing.T) {
	r := newInboundRig(t)
	var msgs []*waHistorySync.HistorySyncMsg
	for i := 1; i <= 250; i++ {
		msgs = append(msgs, historyMessage(fmt.Sprintf("H%03d", i), bobJID, uint64(i), fmt.Sprintf("m%d", i)))
	}
	deliverHistory(r, historyConversation(bobJID, "Bob", msgs...))

	got := importedMessages(t, r)
	if len(got) != 200 {
		t.Fatalf("imported %d messages, want 200", len(got))
	}
	if got[0].Text != "m51" || got[len(got)-1].Text != "m250" {
		t.Fatalf("window = %q..%q, want m51..m250", got[0].Text, got[len(got)-1].Text)
	}
	for i := range got {
		if !got[i].Imported {
			t.Fatalf("message %d not marked imported", i)
		}
		if i > 0 && got[i].SentAtMs < got[i-1].SentAtMs {
			t.Fatalf("messages not in timestamp order at %d", i)
		}
	}
}

func TestHistoryTotalBoundAcrossConversations(t *testing.T) {
	r := newInboundRig(t)
	var convs []*waHistorySync.Conversation
	for c := 0; c < 12; c++ {
		chat := fmt.Sprintf("1555%07d@s.whatsapp.net", c)
		var msgs []*waHistorySync.HistorySyncMsg
		for i := 1; i <= 250; i++ {
			msgs = append(msgs, historyMessage(fmt.Sprintf("C%d-%d", c, i), chat, uint64(1000*c+i), "x"))
		}
		convs = append(convs, historyConversation(chat, fmt.Sprintf("Peer %d", c), msgs...))
	}
	deliverHistory(r, convs...)

	got := importedMessages(t, r)
	if len(got) != 2000 {
		t.Fatalf("imported %d messages, want 2000", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].SentAtMs < got[i-1].SentAtMs {
			t.Fatalf("messages not in timestamp order at %d", i)
		}
	}
}

func TestHistoryImportsConversationsWithoutMessages(t *testing.T) {
	r := newInboundRig(t)
	deliverHistory(r, historyConversation(groupJID.String(), "Team"))

	if got, want := r.kinds(), []network.EventKind{network.EventConversation}; !equalKinds(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	conv := decode[network.ConversationPayload](t, r.events()[0])
	if conv.Type != network.ConversationGroup || conv.Title != "Team" {
		t.Fatalf("conversation = %+v", conv)
	}
}

func TestHistorySkipsMalformedEntries(t *testing.T) {
	r := newInboundRig(t)
	nilMessage := &waHistorySync.HistorySyncMsg{}
	noID := historyMessage("", bobJID, 5, "no id")
	valid := historyMessage("OK1", bobJID, 6, "fine")
	deliverHistory(r, historyConversation(bobJID, "Bob", nilMessage, noID, valid))

	got := importedMessages(t, r)
	if len(got) != 1 || got[0].Text != "fine" {
		t.Fatalf("imported = %+v, want only the valid entry", got)
	}
}

func TestHistoryWithNoDataEmitsNothing(t *testing.T) {
	r := newInboundRig(t)
	r.deliver(&events.HistorySync{})
	if n := len(r.events()); n != 0 {
		t.Fatalf("empty history emitted %d events", n)
	}
}
