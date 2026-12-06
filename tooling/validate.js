// SPDX-License-Identifier: Apache-2.0
import { lstat, open, readFile, readdir, stat } from 'node:fs/promises';
import { isIP } from 'node:net';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { plugins } from './plugins.js';

const KIB = 1024;
const MIB = 1024 * KIB;
const MAX_FILES = 500;
const MAX_FILE_BYTES = 4 * MIB;
const MAX_UNPACKED_BYTES = 40 * MIB;
const MAX_ICON_BYTES = 256 * KIB;
const MAX_ORIGINS = 8;
// Peppy's bridge reads the desktop manifest with this cap when it binds a combined package (plugin/pkg/pkg.go).
export const MAX_MANIFEST_BYTES = 64 * KIB;
// Limits for the packager. A desktop-only ZIP keeps the 20 MiB publishing cap; a combined ZIP may reach the shared
// 128 MiB archive ceiling. `validateAvailable` checks only that shared ceiling.
export const PACKAGE_LIMITS = {
  desktopPackedBytes: 20 * MIB,
  archiveBytes: 128 * MIB,
  entries: 2000,
  serverFileBytes: 160 * MIB,
  serverUnpackedBytes: 256 * MIB,
};
const MAX_PATH_BYTES = 1024;
const MAX_COMPONENT_BYTES = 255;
const SERVER_ROOT = 'server';
const SERVER_FILES = new Set(['COPYING', 'LICENSE', 'SOURCE', 'THIRD_PARTY_NOTICES.md', 'whatsmeow-send-safety.patch']);
const SERVER_DIRS = new Set(['bin', 'licenses']);
const SERVER_PLATFORM = /^linux-(amd64|arm64)$/;
const GENERATED_MANIFEST = 'peppy-network.json';
const PROGRAM_NAME = /^[a-z0-9][a-z0-9-]*$/;
const PERMISSIONS = new Set(['conversations:list', 'messages:read:open', 'messages:read:all', 'contacts:read', 'media:read', 'storage']);
const ICONS = new Set([
  'puzzle', 'inbox', 'message-circle', 'file-text', 'languages', 'sparkles', 'bookmark', 'star', 'tag', 'calendar',
  'clock', 'search', 'list', 'bell', 'user', 'users', 'phone', 'link', 'image', 'notebook-pen',
]);
const CONTRIBUTION_RULES = {
  views: { max: 3, title: 32, icon: true },
  conversationTabs: { max: 3, title: 24, icon: false },
  messageActions: { max: 5, title: 40, icon: true },
  composerActions: { max: 5, title: 40, icon: true },
};
const PLUGIN_ID_LABEL = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
const CONTRIBUTION_ID = /^[a-z][a-z0-9-]{0,31}$/;
const SEMVER = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z.-]+)?$/;
const IMAGE_PATH = /\.(png|jpe?g|webp)$/i;
// Peppy's crates/plugin-package/src/paths.rs: control characters (C0 and C1, including U+007F), Windows-forbidden
// characters and backslashes are refused in any name.
const FORBIDDEN_CHARACTER = /[\\:<>"|?*\p{Cc}]/u;
const WINDOWS_RESERVED_STEM = /^(CON|PRN|AUX|NUL|(COM|LPT)[1-9])$/;
const PNG_SIGNATURE = Buffer.from('89504e470d0a1a0a', 'hex');

// Validates the desktop tree and returns the validated manifest object. The packager reuses that object.
export async function validateTree(root) {
  const files = new Map();
  let count = 0;
  let bytes = 0;
  async function visit(directory, prefix = '') {
    for (const name of await readdir(directory)) {
      const path = join(directory, name);
      const relative = prefix ? `${prefix}/${name}` : name;
      checkEntryName(relative);
      if (relative === SERVER_ROOT) throw new Error('server/ is reserved for the network program');
      const info = await lstat(path);
      if (info.isDirectory()) {
        await visit(path, relative);
        continue;
      }
      if (!info.isFile()) throw new Error('Package must contain regular files only');
      if (info.nlink > 1) throw new Error('Package must not contain hard links');
      if (++count > MAX_FILES) throw new Error('Package exceeds file count limit');
      if (info.size > MAX_FILE_BYTES) throw new Error('Package exceeds file size limit');
      bytes += info.size;
      if (bytes > MAX_UNPACKED_BYTES) throw new Error('Package exceeds unpacked size limit');
      files.set(relative, info.size);
    }
  }
  await visit(root);
  assertNoCollisions([...files.keys()]);
  if (!files.has('peppy-plugin.json')) throw new Error('Missing manifest');
  const manifest = await readManifest(root);
  await validateManifest(root, manifest, files);
  for (const path of files.keys()) {
    if (path.startsWith('assets/')) await assertImage(join(root, path), 'Assets must be PNG, JPEG or WebP images');
  }
  return manifest;
}

// Checks one full name from the ZIP root against both readers: Peppy's paths.rs for every name, and the
// size rules that apply to the whole path and to each component.
export function checkEntryName(name) {
  const reject = (reason) => new Error(`Invalid package path (${reason}): ${JSON.stringify(name)}`);
  if (name.length === 0 || Buffer.byteLength(name, 'utf8') > MAX_PATH_BYTES) throw reject('length');
  if (name.startsWith('/')) throw reject('absolute');
  if (FORBIDDEN_CHARACTER.test(name)) throw reject('forbidden character');
  if (name !== name.normalize('NFC')) throw reject('not NFC');
  for (const component of name.split('/')) {
    if (component === '' || component === '.' || component === '..') throw reject('path segment');
    if (Buffer.byteLength(component, 'utf8') > MAX_COMPONENT_BYTES) throw reject('component length');
    if (/[. ]$/.test(component)) throw reject('trailing dot or space');
    if (WINDOWS_RESERVED_STEM.test(component.split('.')[0].toUpperCase())) throw reject('Windows reserved name');
  }
}

// Refuses duplicates and case or NFC collisions, and a name that is also a folder of another name. Folders are
// compared as the readers compare them, so a file `Server` conflicts with the `server/` folder. Pass file names
// only: a folder is never packaged as an entry.
export function assertNoCollisions(paths) {
  const files = new Map();
  for (const path of paths) {
    const key = collisionKey(path);
    if (files.has(key)) throw new Error('Package contains colliding paths');
    files.set(key, path);
  }
  const folders = new Map();
  for (const path of paths) {
    const parts = path.split('/');
    for (let depth = 1; depth < parts.length; depth += 1) {
      const folder = parts.slice(0, depth).join('/');
      const key = collisionKey(folder);
      if (files.has(key)) throw new Error('Package contains colliding paths');
      if (folders.has(key) && folders.get(key) !== folder) throw new Error('Package contains colliding paths');
      folders.set(key, folder);
    }
  }
}

function collisionKey(path) {
  return path.normalize('NFC').toLowerCase();
}

// Combined packages accept only printable ASCII names (U+0020 to U+007E). Peppy's bridge compares names with Go's
// strings.ToLower, and JavaScript's full case mapping can disagree with it outside ASCII (for example `İ` and `i`).
// On ASCII the two agree, so the case-collision check below matches the bridge. Desktop-only packages are unchanged.
const PRINTABLE_ASCII = /^[\x20-\x7e]+$/;

export function assertPrintableAscii(names) {
  for (const name of names) {
    if (!PRINTABLE_ASCII.test(name)) {
      throw new Error(`Combined packages need printable ASCII names; ${JSON.stringify(name)} is not`);
    }
  }
}

// Checks every emitted name of an assembled package, and the whole set together.
export function assertPackageNames(names) {
  for (const name of names) checkEntryName(name);
  assertNoCollisions(names);
}

export function assertPackedSize(size, limit = PACKAGE_LIMITS.archiveBytes) {
  if (size > limit) throw new Error('Package exceeds packed size limit');
}

export async function validatePackedSize(archive, limit = PACKAGE_LIMITS.archiveBytes) {
  assertPackedSize((await stat(archive)).size, limit);
}

// Checks the optional server/ tree of a combined package: regular files and directories only, the fixed
// top-level layout, supported platforms, and exactly one program per platform. Returns its files and programs.
// `serverRoot` is the server/ directory itself.
export async function validateServerTree(serverRoot, { program, limits = PACKAGE_LIMITS } = {}) {
  if (!isString(program, 1, 64) || !PROGRAM_NAME.test(program)) throw new Error('Invalid network program');
  await assertServerTopLevel(serverRoot);
  const tree = { files: [], dirs: [], bytes: 0 };
  await walkServer(serverRoot, '', tree, limits);
  return { files: tree.files, programs: findPrograms(tree, program) };
}

async function assertServerTopLevel(root) {
  let names;
  try {
    names = new Set(await readdir(root));
  } catch (error) {
    if (error.code === 'ENOENT') throw new Error('Missing server/ directory');
    throw error;
  }
  if (names.has(GENERATED_MANIFEST)) throw new Error(`server/${GENERATED_MANIFEST} is generated by the packager`);
  for (const name of names) {
    if (!SERVER_FILES.has(name) && !SERVER_DIRS.has(name)) throw new Error(`Unexpected server/ entry: ${name}`);
  }
  for (const name of SERVER_FILES) {
    if (!names.has(name)) throw new Error(`server/ is missing ${name}`);
    if (!(await lstat(join(root, name))).isFile()) throw new Error(`server/${name} must be a regular file`);
  }
  if (!names.has('licenses')) throw new Error('server/ is missing licenses');
  for (const name of SERVER_DIRS) {
    if (names.has(name) && !(await lstat(join(root, name))).isDirectory()) throw new Error(`server/${name} must be a directory`);
  }
}

async function walkServer(directory, prefix, tree, limits) {
  for (const name of await readdir(directory)) {
    const path = join(directory, name);
    const relative = prefix ? `${prefix}/${name}` : name;
    checkEntryName(`${SERVER_ROOT}/${relative}`);
    const info = await lstat(path);
    if (info.isDirectory()) {
      tree.dirs.push(relative);
      await walkServer(path, relative, tree, limits);
      continue;
    }
    if (!info.isFile()) throw new Error('server/ must contain regular files and directories only');
    if (info.nlink > 1) throw new Error('Package must not contain hard links');
    if (info.size > limits.serverFileBytes) throw new Error('server/ file exceeds size limit');
    tree.bytes += info.size;
    if (tree.bytes > limits.serverUnpackedBytes) throw new Error('server/ exceeds unpacked size limit');
    tree.files.push({ path: relative, abs: path, size: info.size });
  }
}

function findPrograms({ files, dirs }, program) {
  for (const dir of dirs) {
    const parts = dir.split('/');
    if (parts[0] === 'bin' && parts.length > 1 && (parts.length !== 2 || !SERVER_PLATFORM.test(parts[1]))) {
      throw new Error(`Unsupported server platform: ${dir}`);
    }
  }
  const programs = [];
  for (const file of files) {
    if (!file.path.startsWith('bin/')) continue;
    const parts = file.path.split('/');
    if (parts.length !== 3 || !SERVER_PLATFORM.test(parts[1])) throw new Error(`Unexpected server entry: ${file.path}`);
    if (parts[2] !== program) throw new Error(`Unexpected server program: ${file.path}`);
    programs.push({ platform: `linux/${parts[1].slice('linux-'.length)}`, path: file.path, abs: file.abs, size: file.size });
  }
  if (programs.length === 0) throw new Error(`server/ has no program ${program}`);
  for (const dir of dirs.filter((entry) => entry.startsWith('bin/'))) {
    if (!programs.some((entry) => entry.path === `${dir}/${program}`)) throw new Error(`server/${dir} has no ${program}`);
  }
  return programs;
}

// Checks each registered plugin's desktop source and any existing artifact. The artifact check is only the shared
// 128 MiB archive ceiling: a desktop-only ZIP's 20 MiB publishing cap is enforced by `pnpm run package`.
export async function validateAvailable() {
  for (const plugin of plugins) {
    try {
      await stat(plugin.source);
    } catch (error) {
      if (error.code === 'ENOENT') {
        console.log(`${plugin.id}: desktop package not yet available`);
        continue;
      }
      throw error;
    }
    await validateTree(plugin.source);
    try {
      await validatePackedSize(resolve('artifacts', plugin.id, `${plugin.id}.zip`));
    } catch (error) {
      if (error.code !== 'ENOENT') throw error;
    }
    console.log(`${plugin.id}: validated source`);
  }
}

async function readManifest(root) {
  try {
    return JSON.parse(await readFile(join(root, 'peppy-plugin.json'), 'utf8'));
  } catch (error) {
    if (error instanceof SyntaxError) throw new Error('Invalid manifest');
    throw error;
  }
}

async function validateManifest(root, manifest, files) {
  if (!isRecord(manifest)) throw new Error('Invalid manifest');
  if (!isPluginId(manifest.id)) throw new Error('Invalid plugin id');
  if (!isString(manifest.name, 1, 48)) throw new Error('Invalid name');
  if (!isString(manifest.version, 1, 64) || !SEMVER.test(manifest.version)) throw new Error('Invalid version');
  if (manifest.apiVersion !== 1) throw new Error('Invalid apiVersion');
  if (manifest.description !== undefined && !isString(manifest.description, 0, 280)) throw new Error('Invalid description');
  if (manifest.author !== undefined && !isString(manifest.author, 0, 80)) throw new Error('Invalid author');
  if (manifest.homepage !== undefined && !isHttpsUrl(manifest.homepage, 200)) throw new Error('Invalid homepage');
  if (!isSafeRelativePath(manifest.main) || !manifest.main.endsWith('.js') || !files.has(manifest.main)) throw new Error('Invalid main');
  if (!isSafeRelativePath(manifest.icon) || !IMAGE_PATH.test(manifest.icon) || !files.has(manifest.icon)) throw new Error('Invalid icon');
  if (files.get(manifest.icon) > MAX_ICON_BYTES) throw new Error('Icon exceeds size limit');
  await assertImage(join(root, manifest.icon), 'Invalid icon');
  validatePermissions(manifest.permissions);
  validateOrigins(manifest.origins);
  validateContributes(manifest.contributes);
}

function validatePermissions(list) {
  if (!Array.isArray(list) || new Set(list).size !== list.length || list.some((item) => !PERMISSIONS.has(item))) {
    throw new Error('Invalid permissions');
  }
}

function validateOrigins(list) {
  if (!Array.isArray(list) || list.length > MAX_ORIGINS || list.some((origin) => !isAllowedOrigin(origin))) {
    throw new Error('Invalid origins');
  }
}

function validateContributes(contributes) {
  if (!isRecord(contributes)) throw new Error('Invalid contributions');
  let total = 0;
  for (const [kind, rule] of Object.entries(CONTRIBUTION_RULES)) {
    const items = contributes[kind];
    if (items === undefined) continue;
    if (!Array.isArray(items) || items.length > rule.max) throw new Error('Invalid contributions');
    const ids = new Set();
    for (const item of items) {
      if (!isRecord(item) || !isContributionId(item.id) || ids.has(item.id) || !isString(item.title, 1, rule.title)) {
        throw new Error('Invalid contributions');
      }
      if (item.icon !== undefined && (!rule.icon || !ICONS.has(item.icon))) throw new Error('Invalid contributions');
      if (item.networks !== undefined && (kind !== 'conversationTabs' || !isNetworkList(item.networks))) throw new Error('Invalid contributions');
      ids.add(item.id);
    }
    total += items.length;
  }
  if (contributes.settings !== undefined) {
    if (!isRecord(contributes.settings) || !isString(contributes.settings.title, 1, 48)) throw new Error('Invalid contributions');
    total += 1;
  }
  if (total === 0) throw new Error('Manifest must contribute at least one surface');
}

async function assertImage(path, message) {
  const handle = await open(path, 'r');
  try {
    const probe = Buffer.alloc(12);
    const { bytesRead } = await handle.read(probe, 0, probe.length, 0);
    if (!isImageHeader(probe.subarray(0, bytesRead))) throw new Error(message);
  } finally {
    await handle.close();
  }
}

function isImageHeader(head) {
  const png = head.length >= 8 && head.subarray(0, 8).equals(PNG_SIGNATURE);
  const jpeg = head.length >= 3 && head[0] === 0xff && head[1] === 0xd8 && head[2] === 0xff;
  const webp = head.length >= 12 && head.subarray(0, 4).toString('latin1') === 'RIFF' && head.subarray(8, 12).toString('latin1') === 'WEBP';
  return png || jpeg || webp;
}

function isAllowedOrigin(value) {
  if (!isString(value, 1, 200)) return false;
  let url;
  try {
    url = new URL(value);
  } catch {
    return false;
  }
  const host = url.hostname.replace(/^\[(.*)\]$/, '$1');
  return url.protocol === 'https:' && url.origin === value && !url.username && !url.password && !isIP(host);
}

function isHttpsUrl(value, max) {
  if (!isString(value, 1, max)) return false;
  try {
    return new URL(value).protocol === 'https:';
  } catch {
    return false;
  }
}

function isPluginId(value) {
  if (!isString(value, 3, 100)) return false;
  const labels = value.split('.');
  return labels.length >= 2 && labels.every((label) => PLUGIN_ID_LABEL.test(label));
}

function isContributionId(value) {
  return isString(value, 1, 32) && CONTRIBUTION_ID.test(value);
}

function isNetworkList(value) {
  return Array.isArray(value) && value.length >= 1 && value.length <= 8 && value.every(isContributionId) && new Set(value).size === value.length;
}

function isSafeRelativePath(value) {
  return isString(value, 1, 255) && !value.startsWith('/') && !value.includes('\\') && value.split('/').every((part) => part && part !== '.' && part !== '..');
}

function isString(value, min, max) {
  return typeof value === 'string' && value.length >= min && value.length <= max;
}

function isRecord(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) await validateAvailable();
