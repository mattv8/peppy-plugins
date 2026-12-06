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
const MAX_PACKED_BYTES = 20 * MIB;
const MAX_ICON_BYTES = 256 * KIB;
const MAX_ORIGINS = 8;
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
const RESERVED_NAME = /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\..*)?$/i;
const INVALID_NAME = /[<>:"\\|?*\x00-\x1f]/;
const PNG_SIGNATURE = Buffer.from('89504e470d0a1a0a', 'hex');

export async function validateTree(root) {
  const files = new Map();
  const entries = [];
  let count = 0;
  let bytes = 0;
  async function visit(directory, prefix = '') {
    for (const name of await readdir(directory)) {
      const path = join(directory, name);
      const relative = prefix ? `${prefix}/${name}` : name;
      if (hasInvalidName(name)) throw new Error('Invalid package path');
      const info = await lstat(path);
      entries.push(relative);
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
  assertNoCollisions(entries);
  if (!files.has('peppy-plugin.json')) throw new Error('Missing manifest');
  const manifest = await readManifest(root);
  await validateManifest(root, manifest, files);
  for (const path of files.keys()) {
    if (path.startsWith('assets/')) await assertImage(join(root, path), 'Assets must be PNG, JPEG or WebP images');
  }
}

export function assertNoCollisions(paths) {
  const seen = new Set();
  for (const path of paths) {
    const key = path.normalize('NFC').toLowerCase();
    if (seen.has(key)) throw new Error('Package contains colliding paths');
    seen.add(key);
  }
}

export async function validatePackedSize(archive) {
  if ((await stat(archive)).size > MAX_PACKED_BYTES) throw new Error('Package exceeds packed size limit');
}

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

function hasInvalidName(name) {
  return RESERVED_NAME.test(name) || INVALID_NAME.test(name) || /[. ]$/.test(name);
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
