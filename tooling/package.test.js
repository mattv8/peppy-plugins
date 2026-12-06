// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdir, mkdtemp, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { crc32, inflateRawSync } from 'node:zlib';
import { buildPackage, parsePackageArguments } from './package.js';
import { assertPackageNames } from './validate.js';

const DESKTOP = fileURLToPath(new URL('../plugins/whatsapp/desktop/', import.meta.url));
const desktopVersion = JSON.parse(await readFile(join(DESKTOP, 'peppy-plugin.json'), 'utf8')).version;
const whatsapp = { id: 'whatsapp', name: 'Chats from WhatsApp', source: DESKTOP, network: { id: 'whatsapp', program: 'peppy-network-whatsapp' } };
const desktopOnly = { id: 'whatsapp', name: 'Chats from WhatsApp', source: DESKTOP };
const PROGRAM = 'bin/linux-amd64/peppy-network-whatsapp';
const PROGRAM_ARM = 'bin/linux-arm64/peppy-network-whatsapp';

async function withTemp(run) {
  const root = await mkdtemp(join(tmpdir(), 'peppy-pack-'));
  try {
    await run(root);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
}

// Writes the server/ tree that the Docker build produces, under `<root>/server`. `root` is the --server directory.
async function writeServer(root, { arches = ['amd64'], extra = {} } = {}) {
  const files = {
    COPYING: 'GPL text\n',
    LICENSE: 'Apache text\n',
    SOURCE: 'source offer\n',
    'THIRD_PARTY_NOTICES.md': '# Notices\n',
    'whatsmeow-send-safety.patch': 'patch\n',
    'licenses/go/module/LICENSE': 'module licence\n',
    ...extra,
  };
  for (const arch of arches) files[`bin/linux-${arch}/peppy-network-whatsapp`] = `program ${arch}\n`;
  for (const [path, content] of Object.entries(files)) {
    const full = join(root, 'server', path);
    await mkdir(dirname(full), { recursive: true });
    await writeFile(full, content);
  }
  return root;
}

// Parses a ZIP written by package.js, checking the fixed fields that the packager promises.
function readZip(buffer) {
  const end = buffer.length - 22;
  assert.equal(buffer.readUInt32LE(end), 0x06054b50, 'end record');
  assert.equal(buffer.readUInt16LE(end + 20), 0, 'no archive comment');
  const count = buffer.readUInt16LE(end + 10);
  let offset = buffer.readUInt32LE(end + 16);
  const entries = [];
  for (let index = 0; index < count; index += 1) {
    assert.equal(buffer.readUInt32LE(offset), 0x02014b50, 'central header');
    const nameLength = buffer.readUInt16LE(offset + 28);
    assert.equal(buffer.readUInt16LE(offset + 30), 0, 'no central extra field');
    assert.equal(buffer.readUInt16LE(offset + 32), 0, 'no entry comment');
    const local = buffer.readUInt32LE(offset + 42);
    const name = buffer.toString('utf8', offset + 46, offset + 46 + nameLength);
    assert.equal(buffer.readUInt32LE(local), 0x04034b50, 'local header');
    assert.equal(buffer.readUInt16LE(local + 28), 0, 'no local extra field');
    const localNameLength = buffer.readUInt16LE(local + 26);
    const packedLength = buffer.readUInt32LE(offset + 20);
    const data = buffer.subarray(local + 30 + localNameLength, local + 30 + localNameLength + packedLength);
    const content = inflateRawSync(data);
    entries.push({
      name,
      flags: buffer.readUInt16LE(offset + 8),
      method: buffer.readUInt16LE(offset + 10),
      time: buffer.readUInt16LE(offset + 12),
      date: buffer.readUInt16LE(offset + 14),
      mode: buffer.readUInt32LE(offset + 38) >>> 16,
      content,
      crcOk: crc32(content) === buffer.readUInt32LE(offset + 16),
    });
    offset += 46 + nameLength;
  }
  return entries;
}

function byName(entries, name) {
  const entry = entries.find((item) => item.name === name);
  assert.ok(entry, `missing ${name}`);
  return entry;
}

test('desktop-only packaging keeps the desktop files at the root and is byte-identical across runs', () =>
  withTemp(async (root) => {
    const first = await buildPackage({ plugin: desktopOnly, outputDir: join(root, 'a') });
    const second = await buildPackage({ plugin: desktopOnly, outputDir: join(root, 'b') });
    const bytes = await readFile(first);
    assert.deepEqual(bytes, await readFile(second));
    const entries = readZip(bytes);
    const names = entries.map((entry) => entry.name);
    assert.deepEqual(names, [...names].sort((a, b) => Buffer.compare(Buffer.from(a), Buffer.from(b))));
    assert.ok(names.includes('peppy-plugin.json') && names.includes('main.js'));
    assert.ok(names.every((name) => !name.startsWith('server/')));
    assert.ok(entries.every((entry) => entry.crcOk && entry.method === 8 && (entry.flags & 0x0800) && entry.time === 0 && entry.date === 0x0021));
    assert.ok(entries.every((entry) => entry.mode === 0o100644));
  }));

test('desktop-only packaging writes the checksum files', () =>
  withTemp(async (root) => {
    const archive = await buildPackage({ plugin: desktopOnly, outputDir: root });
    const bytes = await readFile(archive);
    const hash = createHash('sha256').update(bytes).digest('hex');
    assert.equal(await readFile(`${archive}.sha256`, 'utf8'), `${hash}  whatsapp.zip\n`);
    assert.equal(await readFile(join(root, 'SHA256SUMS'), 'utf8'), `${hash}  whatsapp.zip\n`);
  }));

test('combined packaging writes server/ with a generated peppy-network.json', () =>
  withTemp(async (root) => {
    const serverDir = await writeServer(join(root, 'in'), { arches: ['amd64', 'arm64'] });
    const archive = await buildPackage({ plugin: whatsapp, serverDir, outputDir: join(root, 'out') });
    const entries = readZip(await readFile(archive));
    const manifest = JSON.parse(byName(entries, 'server/peppy-network.json').content.toString('utf8'));
    const amd = byName(entries, `server/${PROGRAM}`).content;
    const arm = byName(entries, `server/${PROGRAM_ARM}`).content;
    assert.deepEqual(manifest, {
      schema: 1,
      id: 'pro.peppy.whatsapp',
      version: desktopVersion,
      pluginApi: 1,
      network: 'whatsapp',
      programs: {
        'linux/amd64': { path: PROGRAM, sha256: createHash('sha256').update(amd).digest('hex') },
        'linux/arm64': { path: PROGRAM_ARM, sha256: createHash('sha256').update(arm).digest('hex') },
      },
    });
    assert.ok(entries.some((entry) => entry.name === 'main.js'));
    assert.ok(entries.every((entry) => entry.name.startsWith('server/') || !entry.name.includes('/')));
  }));

test('combined packaging sorts names and fixes times and modes', () =>
  withTemp(async (root) => {
    const serverDir = await writeServer(join(root, 'in'), { arches: ['amd64', 'arm64'] });
    const archive = await buildPackage({ plugin: whatsapp, serverDir, outputDir: join(root, 'out') });
    const entries = readZip(await readFile(archive));
    const names = entries.map((entry) => entry.name);
    assert.deepEqual(names, [...names].sort((a, b) => Buffer.compare(Buffer.from(a), Buffer.from(b))));
    assert.ok(names.every((name) => !name.endsWith('/')), 'no directory entries');
    for (const entry of entries) {
      assert.equal(entry.method, 8, entry.name);
      assert.equal(entry.flags & 0x0800, 0x0800, entry.name);
      assert.equal(entry.time, 0, entry.name);
      assert.equal(entry.date, 0x0021, entry.name);
      assert.equal(entry.crcOk, true, entry.name);
      const mode = entry.name === `server/${PROGRAM}` || entry.name === `server/${PROGRAM_ARM}` ? 0o100755 : 0o100644;
      assert.equal(entry.mode, mode, entry.name);
    }
  }));

test('combined packaging is byte-identical across two runs', () =>
  withTemp(async (root) => {
    const serverDir = await writeServer(join(root, 'in'), { arches: ['amd64', 'arm64'] });
    const first = await buildPackage({ plugin: whatsapp, serverDir, outputDir: join(root, 'a') });
    const second = await buildPackage({ plugin: whatsapp, serverDir, outputDir: join(root, 'b') });
    assert.deepEqual(await readFile(first), await readFile(second));
  }));

test('a single-arch combined package lists only that program', () =>
  withTemp(async (root) => {
    const serverDir = await writeServer(join(root, 'in'), { arches: ['amd64'] });
    const archive = await buildPackage({ plugin: whatsapp, serverDir, outputDir: join(root, 'out') });
    const manifest = JSON.parse(byName(readZip(await readFile(archive)), 'server/peppy-network.json').content.toString('utf8'));
    assert.deepEqual(Object.keys(manifest.programs), ['linux/amd64']);
  }));

test('parses the package arguments', () => {
  assert.deepEqual(parsePackageArguments(['whatsapp']), { pluginId: 'whatsapp', serverDir: undefined });
  assert.deepEqual(parsePackageArguments(['whatsapp', '--', '--server', 'dist']), { pluginId: 'whatsapp', serverDir: 'dist' });
  assert.deepEqual(parsePackageArguments(['--server', 'dist', 'whatsapp']), { pluginId: 'whatsapp', serverDir: 'dist' });
  assert.throws(() => parsePackageArguments([]), /Usage/);
  assert.throws(() => parsePackageArguments(['whatsapp', '--server']), /Usage/);
  assert.throws(() => parsePackageArguments(['whatsapp', '--server', 'a', '--server', 'b']), /Usage/);
  assert.throws(() => parsePackageArguments(['whatsapp', '--bogus']), /Unknown option/);
  assert.throws(() => parsePackageArguments(['--server=dist', 'whatsapp']), /Unknown option/);
  assert.throws(() => parsePackageArguments(['a', 'b']), /Usage/);
});

test('a desktop file named Server is fine without a server/ tree', () =>
  withTemp(async (root) => {
    const source = join(root, 'desktop');
    await mkdir(source);
    await writeFile(join(source, 'peppy-plugin.json'), await readFile(join(DESKTOP, 'peppy-plugin.json')));
    await writeFile(join(source, 'main.js'), '');
    await writeFile(join(source, 'icon.png'), await readFile(join(DESKTOP, 'icon.png')));
    await writeFile(join(source, 'Server'), 'x');
    await buildPackage({ plugin: { id: 'whatsapp', name: 'x', source }, outputDir: join(root, 'out') });
  }));

test('rejects a desktop file named Server when a combined server/ tree is packaged', () =>
  withTemp(async (root) => {
    const source = join(root, 'desktop');
    await mkdir(source);
    await writeFile(join(source, 'peppy-plugin.json'), await readFile(join(DESKTOP, 'peppy-plugin.json')));
    await writeFile(join(source, 'main.js'), '');
    await writeFile(join(source, 'icon.png'), await readFile(join(DESKTOP, 'icon.png')));
    await writeFile(join(source, 'Server'), 'x');
    const serverDir = await writeServer(join(root, 'in'));
    await assert.rejects(
      buildPackage({ plugin: { ...whatsapp, source }, serverDir, outputDir: join(root, 'out') }),
      /colliding paths/,
    );
  }));

test('rejects a root peppy-plugin.json over the bridge manifest cap in a combined package', () =>
  withTemp(async (root) => {
    const source = join(root, 'desktop');
    await mkdir(source);
    const manifest = JSON.parse(await readFile(join(DESKTOP, 'peppy-plugin.json'), 'utf8'));
    const padded = `${JSON.stringify(manifest)}${' '.repeat(64 * 1024)}`;
    await writeFile(join(source, 'peppy-plugin.json'), padded);
    await writeFile(join(source, 'main.js'), '');
    await writeFile(join(source, 'icon.png'), await readFile(join(DESKTOP, 'icon.png')));
    const serverDir = await writeServer(join(root, 'in'));
    await assert.rejects(
      buildPackage({ plugin: { ...whatsapp, source }, serverDir, outputDir: join(root, 'out') }),
      /larger than 65536 bytes/,
    );
    // The desktop-only package keeps today's rules, so it still builds.
    await buildPackage({ plugin: { id: 'whatsapp', name: 'x', source }, outputDir: join(root, 'desktop-out') });
  }));

test('rejects a desktop file whose name carries a control character', () =>
  withTemp(async (root) => {
    const source = join(root, 'desktop');
    await mkdir(source);
    await writeFile(join(source, 'peppy-plugin.json'), await readFile(join(DESKTOP, 'peppy-plugin.json')));
    await writeFile(join(source, 'main.js'), '');
    await writeFile(join(source, 'icon.png'), await readFile(join(DESKTOP, 'icon.png')));
    await writeFile(join(source, 'bad\u007f.txt'), 'x');
    await assert.rejects(buildPackage({ plugin: { id: 'whatsapp', name: 'x', source }, outputDir: join(root, 'out') }), /Invalid package path/);
  }));

async function expectRejection(setup, pattern, options = {}) {
  await withTemp(async (root) => {
    const serverDir = await setup(root);
    await assert.rejects(buildPackage({ plugin: whatsapp, serverDir, outputDir: join(root, 'out'), ...options }), pattern);
  });
}

test('rejects a symlink in the server tree', () =>
  expectRejection(async (root) => {
    const dir = await writeServer(join(root, 'in'));
    await symlink('../COPYING', join(dir, 'server', 'licenses', 'LINK'));
    return dir;
  }, /regular files and directories/));

test('rejects an unexpected top-level file in server/', () =>
  expectRejection(async (root) => writeServer(join(root, 'in'), { extra: { 'README.txt': 'x' } }), /Unexpected server\/ entry: README.txt/));

test('rejects a generated peppy-network.json in the input', () =>
  expectRejection(async (root) => writeServer(join(root, 'in'), { extra: { 'peppy-network.json': '{}' } }), /generated by the packager/));

test('rejects a server tree with no program', () =>
  expectRejection(async (root) => {
    const dir = await writeServer(join(root, 'in'));
    await rm(join(dir, 'server', 'bin'), { recursive: true });
    return dir;
  }, /has no program/));

test('rejects a platform directory without the program', () =>
  expectRejection(async (root) => {
    const dir = await writeServer(join(root, 'in'), { arches: ['amd64', 'arm64'] });
    await rm(join(dir, 'server', PROGRAM_ARM));
    return dir;
  }, /has no peppy-network-whatsapp/));

test('rejects an architecture other than amd64 or arm64', () =>
  expectRejection(async (root) => {
    const dir = await writeServer(join(root, 'in'));
    await mkdir(join(dir, 'server', 'bin', 'linux-386'), { recursive: true });
    await writeFile(join(dir, 'server', 'bin', 'linux-386', 'peppy-network-whatsapp'), 'x');
    return dir;
  }, /Unsupported server platform: bin\/linux-386/));

test('rejects a program that is not the registered name', () =>
  expectRejection(async (root) => {
    const dir = await writeServer(join(root, 'in'));
    await writeFile(join(dir, 'server', 'bin', 'linux-amd64', 'other-tool'), 'x');
    return dir;
  }, /Unexpected server program/));

test('rejects --server for a plugin without network metadata', async () => {
  await withTemp(async (root) => {
    const serverDir = await writeServer(join(root, 'in'));
    await assert.rejects(buildPackage({ plugin: desktopOnly, serverDir, outputDir: join(root, 'out') }), /no network program/);
  });
});

test('rejects a server tree that is missing a required notice', () =>
  expectRejection(async (root) => {
    const dir = await writeServer(join(root, 'in'));
    await rm(join(dir, 'server', 'SOURCE'));
    return dir;
  }, /missing SOURCE/));

test('enforces the archive, entry and server size limits', async () => {
  await expectRejection(
    async (root) => writeServer(join(root, 'in')),
    /server\/ file exceeds size limit/,
    { limits: { serverFileBytes: 4 } },
  );
  await expectRejection(
    async (root) => writeServer(join(root, 'in')),
    /server\/ exceeds unpacked size limit/,
    { limits: { serverUnpackedBytes: 16 } },
  );
  await expectRejection(
    async (root) => writeServer(join(root, 'in')),
    /Package exceeds packed size limit/,
    { limits: { archiveBytes: 100 } },
  );
  await expectRejection(
    async (root) => writeServer(join(root, 'in')),
    /Package exceeds entry limit/,
    { limits: { entries: 3 } },
  );
});

test('rejects the desktop-only ZIP over its 20 MiB limit', () =>
  withTemp(async (root) => {
    await assert.rejects(buildPackage({ plugin: desktopOnly, outputDir: root, limits: { desktopPackedBytes: 10 } }), /packed size limit/);
  }));

test('desktop source may not carry a server/ directory', () =>
  withTemp(async (root) => {
    const source = join(root, 'desktop');
    await mkdir(join(source, 'server'), { recursive: true });
    await writeFile(join(source, 'peppy-plugin.json'), await readFile(join(DESKTOP, 'peppy-plugin.json')));
    await writeFile(join(source, 'main.js'), '');
    await writeFile(join(source, 'icon.png'), await readFile(join(DESKTOP, 'icon.png')));
    await assert.rejects(buildPackage({ plugin: { id: 'whatsapp', name: 'x', source }, outputDir: join(root, 'out') }), /server\/ is reserved/);
  }));

// Combined packages accept only printable ASCII names, so the case check matches the bridge's strings.ToLower.
async function sourceWithFiles(root, names) {
  const source = join(root, 'desktop');
  await mkdir(source);
  await writeFile(join(source, 'peppy-plugin.json'), await readFile(join(DESKTOP, 'peppy-plugin.json')));
  await writeFile(join(source, 'main.js'), '');
  await writeFile(join(source, 'icon.png'), await readFile(join(DESKTOP, 'icon.png')));
  for (const name of names) await writeFile(join(source, name), 'x');
  return source;
}

test('refuses a non-ASCII name in a combined package with a clear message', () =>
  withTemp(async (root) => {
    const source = await sourceWithFiles(root, ['\u0130.txt']);
    const serverDir = await writeServer(join(root, 'in'));
    await assert.rejects(
      buildPackage({ plugin: { ...whatsapp, source }, serverDir, outputDir: join(root, 'out') }),
      /Combined packages need printable ASCII names; "İ\.txt" is not/,
    );
  }));

test('refuses İ next to i in a combined package', () =>
  withTemp(async (root) => {
    const source = await sourceWithFiles(root, ['\u0130.txt', 'i.txt']);
    const serverDir = await writeServer(join(root, 'in'));
    await assert.rejects(
      buildPackage({ plugin: { ...whatsapp, source }, serverDir, outputDir: join(root, 'out') }),
      /printable ASCII/,
    );
  }));

test('keeps desktop-only packages with non-ASCII names unchanged', () =>
  withTemp(async (root) => {
    const source = await sourceWithFiles(root, ['caf\u00e9.txt']);
    await buildPackage({ plugin: { id: 'whatsapp', name: 'x', source }, outputDir: join(root, 'out') });
  }));

test('refuses an ASCII case collision among emitted names', () => {
  // Checked on the name set: case-insensitive file systems cannot hold both spellings on disk.
  assert.throws(() => assertPackageNames(['Foo/a.js', 'foo/b.js', 'main.js']), /colliding paths/);
  assert.throws(() => assertPackageNames(['Server', 'server/peppy-network.json']), /colliding paths/);
  assert.doesNotThrow(() => assertPackageNames(['Foo/a.js', 'Foo/b.js']));
});
