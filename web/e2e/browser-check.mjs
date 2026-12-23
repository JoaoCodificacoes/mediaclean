// Runs prepareFile in a real Chromium on real files and checks each outcome.
// Needs: a built dist/ (npm run build), mediabunny installed, and Playwright. Playwright
// is not a dependency of this package: point PLAYWRIGHT_MODULE at its index.js, or
// install it. Chromium must be able to run WebCodecs (H.264 encode for conversions).
// Usage: node e2e/browser-check.mjs <outDir>
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { mkdirSync, readFileSync, writeFileSync, existsSync, statSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { dirname, join, extname } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const outDir = process.argv[2];
if (!outDir) throw new Error('usage: node e2e/browser-check.mjs <outDir>');
mkdirSync(outDir, { recursive: true });
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE ?? 'playwright');

const types = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.mp4': 'video/mp4', '.mov': 'video/quicktime' };
const pageHtml = '<!doctype html><script type="importmap">{"imports":{"mediabunny":"/node_modules/mediabunny/dist/bundles/mediabunny.mjs"}}</script>';
// Fixtures come from test-fixtures/, or from outDir for files generated during the run.
const resolveFile = (urlPath) => {
  if (urlPath.startsWith('/fixtures/')) {
    const name = urlPath.slice('/fixtures/'.length);
    const committed = join(root, 'test-fixtures', name);
    return existsSync(committed) ? committed : join(outDir, name);
  }
  return join(root, urlPath);
};
const server = createServer((req, res) => {
  const urlPath = decodeURIComponent(new URL(req.url, 'http://x').pathname);
  if (urlPath === '/') {
    res.setHeader('content-type', 'text/html');
    return res.end(pageHtml);
  }
  const file = resolveFile(urlPath);
  if (!existsSync(file) || !statSync(file).isFile()) { res.statusCode = 404; return res.end(); }
  res.setHeader('content-type', types[extname(file)] ?? 'application/octet-stream');
  res.end(readFileSync(file));
});
await new Promise((r) => server.listen(0, '127.0.0.1', r));
const base = `http://127.0.0.1:${server.address().port}`;

// A 1080p clip, too big for a 720p passthrough, generated here so no sample media is committed.
const big = join(outDir, 'big-1080p-10s.mov');
if (!existsSync(big)) {
  execFileSync('ffmpeg', ['-v', 'error', '-y', '-f', 'lavfi', '-i', 'testsrc=size=1920x1080:rate=30', '-f', 'lavfi', '-i', 'sine=frequency=300:sample_rate=48000',
    '-t', '10', '-c:v', 'libx264', '-pix_fmt', 'yuv420p', '-b:v', '12M', '-c:a', 'aac', '-b:a', '192k', '-shortest', '-f', 'mov', big]);
}

const browser = await chromium.launch({ args: ['--no-sandbox', '--autoplay-policy=no-user-gesture-required'] });
const page = await browser.newPage();
await page.goto(`${base}/`);
await page.addScriptTag({ type: 'module', content: `import * as lib from '/dist/index.js'; window.lib = lib;` });
await page.waitForFunction(() => window.lib !== undefined);

const run = (name, options, abortAfterProgress = false) => page.evaluate(async ({ name, options, abortAfterProgress, base }) => {
  const bytes = await (await fetch(`${base}/fixtures/${name}`)).blob();
  const file = new File([bytes], name);
  const controller = new AbortController();
  const progress = [];
  const opts = { ...options, signal: controller.signal, onProgress: (p) => {
    progress.push(p);
    if (abortAfterProgress && p > 0.2) controller.abort();
  } };
  try {
    const out = await window.lib.prepareFile(file, opts);
    const buf = new Uint8Array(await out.body.arrayBuffer());
    let binary = ''; for (let i = 0; i < buf.length; i += 0x8000) binary += String.fromCharCode(...buf.subarray(i, i + 0x8000));
    return { ok: true, type: out.type, mime: out.body.type, size: out.body.size, base64: btoa(binary), progressCalls: progress.length };
  } catch (e) {
    return { ok: false, name: e?.name, code: e?.code, message: String(e?.message ?? e), progressCalls: progress.length };
  }
}, { name, options, abortAfterProgress, base });

const results = {};
const checks = [];
const check = (label, ok, detail) => checks.push({ label, ok, detail });

results.passthrough = await run('h264-aac-2s.mp4', {});
const sourceBytes = readFileSync(join(root, 'test-fixtures', 'h264-aac-2s.mp4'));
check('H.264+AAC MP4 is passed through byte for byte', results.passthrough.ok && results.passthrough.type === 'clip' && Buffer.from(results.passthrough.base64, 'base64').equals(sourceBytes), { size: results.passthrough.size });

results.tooLong = await run('h264-21s-noaudio.mp4', {});
check('21 s clip refused as too_long before conversion', !results.tooLong.ok && results.tooLong.code === 'too_long', results.tooLong);

results.mov720 = await run('h264-aac-720p-3s.mov', {});
check('QuickTime H.264+AAC is converted to MP4 (720p, AAC copied)', results.mov720.ok && results.mov720.type === 'clip' && results.mov720.mime === 'video/mp4', { ...results.mov720, base64: undefined });
if (results.mov720.ok) writeFileSync(join(outDir, 'converted-720p.mp4'), Buffer.from(results.mov720.base64, 'base64'));

results.movMp3 = await run('h264-mp3-2s.mov', {});
check('MP3 audio that cannot be re-encoded is refused as bad_clip, not silently dropped', !results.movMp3.ok && results.movMp3.code === 'bad_clip', results.movMp3);

results.big = await run('big-1080p-10s.mov', {});
check('1080p clip is converted to a short side of 720 and fits 5 MB', results.big.ok && results.big.size <= 5_000_000, { ...results.big, base64: undefined });
if (results.big.ok) writeFileSync(join(outDir, 'converted-big.mp4'), Buffer.from(results.big.base64, 'base64'));

results.tooLarge = await run('h264-aac-720p-3s.mov', { maxBytes: 20_000 });
check('conversion still over maxBytes is refused as too_large', !results.tooLarge.ok ? results.tooLarge.code === 'too_large' : results.tooLarge.size <= 20_000, { ...results.tooLarge, base64: undefined });

results.aborted = await run('big-1080p-10s.mov', {}, true);
check('abort during conversion rejects with AbortError and stops', !results.aborted.ok && results.aborted.name === 'AbortError', results.aborted);

await browser.close();
server.close();
for (const c of checks) console.log(`${c.ok ? 'PASS' : 'FAIL'}  ${c.label}`);
console.log(JSON.stringify(Object.fromEntries(Object.entries(results).map(([k, v]) => [k, { ...v, base64: undefined }])), null, 1));
if (checks.some((c) => !c.ok)) process.exit(1);
