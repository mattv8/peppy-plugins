// SPDX-License-Identifier: Apache-2.0
// Chats from WhatsApp, a Peppy plugin. It adds a WhatsApp view that lists WhatsApp conversations and
// opens one on click, and a Chat info tab for WhatsApp conversations. It reads conversation titles,
// unread counts and the latest message page of the open conversation, and it keeps nothing. It never
// sends anything.

const NETWORK_ID = "whatsapp";
const LIST_PAGE_SIZE = 100;
const MAX_LIST_PAGES = 10;
const HISTORY_PAGE_SIZE = 50;

function isWhatsAppSource(source) {
  return source !== undefined && source.kind === "network" && source.network === NETWORK_ID;
}

// Lists WhatsApp conversations for the view only. Bounded: at most MAX_LIST_PAGES pages.
function whatsappConversations() {
  const found = [];
  let cursor;
  for (let page = 0; page < MAX_LIST_PAGES; page += 1) {
    const args = { limit: LIST_PAGE_SIZE };
    if (cursor !== undefined) args.cursor = cursor;
    const result = peppy.host.call("conversations.list", args);
    found.push(...result.items.filter((conversation) => isWhatsAppSource(conversation.source)));
    if (result.nextCursor === undefined) break;
    cursor = result.nextCursor;
  }
  return found;
}

// Each message carries its conversation's network source (absent means carrier). The newest message decides.
function networkOf(messages) {
  const newest = messages[messages.length - 1];
  return newest === undefined ? undefined : newest.source;
}

function participantNames(messages) {
  const names = [];
  for (const message of messages) {
    if (message.direction !== "incoming") continue;
    const name = message.senderName ?? message.senderAddress;
    if (name && !names.includes(name)) names.push(name);
  }
  return names;
}

function renderView() {
  const conversations = whatsappConversations();
  const body =
    conversations.length === 0
      ? peppy.ui.empty("No WhatsApp conversations", "WhatsApp chats appear here once the account is connected in Connected apps.")
      : peppy.ui.list(
          conversations.map((conversation) => ({
            id: conversation.id,
            title: conversation.title || "WhatsApp chat",
            subtitle: conversation.group ? "Group" : undefined,
            badge: conversation.unread > 0 ? { text: String(conversation.unread), tone: "info" } : undefined,
            actionId: "open-conversation",
          })),
        );
  // The host frame already shows the plugin name, so the view starts with the list, not a repeated heading.
  return peppy.ui.tree(peppy.ui.stack([body]));
}

function unconfirmed() {
  return peppy.ui.tree(peppy.ui.text("Couldn't confirm this is a WhatsApp conversation.", { tone: "warning" }));
}

function renderChatInfo(conversationId) {
  if (!conversationId) {
    return peppy.ui.tree(peppy.ui.empty("No conversation open"));
  }
  let messages;
  try {
    messages = peppy.host.call("messages.page", { conversationId, limit: HISTORY_PAGE_SIZE }).items;
  } catch (error) {
    return unconfirmed();
  }
  const source = networkOf(messages);
  if (messages.length === 0) {
    return unconfirmed();
  }
  if (!isWhatsAppSource(source)) {
    return peppy.ui.tree(peppy.ui.text("Chat info is available for WhatsApp conversations.", { muted: true }));
  }
  const names = participantNames(messages);
  return peppy.ui.tree(
    peppy.ui.stack([
      peppy.ui.keyValue([
        { label: "Network", value: source.label },
        { label: "Participants", value: names.length > 0 ? names.join(", ") : "Not known yet" },
        { label: "Messages in latest page", value: String(messages.length) },
      ]),
    ]),
  );
}

peppy.register({
  views: {
    whatsapp: {
      render() {
        return renderView();
      },
      action(ctx, event) {
        if (event.type !== "click" || event.id !== "open-conversation" || !event.itemId) {
          return { kind: "none" };
        }
        const stillWhatsApp = whatsappConversations().some((conversation) => conversation.id === event.itemId);
        if (!stillWhatsApp) {
          return { kind: "notice", tone: "warning", text: "That WhatsApp conversation is no longer available." };
        }
        return { kind: "open", conversationId: event.itemId };
      },
    },
  },

  conversationTabs: {
    "chat-info": {
      render(ctx) {
        return renderChatInfo(ctx.conversationId);
      },
      action() {
        return { kind: "none" };
      },
    },
  },
});
