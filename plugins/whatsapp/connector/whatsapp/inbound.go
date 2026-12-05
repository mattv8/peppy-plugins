// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mattv8/peppy/services/connector/bridge/network"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Bounds of the inbound lane. Text and reference bounds match the host payload contract.
const (
	maxTextChars           = 65536
	maxNameChars           = 128
	maxRefChars            = 256
	maxTitleChars          = 256
	maxEmojiChars          = 16
	maxReactionsPerMessage = 64  // emitted set size, the payload bound
	maxReactorsPerMessage  = 256 // stored senders per message
	maxParticipants        = 256
	maxUnwrapDepth         = 4
	maxMediaBodyBytes      = 1 << 20
	groupRefreshInterval   = time.Hour
	groupInfoTimeout       = 15 * time.Second

	// Account-database row caps. Oldest rows are pruned on insert.
	maxConversationRows = 20000
	maxMessageIndexRows = 50000
	maxReactionRows     = 100000
	maxMediaRefRows     = 50000
	maxSentRequestRows  = 10000
)

// inboundSchema is created idempotently in every account database before the lane uses it.
var inboundSchema = []string{
	`CREATE TABLE IF NOT EXISTS conversations (conversation_ref TEXT PRIMARY KEY, snapshot TEXT NOT NULL, fetched_ms INTEGER NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS message_index (message_ref TEXT PRIMARY KEY, sender_ref TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS reactions (message_ref TEXT NOT NULL, sender_ref TEXT NOT NULL, sender_name TEXT NOT NULL, emoji TEXT NOT NULL, PRIMARY KEY (message_ref, sender_ref))`,
	`CREATE TABLE IF NOT EXISTS media_refs (media_ref TEXT PRIMARY KEY, kind TEXT NOT NULL, body BLOB NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS sent_requests (message_ref TEXT PRIMARY KEY, request_id TEXT NOT NULL)`,
}

// ignorableFields are message fields that carry key material or context only; a message holding
// nothing else is protocol traffic and is not shown.
var ignorableFields = map[protoreflect.Name]bool{
	"messageContextInfo":                         true,
	"senderKeyDistributionMessage":               true,
	"fastRatchetKeySenderKeyDistributionMessage": true,
}

// groupInfoClient is implemented by clients that can fetch group metadata. The fakes in tests
// implement it; the whatsmeow adapter does too (see GetGroupInfo below).
type groupInfoClient interface {
	GetGroupInfo(ctx context.Context, jid types.JID) (*types.GroupInfo, error)
}

// errNoGroupInfo is returned when the client cannot fetch group metadata.
var errNoGroupInfo = errors.New("whatsapp network: client has no group info")

// GetGroupInfo fetches group metadata for the group title and participants.
func (c *whatsmeowClient) GetGroupInfo(ctx context.Context, jid types.JID) (*types.GroupInfo, error) {
	return c.cli.GetGroupInfo(ctx, jid)
}

// handleEvent receives every event of a connected account that the network does not handle
// itself (connection and pairing events are handled in network.go). It reports true when every
// resulting event was persisted or the event was intentionally dropped, and false when an emit or
// database step failed, so WhatsApp redelivers the event.
func (n *Network) handleEvent(ctx context.Context, acct *account, evt any) bool {
	var err error
	switch e := evt.(type) {
	case *events.Message:
		err = n.handleMessage(ctx, acct, e)
	case *events.Receipt:
		err = n.handleReceipt(ctx, acct, e)
	case *events.HistorySync:
		err = n.importHistory(ctx, acct, e)
	default:
		return true
	}
	return settled(err)
}

// settled reports whether an event with this error may be acknowledged. Nil means persisted.
// A payload the contract can never accept (network.ErrInvalid) or media too large to keep is
// dropped and logged; every other failure (store full, sink or database error, cancellation) is
// not acknowledged.
func settled(err error) bool {
	if err == nil {
		return true
	}
	logErr(err)
	return dropped(err) == nil
}

// dropped returns nil for an error that means the event can never be stored, and err otherwise.
func dropped(err error) error {
	if errors.Is(err, network.ErrInvalid) || errors.Is(err, ErrTooLarge) {
		return nil
	}
	return err
}

