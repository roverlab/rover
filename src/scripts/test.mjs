import { spawnSync } from 'node:child_process';
import { dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { clean } from './clean.mjs';

// `node scripts/test.mjs [nsgo test flags...]` cleans stale plugin/test build
// files before and after the run, so each test leaves only the tests' own
// output (screenshots baseline) instead of piling up tsx bundles and run dirs.
const project = dirname(dirname(fileURLToPath(import.meta.url)));
await clean();
let status = 1;
try {
  const result = spawnSync('go', ['tool', 'nsgo', 'test', ...process.argv.slice(2)], { cwd: project, stdio: 'inherit' });
  if (result.error) throw result.error;
  status = result.status ?? 1;
} finally {
  await clean();
}
process.exitCode = status;
