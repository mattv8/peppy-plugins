// SPDX-License-Identifier: Apache-2.0
import { createHash } from 'node:crypto';
import { mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { spawnSync } from 'node:child_process';
import { resolve } from 'node:path';
import { pluginFromArguments, preparedSource } from './plugins.js';
import { validatePackedSize, validateTree } from './validate.js';

try {
  const plugin = pluginFromArguments('pnpm run package <plugin-id>');
  const source = await preparedSource(plugin);
  await validateTree(source);
  const output = resolve('artifacts', plugin.id);
  const archive = resolve(output, `${plugin.id}.zip`);
  await mkdir(output, { recursive: true });
  await rm(archive, { force: true });
  const result = spawnSync('zip', ['-q', '-r', '-X', archive, '.'], { cwd: source, encoding: 'utf8' });
  if (result.error || result.status !== 0) throw result.error ?? new Error(result.stderr);
  try {
    await validatePackedSize(archive);
  } catch (error) {
    await rm(archive, { force: true });
    throw error;
  }
  const hash = createHash('sha256').update(await readFile(archive)).digest('hex');
  await writeFile(resolve(output, 'SHA256SUMS'), `${hash}  ${plugin.id}.zip\n`);
  console.log(`Created ${archive}`);
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
