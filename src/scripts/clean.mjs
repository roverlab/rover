import { readdir, rm, stat } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const project = dirname(dirname(fileURLToPath(import.meta.url)));
const nsgo = join(project, '.nsgo');

const exists = (path) => stat(path).then(() => true, () => false);
const isGeneratedFile = (name) =>
  /^tsx-[0-9a-f]+_(bundle|test_test)\.go$/.test(name) ||
  /^overlay-[0-9a-f]+\.json$/.test(name) ||
  /^winres-[0-9a-f]+\.go$/.test(name);

// Removes throwaway files nsgo and its plugins write on every run, while
// keeping the type-check cache (.nsgo/types, nsgo-types.exe, tsconfig.json)
// and the screenshot baselines under .nsgo/test/screenshots.
export async function clean() {
  let removed = 0;
  if (!(await exists(nsgo))) return removed;

  for (const entry of await readdir(nsgo, { withFileTypes: true })) {
    if (entry.isFile() && isGeneratedFile(entry.name)) {
      await rm(join(nsgo, entry.name), { force: true });
      removed++;
    }
  }

  const winres = join(nsgo, '_winres');
  if (await exists(winres)) {
    for (const child of await readdir(winres)) {
      await rm(join(winres, child), { recursive: true, force: true });
      removed++;
    }
  }

  const testDir = join(nsgo, 'test');
  if (await exists(testDir)) {
    for (const target of await readdir(testDir, { withFileTypes: true })) {
      if (!target.isDirectory() || target.name === 'screenshots') continue;
      const targetDir = join(testDir, target.name);
      for (const entry of await readdir(targetDir)) {
        if (!entry.startsWith('run-')) continue;
        await rm(join(targetDir, entry), { recursive: true, force: true });
        removed++;
      }
    }
  }
  return removed;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const removed = await clean();
  console.log(`cleaned ${removed} nsgo artifacts`);
}
