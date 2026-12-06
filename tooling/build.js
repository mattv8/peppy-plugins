// SPDX-License-Identifier: Apache-2.0
import { pluginFromArguments, preparedSource } from './plugins.js';
import { validateTree } from './validate.js';

try {
  const plugin = pluginFromArguments('pnpm run build <plugin-id>');
  await validateTree(await preparedSource(plugin));
  console.log(`${plugin.name}: source validated; package it with pnpm run package ${plugin.id}`);
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
