// SPDX-License-Identifier: Apache-2.0
import { createHash } from 'node:crypto';
import { lstat, mkdir, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises';
import { isDeepStrictEqual } from 'node:util';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { crc32, deflateRawSync } from 'node:zlib';
import { pluginById, preparedSource } from './plugins.js';
import {
  assertPackageNames,
  assertPackedSize,
  assertPrintableAscii,
  MAX_MANIFEST_BYTES,
  PACKAGE_LIMITS,
  validateServerTree,
  validateTree,
} from './validate.js';

const USAGE = 'pnpm run package <plugin-id> [-- --server <dir>]';
const SERVER_PREFIX = 'server/';
const DESKTOP_MANIFEST = 'peppy-plugin.json';
const MANIFEST_NAME = `${SERVER_PREFIX}peppy-network.json`;
const MODE_FILE = 0o644;
const MODE_PROGRAM = 0o755;
const S_IFREG = 0o100000;
const NETWORK_ID = /^[a-z0-9-]{1,32}$/;
const PROGRAM_NAME = /^[a-z0-9][a-z0-9-]*$/;
const STRICT_VERSION = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;

// ZIP constants. Entries are fixed to one layout so that equal input gives equal bytes.
const LOCAL_SIGNATURE = 0x04034b50;
const CENTRAL_SIGNATURE = 0x02014b50;
const END_SIGNATURE = 0x06054b50;
const VERSION_NEEDED = 20;
const VERSION_MADE_BY = (3 << 8) | VERSION_NEEDED; // Unix host, so external attributes carry the mode
const FLAG_UTF8 = 0x0800;
const METHOD_DEFLATE = 8;
const DOS_TIME = 0; // 00:00:00
const DOS_DATE = 0x0021; // 1980-01-01

// Parses `<plugin-id> [--server <dir>]`. pnpm 12 may forward a literal `--`, which is skipped.
export function parsePackageArguments(args) {
  let pluginId;
  let serverDir;
  for (let index = 0; index < args.length; index += 1) {
    const arg = args[index];
    if (arg === '--') continue;
    if (arg === '--server') {
      if (serverDir !== undefined) throw new Error(`Usage: ${USAGE}`);
      serverDir = args[++index];
      if (!serverDir || serverDir.startsWith('--')) throw new Error(`Usage: ${USAGE}`);
    } else if (arg.startsWith('-')) {
      throw new Error(`Unknown option: ${arg}\nUsage: ${USAGE}`);
    } else if (pluginId === undefined) {
      pluginId = arg;
    } else {
      throw new Error(`Usage: ${USAGE}`);
    }
  }
  if (!pluginId) throw new Error(`Usage: ${USAGE}`);
  return { pluginId, serverDir };
}

// Builds `<outputDir>/<plugin>.zip` with its `.sha256` and `SHA256SUMS`. With `serverDir`, that directory must
// hold `server/` as the Docker build writes it, and the plugin must declare a network program.
export async function buildPackage({ plugin, serverDir, outputDir = resolve('artifacts', plugin.id), limits: override = {} }) {
  const limits = { ...PACKAGE_LIMITS, ...override };
  const source = await preparedSource(plugin);
  const manifest = await validateTree(source);
  const desktop = await desktopEntries(source);
  const manifestBytes = desktop.find((entry) => entry.name === DESKTOP_MANIFEST).data;
  if (!isDeepStrictEqual(JSON.parse(manifestBytes.toString('utf8')), manifest)) {
    throw new Error(`${DESKTOP_MANIFEST} changed while it was packaged`);
  }
  const entries = [...desktop];
  if (serverDir !== undefined) {
    if (manifestBytes.length > MAX_MANIFEST_BYTES) {
      throw new Error(`${DESKTOP_MANIFEST} is larger than ${MAX_MANIFEST_BYTES} bytes; the bridge cannot read it in a combined package`);
    }
    entries.push(...(await serverEntries(plugin, manifest, resolve(serverDir), limits)));
  }
  if (entries.length > limits.entries) throw new Error('Package exceeds entry limit');
  const names = entries.map((entry) => entry.name);
  if (serverDir !== undefined) assertPrintableAscii(names);
  assertPackageNames(names);
  const archive = join(outputDir, `${plugin.id}.zip`);
  await mkdir(outputDir, { recursive: true });
  await rm(archive, { force: true });
  const zip = writeZip(entries);
  assertPackedSize(zip.length, serverDir === undefined ? limits.desktopPackedBytes : limits.archiveBytes);
  const temporary = `${archive}.tmp`;
  await writeFile(temporary, zip);
  await rename(temporary, archive);
  const line = `${sha256(zip)}  ${plugin.id}.zip\n`;
  await writeFile(join(outputDir, `${plugin.id}.zip.sha256`), line);
  await writeFile(join(outputDir, 'SHA256SUMS'), line);
  return archive;
}

// Reads every desktop file once. The packager uses these bytes for the ZIP and for the manifest comparison.
async function desktopEntries(source) {
  const entries = [];
  for (const { name, abs } of await collectFiles(source)) {
    entries.push({ name, data: await readFile(abs), mode: MODE_FILE });
  }
  return entries;
}

// `serverDir` is already resolved; this function does not resolve it again.
async function serverEntries(plugin, desktop, serverDir, limits) {
  if (!plugin.network) throw new Error(`${plugin.id}: no network program, so --server is not allowed`);
  if (!NETWORK_ID.test(plugin.network.id)) throw new Error(`${plugin.id}: invalid network id`);
  const serverRoot = join(serverDir, 'server');
  const { files, programs } = await validateServerTree(serverRoot, { program: plugin.network.program, limits });
  const entries = [];
  for (const file of files) {
    const data = await readFile(file.abs);
    const isProgram = programs.some((program) => program.path === file.path);
    entries.push({ name: SERVER_PREFIX + file.path, data, mode: isProgram ? MODE_PROGRAM : MODE_FILE });
  }
  const hashed = programs.map((program) => {
    const entry = entries.find((item) => item.name === SERVER_PREFIX + program.path);
    return { platform: program.platform, path: program.path, sha256: sha256(entry.data) };
  });
  const manifest = networkManifest(desktop, plugin.network, hashed);
  entries.push({ name: MANIFEST_NAME, data: Buffer.from(`${JSON.stringify(manifest, null, 2)}\n`), mode: MODE_FILE });
  return entries;
}

// server/peppy-network.json, schema 1 (spec §4). Keys are emitted in a fixed order.
function networkManifest(desktop, network, programs) {
  if (!STRICT_VERSION.test(desktop.version)) throw new Error('server/peppy-network.json needs a strict X.Y.Z version');
  if (!PROGRAM_NAME.test(network.program)) throw new Error('Invalid network program');
  const sorted = [...programs].sort((a, b) => compareText(a.platform, b.platform));
  return {
    schema: 1,
    id: desktop.id,
    version: desktop.version,
    pluginApi: 1,
    network: network.id,
    programs: Object.fromEntries(sorted.map((program) => [program.platform, { path: program.path, sha256: program.sha256 }])),
  };
}

// Writes a ZIP with sorted names, no directory entries, fixed DOS time and date, Unix modes, no extra fields,
// UTF-8 names (flag 11) and deflated data. Equal input gives equal bytes.
function writeZip(entries) {
  const sorted = [...entries].sort((a, b) => compareText(a.name, b.name));
  for (let index = 1; index < sorted.length; index += 1) {
    if (sorted[index - 1].name === sorted[index].name) throw new Error('Package contains duplicate entries');
  }
  const parts = [];
  const central = [];
  let offset = 0;
  for (const entry of sorted) {
    const name = Buffer.from(entry.name, 'utf8');
    const packed = deflateRawSync(entry.data, { level: 9 });
    const crc = crc32(entry.data);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(LOCAL_SIGNATURE, 0);
    local.writeUInt16LE(VERSION_NEEDED, 4);
    local.writeUInt16LE(FLAG_UTF8, 6);
    local.writeUInt16LE(METHOD_DEFLATE, 8);
    local.writeUInt16LE(DOS_TIME, 10);
    local.writeUInt16LE(DOS_DATE, 12);
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(packed.length, 18);
    local.writeUInt32LE(entry.data.length, 22);
    local.writeUInt16LE(name.length, 26);
    local.writeUInt16LE(0, 28);
    parts.push(local, name, packed);

    const header = Buffer.alloc(46);
    header.writeUInt32LE(CENTRAL_SIGNATURE, 0);
    header.writeUInt16LE(VERSION_MADE_BY, 4);
    header.writeUInt16LE(VERSION_NEEDED, 6);
    header.writeUInt16LE(FLAG_UTF8, 8);
    header.writeUInt16LE(METHOD_DEFLATE, 10);
    header.writeUInt16LE(DOS_TIME, 12);
    header.writeUInt16LE(DOS_DATE, 14);
    header.writeUInt32LE(crc, 16);
    header.writeUInt32LE(packed.length, 20);
    header.writeUInt32LE(entry.data.length, 24);
    header.writeUInt16LE(name.length, 28);
    header.writeUInt16LE(0, 30);
    header.writeUInt16LE(0, 32);
    header.writeUInt16LE(0, 34);
    header.writeUInt16LE(0, 36);
    header.writeUInt32LE(((S_IFREG | entry.mode) << 16) >>> 0, 38);
    header.writeUInt32LE(offset, 42);
    central.push(header, name);
    offset += local.length + name.length + packed.length;
  }
  const centralSize = central.reduce((total, part) => total + part.length, 0);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(END_SIGNATURE, 0);
  end.writeUInt16LE(sorted.length, 8);
  end.writeUInt16LE(sorted.length, 10);
  end.writeUInt32LE(centralSize, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...parts, ...central, end]);
}

async function collectFiles(directory, prefix = '') {
  const files = [];
  for (const name of await readdir(directory)) {
    const path = join(directory, name);
    const relative = prefix ? `${prefix}/${name}` : name;
    if ((await lstat(path)).isDirectory()) {
      files.push(...(await collectFiles(path, relative)));
    } else {
      files.push({ name: relative, abs: path });
    }
  }
  return files;
}

function sha256(data) {
  return createHash('sha256').update(data).digest('hex');
}

function compareText(a, b) {
  return Buffer.compare(Buffer.from(a, 'utf8'), Buffer.from(b, 'utf8'));
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    const { pluginId, serverDir } = parsePackageArguments(process.argv.slice(2));
    const plugin = pluginById(pluginId);
    const archive = await buildPackage({ plugin, serverDir });
    console.log(`Created ${archive}`);
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