// accountDB opens the account database and makes sure the inbound tables exist.
func (n *Network) accountDB(ctx context.Context, acct *account) (*sql.DB, error) {
	sess, err := n.session()
	if err != nil {
		return nil, err
	}
	db, err := sess.store.OpenAccount(ctx, NetworkID, acct.id)
	if err != nil {
		return nil, err
	}
	for _, stmt := range inboundSchema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return nil, err
		}
	}
	return db, nil
}

// handleMessage routes one whatsmeow message: reactions, protocol edits and revokes, or content.
func (n *Network) handleMessage(ctx context.Context, acct *account, evt *events.Message) error {
	if evt == nil || evt.Message == nil || evt.Info.Chat.IsEmpty() || skippedChat(evt.Info.Chat) {
		return nil
	}
	msg, flags := unwrapMessage(evt.Message)
	flags.ephemeral = flags.ephemeral || evt.IsEphemeral
	flags.viewOnce = flags.viewOnce || evt.IsViewOnce

	db, err := n.accountDB(ctx, acct)
	if err != nil {
		return err
	}
	switch {
	case msg.GetReactionMessage() != nil:
		return n.handleReaction(ctx, acct, db, evt.Info, msg.GetReactionMessage())
	case msg.GetProtocolMessage() != nil:
		return n.handleProtocol(ctx, acct, db, evt.Info, msg.GetProtocolMessage())
	}
	payload, ok, err := n.buildMessage(ctx, db, evt.Info, msg, flags, false)
	if err != nil || !ok {
		return err
	}
	if err := n.liveConversation(ctx, acct, db, evt.Info); err != nil {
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

// handleProtocol turns an edit or a revoke into a message_update. Other protocol traffic is not shown.
func (n *Network) handleProtocol(ctx context.Context, acct *account, db *sql.DB, info types.MessageInfo, pm *waE2E.ProtocolMessage) error {
	target := pm.GetKey().GetID()
	if target == "" {
		return nil
	}
	ref := messageRef(info.Chat, target)
	update := network.MessageUpdatePayload{
		MessageRef:      ref,
		ConversationRef: chatRef(info.Chat),
		UpdatedAtMs:     timeMs(info.Timestamp),
	}
	switch pm.GetType() {
	case waE2E.ProtocolMessage_MESSAGE_EDIT:
		text := cleanText(contentText(pm.GetEditedMessage()), maxTextChars)
		if text == "" {
			return nil
		}
		update.Text = &text
	case waE2E.ProtocolMessage_REVOKE:
		update.Deleted = true
	default:
		return nil
	}
	allowed, err := mayUpdate(ctx, db, info, target, update.Deleted)
	if err != nil || !allowed {
		return err
	}
	if err := n.liveConversation(ctx, acct, db, info); err != nil {
		return err
	}
	ev, err := network.NewMessageUpdateEvent(NetworkID, acct.id, update)
	if err != nil {
		return err
	}
	return n.emit(ctx, ev)
}

// mayUpdate reports whether the author of info may edit or revoke the target message. The author
// must be the indexed sender of the target. A message whose author is unknown can be revoked only
// in a group (an admin may remove it); any other update is ignored.
func mayUpdate(ctx context.Context, db *sql.DB, info types.MessageInfo, target string, revoke bool) (bool, error) {
	sender, found, err := indexedSender(ctx, db, messageRef(info.Chat, target))
	if err != nil {
		return false, err
	}
	if !found {
		return revoke && info.Chat.Server == types.GroupServer, nil
	}
	return sender == senderRef(info), nil
}

// handleReaction keeps the full reaction set of one message and emits it. An empty emoji removes
// the sender's reaction.
func (n *Network) handleReaction(ctx context.Context, acct *account, db *sql.DB, info types.MessageInfo, rm *waE2E.ReactionMessage) error {
	target := rm.GetKey().GetID()
	emoji := rm.GetText()
	if target == "" || (emoji != "" && !validEmoji(emoji)) {
		return nil
	}
	ref := messageRef(info.Chat, target)
	sender := senderRef(info)
	if err := storeReaction(ctx, db, ref, sender, cleanText(info.PushName, maxNameChars), emoji); err != nil {
		return err
	}
	set, err := reactionSet(ctx, db, ref)
	if err != nil {
		return err
	}
	if err := n.liveConversation(ctx, acct, db, info); err != nil {
		return err
	}
	ev, err := network.NewReactionsEvent(NetworkID, acct.id, network.ReactionsPayload{
		MessageRef:      ref,
		ConversationRef: chatRef(info.Chat),
		Reactions:       set,
		ObservedAtMs:    timeMs(info.Timestamp),
	})
	if err != nil {
		return err
	}
	return n.emit(ctx, ev)
}

// handleReceipt reports the read watermark from this account's other devices.
func (n *Network) handleReceipt(ctx context.Context, acct *account, rc *events.Receipt) error {
	if rc == nil || !rc.IsFromMe || rc.Type != types.ReceiptTypeRead || len(rc.MessageIDs) == 0 || rc.Chat.IsEmpty() {
		return nil
	}
	chat := chatRef(rc.Chat)
	last := string(rc.MessageIDs[len(rc.MessageIDs)-1])
	ev, err := network.NewReadEvent(NetworkID, acct.id, network.ReadPayload{
		ConversationRef: chat,
		ReadThroughRef:  messageRef(rc.Chat, last),
		ReadAtMs:        timeMs(rc.Timestamp),
	})
	if err != nil {
		return err
	}
	return n.emit(ctx, ev)
}

// buildMessage makes the message payload for one content message. It reports false when the
// message is protocol traffic with nothing to show. Attachments are stored in the account database.
func (n *Network) buildMessage(ctx context.Context, db *sql.DB, info types.MessageInfo, msg *waE2E.Message, flags unwrapFlags, imported bool) (network.MessagePayload, bool, error) {
	chat := chatRef(info.Chat)
	p := network.MessagePayload{
		MessageRef:      messageRef(info.Chat, info.ID),
		ConversationRef: chat,
		Direction:       network.DirectionIncoming,
		SenderRef:       senderRef(info),
		SenderName:      cleanText(info.PushName, maxNameChars),
		SentAtMs:        timeMs(info.Timestamp),
		Attachments:     []network.Attachment{},
		Placeholder:     network.PlaceholderNone,
		Imported:        imported,
	}
	if info.IsFromMe {
		p.Direction = network.DirectionOutgoing
		requestID, err := lookupRequestID(ctx, db, p.MessageRef)
		if err != nil {
			return network.MessagePayload{}, false, err
		}
		p.RequestID = requestID
	}
	reply := contextInfo(msg)
	if stanza := reply.GetStanzaID(); stanza != "" {
		// An over-long or malformed reference is left out; the message itself still shows.
		if ref := messageRef(info.Chat, stanza); validRef(ref) {
			p.ReplyToRef = ref
		}
	}

	switch {
	case flags.ephemeral || reply.GetExpiration() > 0:
		p.Placeholder = network.PlaceholderDisappearing
	case flags.viewOnce:
		p.Placeholder = network.PlaceholderViewOnce
	default:
		media, isMedia := mediaOf(msg)
		text := cleanText(contentText(msg), maxTextChars)
		switch {
		case isMedia:
			att, err := storeAttachment(ctx, db, media)
			if err != nil {
				return network.MessagePayload{}, false, err
			}
			p.Attachments = append(p.Attachments, att)
			p.Text = text
		case text != "":
			p.Text = text
		case hasOtherContent(msg):
			p.Placeholder = network.PlaceholderUnsupported
		default:
			return network.MessagePayload{}, false, nil
		}
	}
	if p.Text == "" && len(p.Attachments) == 0 && p.Placeholder == network.PlaceholderNone {
		p.Placeholder = network.PlaceholderUnsupported
	}
	return p, true, nil
}

// liveConversation refreshes the conversation for a message received now. Group metadata is
// fetched at most once per groupRefreshInterval.
func (n *Network) liveConversation(ctx context.Context, acct *account, db *sql.DB, info types.MessageInfo) error {
	chat := info.Chat.ToNonAD()
	ref := chat.String()
	row, err := loadConversation(ctx, db, ref)
	if err != nil {
		return err
	}
	var next network.ConversationPayload
	fetchedMs := row.fetchedMs
	if chat.Server == types.GroupServer {
		if row.found && time.Since(time.UnixMilli(row.fetchedMs)) < groupRefreshInterval {
			return nil
		}
		next = n.groupConversation(ctx, acct, chat, row.payload)
		fetchedMs = nowMs()
	} else {
		next = directConversation(chat, info, row.payload)
	}
	return n.syncConversation(ctx, acct, db, row, next, fetchedMs)
}

// syncConversation emits the conversation when its content differs from the stored snapshot, then
// stores the snapshot. The snapshot leaves out updatedAtMs, so only content changes re-emit.
func (n *Network) syncConversation(ctx context.Context, acct *account, db *sql.DB, row conversationRow, next network.ConversationPayload, fetchedMs int64) error {
	if next.Participants == nil {
		next.Participants = []network.Participant{}
	}
	snapshot, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if row.found && string(snapshot) == row.raw {
		return saveConversation(ctx, db, next.ConversationRef, row.raw, fetchedMs)
	}
	next.UpdatedAtMs = nowMs()
	ev, err := network.NewConversationEvent(NetworkID, acct.id, next)
	if err != nil {
		return err
	}
	if err := n.emit(ctx, ev); err != nil {
		return err
	}
	return saveConversation(ctx, db, next.ConversationRef, string(snapshot), fetchedMs)
}

// directConversation names a one-to-one chat by the contact's push name, else the cached title,
// else the phone number.
func directConversation(chat types.JID, info types.MessageInfo, prev network.ConversationPayload) network.ConversationPayload {
	title := prev.Title
	if !info.IsFromMe && info.PushName != "" {
		title = cleanText(info.PushName, maxTitleChars)
	}
	if title == "" {
		title = chat.User
	}
	if title == "" {
		title = chat.String()
	}
	return network.ConversationPayload{
		ConversationRef: chat.String(),
		Type:            network.ConversationDirect,
		Title:           cleanText(title, maxTitleChars),
		Participants:    []network.Participant{},
	}
}

// groupConversation fetches the group's name and members. On failure it keeps what was stored.
func (n *Network) groupConversation(ctx context.Context, acct *account, chat types.JID, prev network.ConversationPayload) network.ConversationPayload {
	next := network.ConversationPayload{
		ConversationRef: chat.String(),
		Type:            network.ConversationGroup,
		Title:           prev.Title,
		Participants:    prev.Participants,
	}
	info, err := fetchGroupInfo(ctx, acct, chat)
	if err != nil {
		logf("group info: %v", err)
	} else if info != nil {
		next.Title = cleanText(info.Name, maxTitleChars)
		next.Participants = participantsOf(info)
	}
	if next.Title == "" {
		next.Title = chat.User
	}
	if next.Title == "" {
		next.Title = chat.String()
	}
	next.Title = cleanText(next.Title, maxTitleChars)
	return next
}

// fetchGroupInfo asks the client for the group's metadata with a deadline.
func fetchGroupInfo(ctx context.Context, acct *account, chat types.JID) (*types.GroupInfo, error) {
	client, ok := acct.client.(groupInfoClient)
	if !ok {
		return nil, errNoGroupInfo
	}
	ctx, cancel := context.WithTimeout(ctx, groupInfoTimeout)
	defer cancel()
	return client.GetGroupInfo(ctx, chat)
}

// participantsOf lists the members in JID order, at most maxParticipants of them.
func participantsOf(info *types.GroupInfo) []network.Participant {
	members := slices.Clone(info.Participants)
	slices.SortFunc(members, func(a, b types.GroupParticipant) int {
		return strings.Compare(participantRef(a), participantRef(b))
	})
	out := []network.Participant{}
	for _, m := range members {
		ref := participantRef(m)
		if ref == "" {
			continue
		}
		out = append(out, network.Participant{Ref: ref, Name: cleanText(m.DisplayName, maxNameChars)})
		if len(out) == maxParticipants {
			break
		}
	}
	return out
}

func participantRef(m types.GroupParticipant) string {
	if !m.JID.IsEmpty() {
		return m.JID.ToNonAD().String()
	}
	if !m.PhoneNumber.IsEmpty() {
		return m.PhoneNumber.ToNonAD().String()
	}
	return ""
}

// indexedSender returns the indexed sender of a message reference.
func indexedSender(ctx context.Context, db *sql.DB, ref string) (string, bool, error) {
	var sender string
	err := db.QueryRowContext(ctx, `SELECT sender_ref FROM message_index WHERE message_ref = ?`, ref).Scan(&sender)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return sender, true, nil
}

// lookupSender returns the sender of an indexed message, so a reply can quote it.
func (n *Network) lookupSender(ctx context.Context, acct *account, ref string) (types.JID, bool) {
	db, err := n.accountDB(ctx, acct)
	if err != nil {
		return types.JID{}, false
	}
	sender, found, err := indexedSender(ctx, db, ref)
	if err != nil || !found {
		return types.JID{}, false
	}
	jid, err := types.ParseJID(sender)
	if err != nil || jid.IsEmpty() {
		return types.JID{}, false
	}
	return jid, true
}

// rememberSend records which request produced a message, so the echo of that message carries the
// request id. The send lane calls it before the frame leaves.
func (n *Network) rememberSend(ctx context.Context, acct *account, ref, requestID string) error {
	db, err := n.accountDB(ctx, acct)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO sent_requests (message_ref, request_id) VALUES (?, ?)
		 ON CONFLICT (message_ref) DO UPDATE SET request_id = excluded.request_id`, ref, requestID); err != nil {
		return err
	}
	return pruneRows(ctx, db, "sent_requests", maxSentRequestRows)
}

func lookupRequestID(ctx context.Context, db *sql.DB, ref string) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT request_id FROM sent_requests WHERE message_ref = ?`, ref).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if parsed, err := uuid.Parse(id); err != nil || parsed.String() != id {
		return "", nil
	}
	return id, nil
}

func indexMessage(ctx context.Context, db *sql.DB, ref, sender string) error {
	if _, err := db.ExecContext(ctx,
		`INSERT INTO message_index (message_ref, sender_ref) VALUES (?, ?)
		 ON CONFLICT (message_ref) DO UPDATE SET sender_ref = excluded.sender_ref`, ref, sender); err != nil {
		return err
	}
	return pruneRows(ctx, db, "message_index", maxMessageIndexRows)
}

// storeReaction upserts or removes one sender's reaction on a message. A new sender beyond the
// per-message cap is dropped.
func storeReaction(ctx context.Context, db *sql.DB, ref, sender, name, emoji string) error {
	if emoji == "" {
		_, err := db.ExecContext(ctx, `DELETE FROM reactions WHERE message_ref = ? AND sender_ref = ?`, ref, sender)
		return err
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM reactions WHERE message_ref = ?`, ref).Scan(&count); err != nil {
		return err
	}
	if count >= maxReactorsPerMessage {
		var present int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM reactions WHERE message_ref = ? AND sender_ref = ?`, ref, sender).Scan(&present); err != nil {
			return err
		}
		if present == 0 {
			return nil
		}
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO reactions (message_ref, sender_ref, sender_name, emoji) VALUES (?, ?, ?, ?)
		 ON CONFLICT (message_ref, sender_ref) DO UPDATE SET sender_name = excluded.sender_name, emoji = excluded.emoji`,
		ref, sender, name, emoji); err != nil {
		return err
	}
	return pruneRows(ctx, db, "reactions", maxReactionRows)
}

// reactionSet returns the current reactions of a message, in sender order, at most the payload bound.
func reactionSet(ctx context.Context, db *sql.DB, ref string) ([]network.Reaction, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT sender_ref, sender_name, emoji FROM reactions WHERE message_ref = ? ORDER BY sender_ref LIMIT ?`,
		ref, maxReactionsPerMessage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []network.Reaction{}
	for rows.Next() {
		var r network.Reaction
		if err := rows.Scan(&r.SenderRef, &r.SenderName, &r.Emoji); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type conversationRow struct {
	found     bool
	raw       string
	payload   network.ConversationPayload
	fetchedMs int64
}

func loadConversation(ctx context.Context, db *sql.DB, ref string) (conversationRow, error) {
	var row conversationRow
	err := db.QueryRowContext(ctx, `SELECT snapshot, fetched_ms FROM conversations WHERE conversation_ref = ?`, ref).
		Scan(&row.raw, &row.fetchedMs)
	if errors.Is(err, sql.ErrNoRows) {
		return conversationRow{}, nil
	}
	if err != nil {
		return conversationRow{}, err
	}
	row.found = true
	if err := json.Unmarshal([]byte(row.raw), &row.payload); err != nil {
		// A corrupt snapshot is treated as absent, so the conversation is re-sent.
		return conversationRow{}, nil
	}
	return row, nil
}

func saveConversation(ctx context.Context, db *sql.DB, ref, snapshot string, fetchedMs int64) error {
	if _, err := db.ExecContext(ctx,
		`INSERT INTO conversations (conversation_ref, snapshot, fetched_ms) VALUES (?, ?, ?)
		 ON CONFLICT (conversation_ref) DO UPDATE SET snapshot = excluded.snapshot, fetched_ms = excluded.fetched_ms`,
		ref, snapshot, fetchedMs); err != nil {
		return err
	}
	return pruneRows(ctx, db, "conversations", maxConversationRows)
}

// pruneRows keeps the newest max rows of a table. The table names are constants in this file.
func pruneRows(ctx context.Context, db *sql.DB, table string, max int) error {
	_, err := db.ExecContext(ctx, fmt.Sprintf(
		`DELETE FROM %s WHERE rowid <= (SELECT MAX(rowid) FROM %s) - %d`, table, table, max))
	return err
}

// unwrapFlags record the wrappers a message was unwrapped from.
type unwrapFlags struct {
	ephemeral bool
	viewOnce  bool
}

// unwrapMessage peels ephemeral and view-once wrappers that history messages still carry.
func unwrapMessage(msg *waE2E.Message) (*waE2E.Message, unwrapFlags) {
	var flags unwrapFlags
	for range maxUnwrapDepth {
		switch {
		case msg.GetEphemeralMessage().GetMessage() != nil:
			msg = msg.GetEphemeralMessage().GetMessage()
			flags.ephemeral = true
		case msg.GetViewOnceMessage().GetMessage() != nil:
			msg = msg.GetViewOnceMessage().GetMessage()
			flags.viewOnce = true
		default:
			return msg, flags
		}
	}
	return msg, flags
}

// contentText is the text a message shows: its body, or the caption of its media.
func contentText(msg *waE2E.Message) string {
	if msg == nil {
		return ""
	}
	if msg.GetConversation() != "" {
		return msg.GetConversation()
	}
	if text := msg.GetExtendedTextMessage().GetText(); text != "" {
		return text
	}
	if media, ok := mediaOf(msg); ok {
		return media.caption
	}
	return ""
}

// contextInfo returns the reply and expiry context of a message, or nil when it has none.
func contextInfo(msg *waE2E.Message) *waE2E.ContextInfo {
	switch {
	case msg.GetExtendedTextMessage() != nil:
		return msg.GetExtendedTextMessage().GetContextInfo()
	case msg.GetImageMessage() != nil:
		return msg.GetImageMessage().GetContextInfo()
	case msg.GetVideoMessage() != nil:
		return msg.GetVideoMessage().GetContextInfo()
	case msg.GetAudioMessage() != nil:
		return msg.GetAudioMessage().GetContextInfo()
	case msg.GetDocumentMessage() != nil:
		return msg.GetDocumentMessage().GetContextInfo()
	case msg.GetStickerMessage() != nil:
		return msg.GetStickerMessage().GetContextInfo()
	}
	return nil
}

// hasOtherContent reports whether the message holds a field the lane does not show.
func hasOtherContent(msg *waE2E.Message) bool {
	found := false
	msg.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if !ignorableFields[fd.Name()] {
			found = true
		}
		return !found
	})
	return found
}

// skippedChat reports chats the account does not import: status updates, broadcast lists and
// channels.
func skippedChat(chat types.JID) bool {
	switch chat.Server {
	case types.BroadcastServer, types.NewsletterServer:
		return true
	}
	return false
}

func chatRef(chat types.JID) string {
	return chat.ToNonAD().String()
}

func messageRef(chat types.JID, id string) string {
	return chatRef(chat) + "/" + id
}

// senderRef names the author of a message; a chat with no sender is its own author.
func senderRef(info types.MessageInfo) string {
	if info.Sender.IsEmpty() {
		return chatRef(info.Chat)
	}
	return info.Sender.ToNonAD().String()
}

// timeMs converts a message time to milliseconds, using the clock when the time is missing.
func timeMs(t time.Time) int64 {
	if t.IsZero() {
		return nowMs()
	}
	return t.UnixMilli()
}

func nowMs() int64 { return time.Now().UnixMilli() }

// cleanText makes a string safe for the payload: valid UTF-8, no NUL, at most max runes. Cuts
// never split a rune.
func cleanText(s string, max int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(s, "\x00", "")
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}

// validRef accepts a reference of 1 to 256 characters of valid text without NUL.
func validRef(ref string) bool {
	n := utf8.RuneCountInString(ref)
	return utf8.ValidString(ref) && n >= 1 && n <= maxRefChars && !strings.ContainsRune(ref, 0)
}

// validEmoji accepts one to maxEmojiChars runes of valid text without NUL.
func validEmoji(s string) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= 1 && n <= maxEmojiChars && !strings.ContainsRune(s, 0)
}

// randomRef returns an opaque reference of 16 random bytes.
func randomRef() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
