import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FileRefused, prepareFile } from './index.js';
import { defaultOptions } from './options.js';
import { fitWithin } from './photo.js';
import { fileKind } from './sniff.js';
import { outputSize, videoBitrate } from './video.js';

const fixtures = join(dirname(fileURLToPath(import.meta.url)), '..', 'test-fixtures');
const fixture = (name: string): Blob => new Blob([readFileSync(join(fixtures, name))]);
const box = (brand: string): Blob => new Blob([`\0\0\0\x18ftyp${brand}`]);

afterEach(() => vi.unstubAllGlobals());

describe('fileKind reads the bytes, not the name', () => {
  it('tells apart GIF, video, photo and empty input', async () => {
    expect(await fileKind(new Blob(['GIF89a...']))).toBe('gif');
    expect(await fileKind(box('isom'))).toBe('video');
    expect(await fileKind(box('qt  '))).toBe('video');
    expect(await fileKind(new Blob([new Uint8Array([0x1a, 0x45, 0xdf, 0xa3])]))).toBe('video');
    expect(await fileKind(box('heic'))).toBe('photo');
    expect(await fileKind(new Blob([]))).toBe('photo');
  });
});

describe('GIF', () => {
  it('passes through unchanged, labelled with the bytes found', async () => {
    const gif = await prepareFile(new Blob(['GIF89a...'], { type: 'image/png' }));
    expect(gif.type).toBe('gif');
    expect(gif.body.type).toBe('image/gif');
    expect(gif.body.size).toBe(9);
  });

  it('accepts exactly the byte limit and refuses one byte more', async () => {
    const limit = defaultOptions.maxBytes;
    const exact = new Blob(['GIF89a', new Uint8Array(limit - 6)]);
    expect((await prepareFile(exact)).body.size).toBe(limit);
    await expect(prepareFile(new Blob([exact, 'x']))).rejects.toMatchObject({ code: 'too_large' });
  });
});

describe('video passthrough', () => {
  it('returns an H.264 and AAC MP4 with the same bytes', async () => {
    const source = fixture('h264-aac-2s.mp4');
    const result = await prepareFile(source);
    expect(result.type).toBe('clip');
    expect(result.body.type).toBe('video/mp4');
    expect(new Uint8Array(await result.body.arrayBuffer())).toEqual(
      new Uint8Array(await source.arrayBuffer()),
    );
  });

  it('passes through an MP4 with no audio track', async () => {
    const source = fixture('h264-21s-noaudio.mp4');
    await expect(prepareFile(source, { clipMaxDuration: 30 })).resolves.toMatchObject({ type: 'clip' });
  });
});

describe('video refusals', () => {
  it('refuses a clip longer than the duration limit before converting it', async () => {
    await expect(prepareFile(fixture('h264-21s-noaudio.mp4'))).rejects.toMatchObject({
      code: 'too_long',
    });
  });

  it('refuses bytes that are not a readable video', async () => {
    await expect(prepareFile(box('qt  '))).rejects.toMatchObject({ code: 'bad_clip' });
  });

  it('reports refusals as FileRefused, which callers branch on', async () => {
    const error = await prepareFile(fixture('h264-21s-noaudio.mp4')).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(FileRefused);
  });
});

describe('photo', () => {
  it('refuses a photo the browser cannot decode', async () => {
    vi.stubGlobal('createImageBitmap', () => Promise.reject(new Error('undecodable')));
    await expect(prepareFile(new Blob(['<html>']))).rejects.toMatchObject({ code: 'bad_photo' });
  });
});

describe('progress', () => {
  it('is not reported when nothing is converted', async () => {
    const onProgress = vi.fn();
    await prepareFile(new Blob(['GIF89a...']), { onProgress });
    await prepareFile(fixture('h264-aac-2s.mp4'), { onProgress });
    expect(onProgress).not.toHaveBeenCalled();
  });
});

describe('options and cancellation', () => {
  it('rejects an unusable option with a RangeError, not a refusal', async () => {
    await expect(prepareFile(new Blob(['x']), { maxBytes: 0 })).rejects.toBeInstanceOf(RangeError);
    await expect(prepareFile(new Blob(['x']), { photoQuality: 1.5 })).rejects.toBeInstanceOf(RangeError);
  });

  it('stops at once when the signal is already aborted', async () => {
    const controller = new AbortController();
    controller.abort(new DOMException('stop', 'AbortError'));
    const error = await prepareFile(fixture('h264-aac-2s.mp4'), { signal: controller.signal }).catch(
      (e: unknown) => e,
    );
    expect(error).toBeInstanceOf(DOMException);
    expect((error as DOMException).name).toBe('AbortError');
  });
});

describe('sizes and bitrates', () => {
  it('shrinks a photo to fit, never enlarging', () => {
    expect(fitWithin(4096, 1024, 2048)).toEqual({ width: 2048, height: 512 });
    expect(fitWithin(300, 200, 2048)).toEqual({ width: 300, height: 200 });
    expect(fitWithin(9000, 1, 2048)).toEqual({ width: 2048, height: 1 });
  });

  it('scales a landscape 1080p clip to 720p and a portrait one to 720 wide', () => {
    const limits = { ...defaultOptions };
    expect(outputSize(1920, 1080, limits)).toEqual({ width: 1280, height: 720 });
    expect(outputSize(1080, 1920, limits)).toEqual({ width: 720, height: 1280 });
  });

  it('never enlarges a small clip', () => {
    expect(outputSize(320, 240, { ...defaultOptions })).toEqual({ width: 320, height: 240 });
  });

  it('derives the video bitrate from the duration, keeping 10% headroom for the audio share', () => {
    // 5,000,000 bytes * 8 * 0.9 = 36,000,000 bits; 20 s of 128 kbps audio is 2,560,000 bits.
    expect(videoBitrate({ ...defaultOptions }, 20, true)).toBe(1_672_000);
  });

  it('caps the bitrate at a 720p rate for short clips', () => {
    expect(videoBitrate({ ...defaultOptions }, 1, false)).toBe(3_000_000);
  });
});
