// SPDX-License-Identifier: Apache-2.0
import { stat } from 'node:fs/promises';
import { resolve } from 'node:path';

// `network` names the server program a combined package carries (`--server`). Plugins without it reject `--server`.
export const plugins = [
  {
    id: 'whatsapp',
    name: 'Chats from WhatsApp',
    source: 'plugins/whatsapp/desktop',
    network: { id: 'whatsapp', program: 'peppy-network-whatsapp' },
  },
];

export function pluginById(id) {
  const plugin = plugins.find((entry) => entry.id === id);
  if (!plugin) throw new Error(`Unknown plugin: ${id}`);
  return plugin;
}

// pnpm 12 forwards a literal `--`, so take the first argument that is not `--`.
export function pluginFromArguments(usage, args = process.argv.slice(2)) {
  const id = args.find((arg) => arg !== '--');
  if (!id) throw new Error(`Usage: ${usage}`);
  return pluginById(id);
}

export async function preparedSource(plugin) {
  try {
    await stat(plugin.source);
  } catch (error) {
    if (error.code === 'ENOENT') throw new Error(`${plugin.id}: no package yet (${plugin.source} is not available)`);
    throw error;
  }
  return resolve(plugin.source);
}
