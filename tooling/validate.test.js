// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, rm, writeFile, symlink, link, truncate } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { assertNoCollisions, assertPrintableAscii, checkEntryName, validateTree } from './validate.js';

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

test('reserves the server/ top-level name for the network program', () =>
  withPackage(async (root) => {
    await writePackage(root);
    await mkdir(join(root, 'server'));
    await assert.rejects(validateTree(root), /server\/ is reserved/);
  }));

// Boundary fixtures for Peppy's name rules (crates/plugin-package/src/paths.rs and the bridge's collision check).
const segments = (...lengths) => lengths.map((length) => 'a'.repeat(length)).join('/');

test('accepts the 1024-byte full path and refuses 1025 bytes', () => {
  const at = segments(255, 255, 255, 254, 1);
  assert.equal(Buffer.byteLength(at), 1024);
  assert.doesNotThrow(() => checkEntryName(at));
  const over = segments(255, 255, 255, 254, 2);
  assert.equal(Buffer.byteLength(over), 1025);
  assert.throws(() => checkEntryName(over), /length/);
});

test('accepts a 255-byte component and refuses 256 bytes, counting UTF-8 bytes', () => {
  assert.doesNotThrow(() => checkEntryName(`${'a'.repeat(252)}.js`));
  assert.throws(() => checkEntryName(`${'a'.repeat(253)}.js`), /component length/);
  assert.doesNotThrow(() => checkEntryName(`${'é'.repeat(126)}.js`));
  assert.throws(() => checkEntryName(`${'é'.repeat(127)}.js`), /component length/);
  assert.throws(() => checkEntryName(`${'é'.repeat(128)}`), /component length/);
});

test('refuses control characters, including U+007F and C1 controls', () => {
  for (const name of ['a\u007f.js', 'a\u0085.js', 'a\u009f.js', 'a\u0000.js', 'a\tb.js']) {
    assert.throws(() => checkEntryName(name), /forbidden character/, JSON.stringify(name));
  }
});

test('refuses names that are not NFC', () => {
  assert.throws(() => checkEntryName('cafe\u0301.png'), /not NFC/);
  assert.doesNotThrow(() => checkEntryName('caf\u00e9.png'));
});

test('applies the Windows reserved and trailing-character rules to every component', () => {
  for (const name of ['docs/CON.md', 'COM1.js', 'lpt9/x.js', 'a/x.', 'a/x ', 'a//b', './x', 'a/../b', 'C:x', 'a\\b']) {
    assert.throws(() => checkEntryName(name), /Invalid package path/, name);
  }
  for (const name of ['CONTEXT.js', 'COM10.js', 'nullable.js', 'server/peppy-network.json']) {
    assert.doesNotThrow(() => checkEntryName(name), name);
  }
});

test('a folder and a file of the same name collide, including by case', () => {
  assert.throws(() => assertNoCollisions(['a', 'a/b.js']), /colliding/);
  assert.throws(() => assertNoCollisions(['Server', 'server/peppy-network.json']), /colliding/);
  assert.throws(() => assertNoCollisions(['Foo/a.js', 'foo/b.js']), /colliding/);
  assert.doesNotThrow(() => assertNoCollisions(['Foo/a.js', 'Foo/b.js']));
});

test('printable ASCII names only for combined packages', () => {
  assert.doesNotThrow(() => assertPrintableAscii(['main.js', 'server/bin/linux-amd64/peppy-network-whatsapp', 'a b.txt']));
  assert.throws(() => assertPrintableAscii(['\u0130.txt']), /printable ASCII/);
  assert.throws(() => assertPrintableAscii(['caf\u00e9.txt']), /printable ASCII/);
  assert.throws(() => assertPrintableAscii(['tab\tname']), /printable ASCII/);
  assert.throws(() => assertPrintableAscii(['\u007f']), /printable ASCII/);
});
