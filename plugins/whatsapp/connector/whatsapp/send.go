// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/mattv8/peppy/services/connector/bridge/network"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

// Error codes reported on failed sends. Each names one refusal or pre-send failure.
const (
	errInvalidRequest      = "invalid_request"
	errAccountUnavailable  = "account_unavailable"
	errConversationRefused = "conversation_unavailable"
	errStorageUnavailable  = "storage_unavailable"
	errNotLoggedIn         = "not_logged_in"
	errNotConnected        = "not_connected"
	sendIDDomain           = "peppy.whatsapp.send.v1\x00"
	sendIDDigestBytes      = 9
)

// Send makes exactly one SendMessage attempt. The WhatsApp message id is derived from the request
// id, so a host retry of the same request is recognised by WhatsApp rather than delivered twice.
// Only failures that prove the frame never left are reported as failed; any other error may
// have delivered the message, so it is reported as unknown.
func (n *Network) Send(ctx context.Context, req network.SendRequest) network.SendResult {
	result := network.SendResult{RequestID: req.RequestID, Outcome: network.SendFailed}
	if err := req.Validate(); err != nil || req.Network != NetworkID {
		result.ErrorCode = errInvalidRequest
		return result
	}
	acct, ok := n.accountByID(req.AccountID)
	if !ok {
		result.ErrorCode = errAccountUnavailable
		return result
	}
	client, ok := n.connectedClient(acct)
	if !ok {
		result.ErrorCode = errAccountUnavailable
		return result
	}
	to, ok := sendTarget(req.ConversationRef)
	if !ok {
		result.ErrorCode = errConversationRefused
		return result
	}

	id := sendMessageID(req.RequestID)
	ref := to.String() + "/" + string(id)
	// Record the send before it leaves, so the echo of this message carries the request id even
	// when it arrives before SendMessage returns. A failed record means nothing was sent.
	if err := n.rememberSend(ctx, acct, ref, req.RequestID); err != nil {
		result.ErrorCode = errStorageUnavailable
		return result
	}
	msg := n.outgoingMessage(ctx, acct, to, req)
	if _, err := client.SendMessage(ctx, to, msg, id); err != nil {
		return sendError(result, err)
	}
	result.Outcome = network.SendSent
	result.RemoteID = ref
	return result
}

// sendError maps a SendMessage error to a failed outcome when it proves nothing left the
// device, and to unknown otherwise.
func sendError(result network.SendResult, err error) network.SendResult {
	switch {
	case errors.Is(err, whatsmeow.ErrNotLoggedIn):
		result.ErrorCode = errNotLoggedIn
	case errors.Is(err, whatsmeow.ErrNotConnected), errors.Is(err, whatsmeow.ErrClientIsNil):
		result.ErrorCode = errNotConnected
	default:
		result.Outcome = network.SendUnknown
	}
	return result
}

// connectedClient returns the account's client when the account is connected.
func (n *Network) connectedClient(acct *account) (waClient, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return acct.client, acct.status == network.AccountConnected && acct.client != nil
}

// sendTarget parses a conversation ref. Only one-to-one, linked-identity and group chats are
// accepted; broadcast lists, the status feed and newsletters are refused.
func sendTarget(ref string) (types.JID, bool) {
	jid, err := types.ParseJID(ref)
	if err != nil || jid.IsEmpty() {
		return types.JID{}, false
	}
	switch jid.Server {
	case types.DefaultUserServer, types.HiddenUserServer, types.GroupServer:
		return jid.ToNonAD(), true
	default:
		return types.JID{}, false
	}
}

// outgoingMessage builds the text message. It quotes the reply target only when the account index
// knows the quoted message's sender; otherwise the text is sent without a quote.
func (n *Network) outgoingMessage(ctx context.Context, acct *account, to types.JID, req network.SendRequest) *waE2E.Message {
	stanzaID, sender, ok := n.replyQuote(ctx, acct, to, req.ReplyToRef)
	if !ok {
		return &waE2E.Message{Conversation: sendStringPtr(req.Text)}
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: sendStringPtr(req.Text),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:    sendStringPtr(stanzaID),
			Participant: sendStringPtr(sender.ToNonAD().String()),
		},
	}}
}

// replyQuote splits a message ref ("<chat JID>/<message id>") and looks up the quoted sender. The
// quoted message must belong to the conversation being sent to; otherwise there is no quote.
func (n *Network) replyQuote(ctx context.Context, acct *account, conversation types.JID, ref string) (string, types.JID, bool) {
	if ref == "" {
		return "", types.JID{}, false
	}
	chat, messageID, found := strings.Cut(ref, "/")
	if !found || messageID == "" || chat != conversation.String() {
		return "", types.JID{}, false
	}
	sender, ok := n.lookupSender(ctx, acct, ref)
	if !ok || sender.IsEmpty() {
		return "", types.JID{}, false
	}
	return messageID, sender, true
}

// sendMessageID derives the WhatsApp message id from the request id, in WhatsApp's web format.
func sendMessageID(requestID string) types.MessageID {
	sum := sha256.Sum256([]byte(sendIDDomain + requestID))
	return whatsmeow.WebMessageIDPrefix + types.MessageID(strings.ToUpper(hex.EncodeToString(sum[:sendIDDigestBytes])))
}

func sendStringPtr(s string) *string { return &s }
