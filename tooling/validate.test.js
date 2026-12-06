// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, rm, writeFile, symlink, link, truncate } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { assertNoCollisions, validateTree } from './validate.js';

const MIB = 1024 * 1024;
const PNG = Buffer.from('89504e470d0a1a0a', 'hex');

async function withPackage(run) {
  const root = await mkdtemp(join(tmpdir(), 'peppy-package-'));
  try {
    await run(root);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
}

async function writePackage(root, { manifest = {}, files = {} } = {}) {
  const defaults = {
    id: 'com.example.test',
    name: 'Test',
    version: '1.0.0',
    apiVersion: 1,
    main: 'main.js',
    icon: 'assets/icon.png',
    permissions: [],
    origins: [],
    contributes: { views: [{ id: 'inbox', title: 'Inbox' }] },
  };
  const entries = { 'peppy-plugin.json': JSON.stringify({ ...defaults, ...manifest }), 'main.js': '', 'assets/icon.png': PNG, ...files };
  for (const [path, content] of Object.entries(entries)) {
    await mkdir(dirname(join(root, path)), { recursive: true });
    await writeFile(join(root, path), content);
  }
}

test('validates a valid package and rejects links and oversized files', () =>
  withPackage(async (root) => {
    await writePackage(root);
    await validateTree(root);
    await symlink('main.js', join(root, 'link'));
    await assert.rejects(validateTree(root), /regular files/);
    await rm(join(root, 'link'));
    await writeFile(join(root, 'large.bin'), Buffer.alloc(4 * MIB + 1));
    await assert.rejects(validateTree(root), /file size/);
  }));

test('rejects more than 500 files', () =>
  withPackage(async (root) => {
    await writePackage(root);
    await Promise.all(Array.from({ length: 501 }, (_, index) => writeFile(join(root, `f${index}.txt`), '')));
    await assert.rejects(validateTree(root), /file count limit/);
  }));

test('rejects more than 40 MiB unpacked', () =>
  withPackage(async (root) => {
    await writePackage(root);
    await mkdir(join(root, 'bulk'));
    for (let index = 0; index < 11; index += 1) {
      const path = join(root, 'bulk', `${index}.bin`);
      await writeFile(path, '');
      await truncate(path, 4 * MIB);
    }
    await assert.rejects(validateTree(root), /unpacked size limit/);
  }));

test('rejects hard links', () =>
  withPackage(async (root) => {
    await writePackage(root);
    await link(join(root, 'main.js'), join(root, 'alias.js'));
    await assert.rejects(validateTree(root), /hard links/);
  }));

test('rejects case-colliding paths', () => {
  assert.throws(() => assertNoCollisions(['Readme.md', 'README.md']), /colliding paths/);
});

test('rejects Unicode NFC-colliding paths', () => {
  assert.throws(() => assertNoCollisions(['caf\u00e9.txt', 'cafe\u0301.txt']), /colliding paths/);
});

test('rejects Windows reserved names', () =>
  withPackage(async (root) => {
    await writePackage(root, { files: { 'CON.txt': 'x' } });
    await assert.rejects(validateTree(root), /Invalid package path/);
  }));

test('rejects a bad plugin id', () =>
  withPackage(async (root) => {
    await writePackage(root, { manifest: { id: 'Bad_ID' } });
    await assert.rejects(validateTree(root), /Invalid plugin id/);
  }));

test('rejects an unknown permission', () =>
  withPackage(async (root) => {
    await writePackage(root, { manifest: { permissions: ['files:everything'] } });
    await assert.rejects(validateTree(root), /Invalid permissions/);
  }));

test('rejects a non-https origin', () =>
  withPackage(async (root) => {
    await writePackage(root, { manifest: { origins: ['http://example.com'] } });
    await assert.rejects(validateTree(root), /Invalid origins/);
  }));

test('rejects an IP-literal origin', () =>
  withPackage(async (root) => {
    await writePackage(root, { manifest: { origins: ['https://127.0.0.1'] } });
    await assert.rejects(validateTree(root), /Invalid origins/);
  }));

test('rejects a missing icon', () =>
  withPackage(async (root) => {
    await writePackage(root, { manifest: { icon: undefined } });
    await assert.rejects(validateTree(root), /Invalid icon/);
  }));

test('rejects a non-image asset', () =>
  withPackage(async (root) => {
    await writePackage(root, { files: { 'assets/notes.txt': 'hello' } });
    await assert.rejects(validateTree(root), /PNG, JPEG or WebP/);
  }));

function tabWithNetworks(networks) {
  return { contributes: { conversationTabs: [{ id: 'chat-info', title: 'Chat info', networks }] } };
}

test('accepts conversation tab networks when absent or valid', () =>
  withPackage(async (root) => {
    await writePackage(root, { manifest: { contributes: { conversationTabs: [{ id: 'chat-info', title: 'Chat info' }] } } });
    await validateTree(root);
    await writePackage(root, { manifest: tabWithNetworks(['whatsapp', 'phone']) });
    await validateTree(root);
  }));

test('rejects invalid conversation tab networks', async () => {
  const invalid = [null, [], ['whatsapp', 'whatsapp'], ['WhatsApp'], ['1x'], ['a:b'], Array.from({ length: 9 }, (_, index) => `net-${index}`), 'whatsapp'];
  for (const networks of invalid) {
    await withPackage(async (root) => {
      await writePackage(root, { manifest: tabWithNetworks(networks) });
      await assert.rejects(validateTree(root), /Invalid contributions/, JSON.stringify(networks));
    });
  }
});

test('rejects networks on a view', () =>
  withPackage(async (root) => {
    await writePackage(root, { manifest: { contributes: { views: [{ id: 'inbox', title: 'Inbox', networks: ['whatsapp'] }] } } });
    await assert.rejects(validateTree(root), /Invalid contributions/);
  }));
