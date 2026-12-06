// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { createHarness, HostCallError } from '@peppy/plugin-sdk/harness';

const dir = fileURLToPath(new URL('../plugins/whatsapp/desktop/', import.meta.url));
const manifest = JSON.parse(readFileSync(`${dir}peppy-plugin.json`, 'utf8'));
const source = readFileSync(`${dir}main.js`, 'utf8');

test('uses the descriptive plugin name and network view title', () => {
  assert.equal(manifest.name, 'Chats from WhatsApp');
  assert.equal(manifest.contributes.views[0].title, 'WhatsApp');
});

test('limits the chat info tab to WhatsApp conversations', () => {
  const [tab] = manifest.contributes.conversationTabs.filter((entry) => entry.id === 'chat-info');
  assert.deepEqual(tab.networks, ['whatsapp']);
});

const whatsapp = { kind: 'network', network: 'whatsapp', accountId: 'acct-1', label: 'WhatsApp' };
const telegram = { kind: 'network', network: 'telegram', accountId: 'acct-2', label: 'Telegram' };

const conversations = {
  alex: { id: 'wa-alex', title: 'Alex', unread: 2, group: false, source: whatsapp },
  family: { id: 'wa-family', title: 'Family', unread: 0, group: true, source: whatsapp },
  sam: { id: 'carrier-sam', title: 'Sam', unread: 1, group: false },
  team: { id: 'tg-team', title: 'Team', unread: 4, group: true, source: telegram },
};

// A message DTO as messages.page returns it. Pass `null` as `source` for a carrier message, which has no source.
function message(id, conversationId, direction, senderName, source = whatsapp) {
  const dto = {
    id,
    conversationId,
    direction,
    body: `body ${id}`,
    sentAt: '2026-12-04T10:00:00Z',
    attachments: [],
  };
  if (senderName !== undefined) dto.senderName = senderName;
  if (source !== null) dto.source = source;
  return dto;
}

// Fakes the host. `pages` splits the conversation list across cursors; `messages` maps a conversation id to its page.
function fakeHost({ pages = [[]], messages = {}, failMessages = false } = {}) {
  const calls = [];
  const host = (method, args) => {
    calls.push(method);
    if (method === 'conversations.list') {
      const index = args.cursor ? Number(args.cursor) : 0;
      const next = index + 1 < pages.length ? { nextCursor: String(index + 1) } : {};
      return { items: pages[index], ...next };
    }
    if (method === 'messages.page') {
      if (failMessages) throw new HostCallError('unavailable', 'history is not ready');
      return { items: messages[args.conversationId] ?? [] };
    }
    throw new HostCallError('not_found', `no fake for ${method}`);
  };
  return { host, calls };
}

function load(options) {
  const fake = fakeHost(options);
  const harness = createHarness({ manifest, source, host: fake.host });
  return { harness, calls: fake.calls };
}

const view = { kind: 'view', id: 'whatsapp' };
const chatInfo = { kind: 'conversationTab', id: 'chat-info' };
const all = [conversations.alex, conversations.family, conversations.sam, conversations.team];

test('manifest asks only for the two permissions and no origins', () => {
  assert.equal(manifest.id, 'pro.peppy.whatsapp');
  assert.equal(manifest.apiVersion, 1);
  assert.deepEqual(manifest.permissions, ['conversations:list', 'messages:read:open']);
  assert.deepEqual(manifest.origins, []);
  assert.deepEqual(manifest.contributes.views.map((item) => item.id), ['whatsapp']);
  assert.deepEqual(manifest.contributes.conversationTabs.map((item) => item.id), ['chat-info']);
});

test('registers exactly the manifest handlers', () => {
  const { harness } = load();
  assert.deepEqual(harness.registered, {
    views: ['whatsapp'],
    conversationTabs: ['chat-info'],
    messageActions: [],
    composerActions: [],
    settings: false,
  });
});

test('the view shows an empty state when there are no WhatsApp conversations', () => {
  const { harness } = load({ pages: [[conversations.sam, conversations.team]] });
  const json = JSON.stringify(harness.render(view));
  assert.match(json, /No WhatsApp conversations/);
  assert.doesNotMatch(json, /Alex|Sam|Team/);
});

test('the view does not repeat the frame title as a heading', () => {
  const { harness } = load({ pages: [all] });
  assert.doesNotMatch(JSON.stringify(harness.render(view)), /"type":"heading"/);
  const empty = load({ pages: [[]] }).harness;
  assert.doesNotMatch(JSON.stringify(empty.render(view)), /"type":"heading"/);
});

test('the view lists only WhatsApp conversations with unread counts', () => {
  const { harness } = load({ pages: [all] });
  const json = JSON.stringify(harness.render(view));
  assert.match(json, /"title":"Alex"/);
  assert.match(json, /"title":"Family"/);
  assert.match(json, /"text":"2"/);
  assert.doesNotMatch(json, /Sam|Team|carrier|telegram/);
});

test('the view follows conversation list cursors across pages', () => {
  const { harness, calls } = load({ pages: [[conversations.sam], [conversations.alex]] });
  const json = JSON.stringify(harness.render(view));
  assert.match(json, /"title":"Alex"/);
  assert.equal(calls.filter((method) => method === 'conversations.list').length, 2);
});

test('the view matches the WhatsApp network id, not a display label', () => {
  const relabelled = { id: 'wa-relabelled', title: 'Relabelled', unread: 0, group: false, source: { ...whatsapp, label: 'Something else' } };
  const { harness } = load({ pages: [[relabelled]] });
  assert.match(JSON.stringify(harness.render(view)), /"title":"Relabelled"/);
});

