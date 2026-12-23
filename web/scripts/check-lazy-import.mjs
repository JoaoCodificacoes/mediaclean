// Fails unless mediabunny is imported only by dist/video.js, and only dynamically.
// A static import anywhere else would make photo-only callers download it.
import { readFileSync, readdirSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const dist = join(dirname(fileURLToPath(import.meta.url)), '..', 'dist');
const problems = [];
for (const name of readdirSync(dist).filter((f) => f.endsWith('.js'))) {
  const code = readFileSync(join(dist, name), 'utf8');
  const mentions = code.includes('mediabunny');
  if (name === 'video.js') {
    if (!/import\(['"]mediabunny['"]\)/.test(code)) problems.push('video.js lacks the dynamic import');
    if (/^import .*['"]mediabunny['"]/m.test(code)) problems.push('video.js has a static import');
  } else if (mentions) {
    problems.push(`${name} mentions mediabunny`);
  }
}
if (problems.length > 0) {
  console.error(problems.join('\n'));
  process.exit(1);
}
console.log('mediabunny is loaded only by a dynamic import in dist/video.js');
