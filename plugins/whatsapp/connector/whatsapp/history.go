// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"time"

	"github.com/mattv8/peppy/services/connector/bridge/network"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// History import bounds: the newest messages of each conversation, and the newest messages of
// the whole sync. Older pages are ignored.
const (
	historyPerConversation = 200
	historyPerSync         = 2000
	historyConversations   = 2000
)

// historyItem is one imported message with its send time in seconds.
type historyItem struct {
	evt *events.Message
	ts  int64
}

// importHistory imports the bounded window of a history sync: each conversation, then the newest
// messages of the sync, oldest first, marked imported. Group metadata is not fetched during a sync.
func (n *Network) importHistory(ctx context.Context, acct *account, sync *events.HistorySync) error {
	if sync == nil || sync.Data == nil {
		return nil
	}
	db, err := n.accountDB(ctx, acct)
	if err != nil {
		return err
	}
	convs := sync.Data.GetConversations()
	if len(convs) > historyConversations {
		convs = convs[:historyConversations]
	}

	var chosen []historyItem
	var chats []conversationEntry
	for _, conv := range convs {
		chat, err := types.ParseJID(conv.GetID())
		if err != nil || chat.IsEmpty() || skippedChat(chat) {
			continue
		}
		chat = chat.ToNonAD()
		chats = append(chats, conversationEntry{chat: chat, name: conv.GetName()})
		chosen = append(chosen, newestItems(historyItemsOf(acct, chat, conv.GetMessages()), historyPerConversation)...)
	}
	chosen = newestItems(chosen, historyPerSync)

	// A record that can never be stored is skipped so the rest of the sync still imports; any
	// other failure stops the sync unacknowledged.
	for _, entry := range chats {
		if err := dropped(n.importConversation(ctx, acct, db, entry.chat, entry.name)); err != nil {
			return err
		}
	}
	for _, item := range chosen {
		if err := dropped(n.importMessage(ctx, acct, db, item.evt)); err != nil {
			return err
		}
	}
	return nil
}

// conversationEntry is one conversation of a history sync.
type conversationEntry struct {
	chat types.JID
	name string
}

// importConversation stores and emits a conversation from a history sync. A group keeps the
// members it already has; the name comes from the sync when it has one.
func (n *Network) importConversation(ctx context.Context, acct *account, db *sql.DB, chat types.JID, name string) error {
	ref := chat.String()
	row, err := loadConversation(ctx, db, ref)
	if err != nil {
		return err
	}
	next := network.ConversationPayload{
		ConversationRef: ref,
		Type:            network.ConversationDirect,
		Title:           cleanText(name, maxTitleChars),
		Participants:    []network.Participant{},
	}
	if chat.Server == types.GroupServer {
		next.Type = network.ConversationGroup
		next.Participants = row.payload.Participants
	}
	if next.Title == "" {
		next.Title = row.payload.Title
	}
	if next.Title == "" {
		next.Title = chat.User
	}
	if next.Title == "" {
		next.Title = ref
	}
	return n.syncConversation(ctx, acct, db, row, next, row.fetchedMs)
}

// importMessage emits one history message marked imported.
func (n *Network) importMessage(ctx context.Context, acct *account, db *sql.DB, evt *events.Message) error {
	msg, flags := unwrapMessage(evt.Message)
	payload, ok, err := n.buildMessage(ctx, db, evt.Info, msg, flags, true)
	if err != nil || !ok {
		return err
	}
	if err := indexMessage(ctx, db, payload.MessageRef, payload.SenderRef); err != nil {
		return err
	}
	ev, err := network.NewMessageEvent(NetworkID, acct.id, payload)
	if err != nil {
		return err
	}
	return n.emit(ctx, ev)
}

// historyItemsOf turns one chat's sync messages into events, skipping malformed entries and
// protocol traffic (edits, revokes and reactions arrive as live events, not as history).
func historyItemsOf(acct *account, chat types.JID, msgs []*waHistorySync.HistorySyncMsg) []historyItem {
	var out []historyItem
	for _, hm := range msgs {
		evt, ok := historyEvent(acct, chat, hm.GetMessage())
		if !ok {
			continue
		}
		msg, _ := unwrapMessage(evt.Message)
		if msg.GetProtocolMessage() != nil || msg.GetReactionMessage() != nil {
			continue
		}
		out = append(out, historyItem{evt: evt, ts: evt.Info.Timestamp.Unix()})
	}
	return out
}

// newestItems keeps the newest max items, ordered oldest first.
func newestItems(items []historyItem, max int) []historyItem {
	slices.SortStableFunc(items, func(a, b historyItem) int { return compareInt64(a.ts, b.ts) })
	if len(items) > max {
		items = items[len(items)-max:]
	}
	return items
}

// historyEvent builds the whatsmeow-shaped event for one history message.
func historyEvent(acct *account, chat types.JID, wm *waWeb.WebMessageInfo) (*events.Message, bool) {
	key := wm.GetKey()
	if wm.GetMessage() == nil || key.GetID() == "" {
		return nil, false
	}
	fromMe := key.GetFromMe()
	sender := chat
	if chat.Server == types.GroupServer {
		if p := key.GetParticipant(); p != "" {
			if jid, err := types.ParseJID(p); err == nil && !jid.IsEmpty() {
				sender = jid
			}
		}
	}
	if fromMe && acct.client != nil {
		sender = acct.client.OwnJID()
	}
	stamp := wm.GetMessageTimestamp()
	if stamp > math.MaxInt64/1000 {
		stamp = 0
	}
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:     chat,
				Sender:   sender,
				IsFromMe: fromMe,
				IsGroup:  chat.Server == types.GroupServer,
			},
			ID:        key.GetID(),
			PushName:  wm.GetPushName(),
			Timestamp: time.Unix(int64(stamp), 0),
		},
		Message: wm.GetMessage(),
	}, true
}

func compareInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