test('clicking a WhatsApp row opens that conversation', () => {
  const { harness } = load({ pages: [all] });
  const result = harness.action(view, { type: 'click', id: 'open-conversation', itemId: 'wa-family' });
  assert.deepEqual(result, { kind: 'open', conversationId: 'wa-family' });
});

test('clicking an id that is not a WhatsApp conversation does not open it', () => {
  const { harness } = load({ pages: [all] });
  const result = harness.action(view, { type: 'click', id: 'open-conversation', itemId: 'carrier-sam' });
  assert.equal(result.kind, 'notice');
  assert.equal(result.tone, 'warning');
});

test('chat info reads the network from the latest message, without listing conversations', () => {
  const messages = {
    'wa-alex': [message('m1', 'wa-alex', 'incoming', 'Alex'), message('m2', 'wa-alex', 'outgoing')],
  };
  const { harness, calls } = load({ pages: [all], messages });
  const json = JSON.stringify(harness.render(chatInfo, { conversationId: 'wa-alex' }));
  assert.match(json, /"label":"Network","value":"WhatsApp"/);
  assert.match(json, /"label":"Participants","value":"Alex"/);
  assert.match(json, /"label":"Messages in latest page","value":"2"/);
  assert.equal(calls.includes('conversations.list'), false);
});

test('chat info finds a WhatsApp conversation beyond the first ten list pages', () => {
  // The conversation is only on page 11, so a list scan would miss it. The message source still identifies it.
  const pages = Array.from({ length: 11 }, (_, index) => (index === 10 ? [conversations.alex] : [conversations.sam]));
  const messages = { 'wa-alex': [message('m1', 'wa-alex', 'incoming', 'Alex')] };
  const { harness, calls } = load({ pages, messages });
  const json = JSON.stringify(harness.render(chatInfo, { conversationId: 'wa-alex' }));
  assert.match(json, /"label":"Network","value":"WhatsApp"/);
  assert.doesNotMatch(json, /Not a WhatsApp conversation|Couldn't confirm/);
  assert.equal(calls.includes('conversations.list'), false);
});

test('chat info on an SMS conversation shows a short, calm, non-alarming line', () => {
  const messages = { 'carrier-sam': [message('m1', 'carrier-sam', 'incoming', 'Sam', null)] };
  const { harness } = load({ pages: [all], messages });
  const tree = harness.render(chatInfo, { conversationId: 'carrier-sam' });
  const json = JSON.stringify(tree);
  assert.match(json, /Chat info is available for WhatsApp conversations\./);
  assert.doesNotMatch(json, /Not a WhatsApp conversation|Messages in latest page|"tone":"(warning|error)"/);
  assert.doesNotMatch(json, /"type":"heading"/);
});

test('chat info on another network conversation shows the same calm line', () => {
  const messages = { 'tg-team': [message('m1', 'tg-team', 'incoming', 'Kim', telegram)] };
  const { harness } = load({ pages: [all], messages });
  const json = JSON.stringify(harness.render(chatInfo, { conversationId: 'tg-team' }));
  assert.match(json, /Chat info is available for WhatsApp conversations\./);
  assert.doesNotMatch(json, /Messages in latest page/);
});

test('chat info shows no heading on a WhatsApp conversation', () => {
  const messages = { 'wa-alex': [message('m1', 'wa-alex', 'incoming', 'Alex')] };
  const { harness } = load({ pages: [all], messages });
  assert.doesNotMatch(JSON.stringify(harness.render(chatInfo, { conversationId: 'wa-alex' })), /"type":"heading"/);
});

test('chat info does not claim WhatsApp when the latest page is empty', () => {
  const { harness } = load({ pages: [all], messages: {} });
  const json = JSON.stringify(harness.render(chatInfo, { conversationId: 'wa-alex' }));
  assert.match(json, /Couldn't confirm this is a WhatsApp conversation/);
  assert.doesNotMatch(json, /"value":"WhatsApp"/);
});

test('chat info does not claim WhatsApp when history is unavailable', () => {
  const { harness } = load({ pages: [all], failMessages: true });
  const json = JSON.stringify(harness.render(chatInfo, { conversationId: 'wa-alex' }));
  assert.match(json, /Couldn't confirm this is a WhatsApp conversation/);
  assert.doesNotMatch(json, /"value":"WhatsApp"/);
});

test('chat info lists each incoming sender once and never shows message text', () => {
  const messages = {
    'wa-family': [
      message('m1', 'wa-family', 'incoming', 'Mum'),
      message('m2', 'wa-family', 'incoming', 'Mum'),
      message('m3', 'wa-family', 'incoming', 'Dad'),
      message('m4', 'wa-family', 'outgoing'),
    ],
  };
  const { harness } = load({ pages: [all], messages });
  const json = JSON.stringify(harness.render(chatInfo, { conversationId: 'wa-family' }));
  assert.match(json, /"label":"Participants","value":"Mum, Dad"/);
  assert.match(json, /"label":"Messages in latest page","value":"4"/);
  assert.doesNotMatch(json, /body m1/);
});

test('chat info shows the empty state with no conversation open', () => {
  const { harness } = load({ pages: [all] });
  const json = JSON.stringify(harness.render(chatInfo));
  assert.match(json, /No conversation open/);
});

test('chat info renders for each surface with empty and populated data', () => {
  const { harness } = load({ pages: [[]] });
  assert.ok(harness.render(view));
  assert.ok(harness.render(chatInfo, { conversationId: 'wa-alex' }));
});
