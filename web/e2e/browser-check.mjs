// Runs prepareFile in a real Chromium on real files and checks each outcome.
// Needs: a built dist/ (npm run build), mediabunny installed, and Playwright. Playwright
// is not a dependency of this package: point PLAYWRIGHT_MODULE at its index.js, or
// install it. Chromium must be able to run WebCodecs (H.264 encode for conversions).
// CHROME_PATH, when set, is the Chromium binary to launch (for example a preinstalled one).
// Usage: node e2e/browser-check.mjs <outDir>
// Output is probed in Node with mediabunny, so the checks read the bytes the browser made.
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { mkdirSync, readFileSync, writeFileSync, existsSync, statSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { dirname, join, extname } from 'node:path';
import { fileURLToPath } from 'node:url';
import * as mb from 'mediabunny';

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

// Clips generated here, so no sample media is committed. Each is made once per outDir.
const generate = (name, args) => {
  const file = join(outDir, name);
  if (!existsSync(file)) execFileSync('ffmpeg', ['-v', 'error', '-y', ...args, file]);
  return name;
};
// Noise keeps the encoder at its bitrate, so the file is over 5 MB and has to be converted.
const big = generate('big-1080p-10s.mov', ['-f', 'lavfi', '-i', 'testsrc=size=1920x1080:rate=30,noise=alls=40:allf=t', '-f', 'lavfi', '-i', 'sine=frequency=300:sample_rate=48000',
  '-t', '10', '-c:v', 'libx264', '-pix_fmt', 'yuv420p', '-b:v', '12M', '-c:a', 'aac', '-b:a', '192k', '-shortest', '-f', 'mov']);
// 25 s: longer than the 20 s limit, so it is refused by default and trimmed with clipOverlong 'trim'.
const long = generate('long-25s.mp4', ['-f', 'lavfi', '-i', 'testsrc=size=320x240:rate=25', '-f', 'lavfi', '-i', 'sine=frequency=440:sample_rate=48000',
  '-t', '25', '-c:v', 'libx264', '-pix_fmt', 'yuv420p', '-b:v', '200k', '-c:a', 'aac', '-b:a', '96k', '-shortest', '-movflags', '+faststart', '-f', 'mp4']);
// MPEG-4 Part 2 picture with AAC sound: a browser that cannot decode the picture must still refuse it.
const mpeg4 = generate('mpeg4-aac-2s.mp4', ['-f', 'lavfi', '-i', 'testsrc=size=320x240:rate=25', '-f', 'lavfi', '-i', 'sine=frequency=440:sample_rate=48000',
  '-t', '2', '-c:v', 'mpeg4', '-q:v', '5', '-c:a', 'aac', '-b:a', '96k', '-shortest', '-f', 'mp4']);

// Probes bytes in Node with mediabunny: what tracks, codecs, lengths, rotation and packets the file has.
async function probe(bytes) {
  const input = new mb.Input({ formats: mb.ALL_FORMATS, source: new mb.BufferSource(bytes) });
  try {
    const video = await input.getPrimaryVideoTrack();
    const audio = await input.getPrimaryAudioTrack();
    const out = {
      mp4: (await input.getFormat()) === mb.MP4,
      tracks: (await input.getTracks()).length,
      video: null,
      audio: null,
    };
    if (video) out.video = { codec: await video.getCodec(), seconds: await video.computeDuration(), matrix: await video.getTransformationMatrix(), width: video.displayWidth, height: video.displayHeight };
    if (audio) out.audio = { codec: await audio.getCodec(), seconds: await audio.computeDuration() };
    return out;
  } finally {
    input.dispose();
  }
}
async function packetsOf(bytes, kind) {
  const input = new mb.Input({ formats: mb.ALL_FORMATS, source: new mb.BufferSource(bytes) });
  try {
    const track = kind === 'video' ? await input.getPrimaryVideoTrack() : await input.getPrimaryAudioTrack();
    if (!track) return null;
    const packets = [];
    for await (const packet of new mb.EncodedPacketSink(track).packets()) packets.push(Buffer.from(packet.data).toString('base64'));
    return packets;
  } finally {
    input.dispose();
  }
}
const fixtureBytes = (name) => readFileSync(existsSync(join(root, 'test-fixtures', name)) ? join(root, 'test-fixtures', name) : join(outDir, name));

const browser = await chromium.launch({
  executablePath: process.env.CHROME_PATH || undefined,
  args: ['--no-sandbox', '--autoplay-policy=no-user-gesture-required'],
});
const page = await browser.newPage();
await page.goto(`${base}/`);
await page.addScriptTag({ type: 'module', content: `import * as lib from '/dist/index.js'; import * as mbPage from 'mediabunny'; window.lib = lib; window.mbPage = mbPage;` });
await page.waitForFunction(() => window.lib !== undefined);
const browserCan = await page.evaluate(async () => ({
  encodeH264: await window.mbPage.canEncodeVideo('avc'),
  encodeAac: await window.mbPage.canEncodeAudio('aac'),
  decodeMpeg4: await window.mbPage.canDecodeVideo('mpeg4'),
}));

// abortAt: null, 'progress' (abort in the first try) or 'retry' (abort once a second try has started).
const run = (name, options, abortAt = null) => page.evaluate(async ({ name, options, abortAt, base }) => {
  const bytes = await (await fetch(`${base}/fixtures/${name}`)).blob();
  const file = new File([bytes], name);
  const controller = new AbortController();
  const progress = [];
  let restarts = 0;
  let last = -1;
  const opts = { ...options, signal: controller.signal, onProgress: (p) => {
    // A value lower than the last one means a retry started over.
    if (p < last) restarts++;
    last = p;
    progress.push(p);
    if (abortAt === 'progress' && p > 0.2) controller.abort();
    if (abortAt === 'retry' && restarts >= 1 && p > 0.2) controller.abort();
  } };
  const stats = () => ({ progressCalls: progress.length, restarts, progressMin: Math.min(...progress), progressMax: Math.max(...progress) });
  try {
    const out = await window.lib.prepareFile(file, opts);
    const buf = new Uint8Array(await out.body.arrayBuffer());
    let binary = ''; for (let i = 0; i < buf.length; i += 0x8000) binary += String.fromCharCode(...buf.subarray(i, i + 0x8000));
    return { ok: true, type: out.type, mime: out.body.type, size: out.body.size, base64: btoa(binary), ...stats() };
  } catch (e) {
    return { ok: false, name: e?.name, code: e?.code, message: String(e?.message ?? e), ...stats() };
  }
}, { name, options, abortAt, base });

const results = {};
const checks = [];
const check = (label, ok, detail) => checks.push({ label, ok, detail });
const bytesOfResult = (result) => Buffer.from(result.base64, 'base64');
const progressInRange = (result) => result.progressCalls === 0 || (result.progressMin >= 0 && result.progressMax <= 1);

console.log(`browser: H.264 encode ${browserCan.encodeH264}, AAC encode ${browserCan.encodeAac}, MPEG-4 decode ${browserCan.decodeMpeg4}`);

// Privacy and rewrite: an MP4 that fits is rewritten with its packets unchanged.
results.passthrough = await run('h264-aac-2s.mp4', {});
const sourcePassthrough = fixtureBytes('h264-aac-2s.mp4');
const passthroughOut = results.passthrough.ok ? bytesOfResult(results.passthrough) : null;
const passthroughPackets = passthroughOut && (await packetsOf(passthroughOut, 'video')).join() === (await packetsOf(sourcePassthrough, 'video')).join()
  && (await packetsOf(passthroughOut, 'audio')).join() === (await packetsOf(sourcePassthrough, 'audio')).join();
if (passthroughOut) writeFileSync(join(outDir, 'rewritten.mp4'), passthroughOut);
check('H.264+AAC MP4 is rewritten, not returned as the original bytes, with packets unchanged',
  results.passthrough.ok && results.passthrough.type === 'clip' && !passthroughOut.equals(sourcePassthrough) && passthroughPackets,
  { size: results.passthrough.size });

// Metadata: the title, comment and GPS position are gone; the packets are the same.
results.metadata = await run('gps-title-aac-2s.mp4', {});
const metadataSource = fixtureBytes('gps-title-aac-2s.mp4');
const metadataOut = results.metadata.ok ? bytesOfResult(results.metadata) : Buffer.alloc(0);
if (results.metadata.ok) writeFileSync(join(outDir, 'rewritten-metadata.mp4'), metadataOut);
const metadataText = metadataOut.toString('latin1');
const metadataPackets = results.metadata.ok && (await packetsOf(metadataOut, 'video')).join() === (await packetsOf(metadataSource, 'video')).join()
  && (await packetsOf(metadataOut, 'audio')).join() === (await packetsOf(metadataSource, 'audio')).join();
check('title, comment and GPS are absent from the output; video and audio packets are identical',
  results.metadata.ok && !metadataText.includes('CanaryTitle7f3a') && !metadataText.includes('CanaryComment9d1e') && !metadataText.includes('51.5007') && metadataPackets,
  { size: results.metadata.size });

// Rotation: a sideways phone clip keeps its rotation matrix.
results.rotated = await run('rotated-aac-2s.mp4', {});
if (results.rotated.ok) {
  writeFileSync(join(outDir, 'rewritten-rotated.mp4'), bytesOfResult(results.rotated));
  const sourceProbe = await probe(fixtureBytes('rotated-aac-2s.mp4'));
  const outProbe = await probe(bytesOfResult(results.rotated));
  check('a rotated clip keeps its rotation matrix and display size', JSON.stringify(outProbe.video.matrix) === JSON.stringify(sourceProbe.video.matrix) && outProbe.video.width === sourceProbe.video.width && outProbe.video.height === sourceProbe.video.height, { source: sourceProbe.video, output: outProbe.video });
} else {
  check('a rotated clip keeps its rotation matrix and display size', false, results.rotated);
}

results.tooLong = await run('h264-21s-noaudio.mp4', {});
check('21 s clip refused as too_long before conversion', !results.tooLong.ok && results.tooLong.code === 'too_long', results.tooLong);

// Long videos: refused by default, and with 'trim' the first 20 s are kept on every track.
results.longRefused = await run(long, {});
check('25 s clip refused as too_long with the default clipOverlong', !results.longRefused.ok && results.longRefused.code === 'too_long', results.longRefused);
results.longTrim = await run(long, { clipOverlong: 'trim' });
if (results.longTrim.ok) {
  writeFileSync(join(outDir, 'converted-long-trim.mp4'), bytesOfResult(results.longTrim));
  const trimmed = await probe(bytesOfResult(results.longTrim));
  const sourceLong = await probe(fixtureBytes(long));
  const everyTrackWithinLimit = [trimmed.video.seconds, trimmed.audio?.seconds ?? 0].every((s) => s <= 20.5);
  check('25 s clip with clipOverlong trim keeps the first 20 s on every track, within 20.5 s',
    results.longTrim.mime === 'video/mp4' && everyTrackWithinLimit && trimmed.video.seconds >= 19.5 && trimmed.video.codec === 'avc' && trimmed.tracks === sourceLong.tracks,
    { video: trimmed.video, audio: trimmed.audio, size: results.longTrim.size });
} else {
  check('25 s clip with clipOverlong trim keeps the first 20 s on every track, within 20.5 s', false, results.longTrim);
}

// Sound: MP3 that this browser cannot re-encode is refused by default, and dropped when asked.
results.movMp3 = await run('h264-mp3-2s.mov', {});
check('MP3 audio that cannot be re-encoded is refused as bad_clip by default', !results.movMp3.ok && results.movMp3.code === 'bad_clip', results.movMp3);
results.movMp3Drop = await run('h264-mp3-2s.mov', { clipAudioFallback: 'drop' });
if (results.movMp3Drop.ok) {
  writeFileSync(join(outDir, 'converted-mp3-dropped.mp4'), bytesOfResult(results.movMp3Drop));
  const dropped = await probe(bytesOfResult(results.movMp3Drop));
  const soundKept = dropped.audio !== null;
  check(`MP3 sound with clipAudioFallback drop: ${browserCan.encodeAac ? 'sound kept (this browser can encode AAC)' : 'sound removed, video kept'}`,
    dropped.video?.codec === 'avc' && soundKept === browserCan.encodeAac, { video: dropped.video, audio: dropped.audio });
} else {
  check('MP3 sound with clipAudioFallback drop produces a clip', false, results.movMp3Drop);
}

// A lost picture is refused even when the sound may be dropped.
results.lostVideoDrop = await run(mpeg4, { clipAudioFallback: 'drop' });
check('a picture the browser cannot decode is refused as bad_clip, even with clipAudioFallback drop',
  browserCan.decodeMpeg4 || (!results.lostVideoDrop.ok && results.lostVideoDrop.code === 'bad_clip'), results.lostVideoDrop);

// Size: the 1080p clip at 50 kB cannot fit even at the lowest bitrate, so all three tries run.
results.retriesExhausted = await run(big, { maxBytes: 50_000 });
check('a conversion that stays over maxBytes is retried twice and refused too_large after the last try',
  !results.retriesExhausted.ok && results.retriesExhausted.code === 'too_large' && results.retriesExhausted.restarts === 2, results.retriesExhausted);

results.big = await run(big, {});
const bigProbe = results.big.ok ? await probe(bytesOfResult(results.big)) : null;
check('a 1080p clip over 5 MB is converted to 1280x720 and fits 5 MB', fixtureBytes(big).length > 5_000_000 && results.big.size <= 5_000_000 && bigProbe?.video.width === 1280 && bigProbe.video.height === 720, { ...results.big, base64: undefined });
if (results.big.ok) writeFileSync(join(outDir, 'converted-big.mp4'), bytesOfResult(results.big));

results.mov720 = await run('h264-aac-720p-3s.mov', {});
const movSource = fixtureBytes('h264-aac-720p-3s.mov');
const movOut = results.mov720.ok ? bytesOfResult(results.mov720) : null;
const movCopied = movOut !== null && (await probe(movOut)).mp4
  && (await packetsOf(movOut, 'video')).join() === (await packetsOf(movSource, 'video')).join()
  && (await packetsOf(movOut, 'audio')).join() === (await packetsOf(movSource, 'audio')).join();
check('QuickTime H.264+AAC is rewritten as MP4 with packets unchanged', movCopied && results.mov720.type === 'clip' && results.mov720.mime === 'video/mp4', { ...results.mov720, base64: undefined });
if (results.mov720.ok) writeFileSync(join(outDir, 'converted-720p.mp4'), bytesOfResult(results.mov720));

results.tooLarge = await run('h264-aac-720p-3s.mov', { maxBytes: 20_000 });
check('conversion still over maxBytes is refused as too_large', !results.tooLarge.ok ? results.tooLarge.code === 'too_large' : results.tooLarge.size <= 20_000, { ...results.tooLarge, base64: undefined });

results.aborted = await run(big, {}, 'progress');
check('abort during the first try rejects with AbortError and stops', !results.aborted.ok && results.aborted.name === 'AbortError' && results.aborted.restarts === 0, results.aborted);

results.abortedRetry = await run(big, { maxBytes: 50_000 }, 'retry');
check('abort during a later try rejects with AbortError and starts no further try', !results.abortedRetry.ok && results.abortedRetry.name === 'AbortError' && results.abortedRetry.restarts === 1, results.abortedRetry);

check('progress stays within 0 to 1 in every run', Object.values(results).every(progressInRange), Object.fromEntries(Object.entries(results).map(([k, v]) => [k, [v.progressMin, v.progressMax]])));

await browser.close();
server.close();
for (const c of checks) console.log(`${c.ok ? 'PASS' : 'FAIL'}  ${c.label}`);
console.log(JSON.stringify(Object.fromEntries(Object.entries(results).map(([k, v]) => [k, { ...v, base64: undefined }])), null, 1));
if (checks.some((c) => !c.ok)) process.exit(1);
