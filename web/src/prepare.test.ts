import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import * as mb from 'mediabunny';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FileRefused, prepareFile } from './index.js';
import { defaultOptions } from './options.js';
import { fitWithin } from './photo.js';
import { fileKind } from './sniff.js';
import { clipBudgets, firstFitting, outputSize, soundPlan, videoBitrate } from './video.js';

const fixtures = join(dirname(fileURLToPath(import.meta.url)), '..', 'test-fixtures');
const fixtureBytes = (name: string): Uint8Array<ArrayBuffer> => Uint8Array.from(readFileSync(join(fixtures, name)));
const fixture = (name: string): Blob => new Blob([fixtureBytes(name)]);
const box = (brand: string): Blob => new Blob([`\0\0\0\x18ftyp${brand}`]);

afterEach(() => vi.unstubAllGlobals());

/** The encoded packets of the first video or audio track, as bytes. */
async function packetsOf(bytes: Uint8Array, kind: 'video' | 'audio'): Promise<Uint8Array[]> {
  const input = new mb.Input({ formats: mb.ALL_FORMATS, source: new mb.BufferSource(bytes) });
  try {
    const track = kind === 'video' ? await input.getPrimaryVideoTrack() : await input.getPrimaryAudioTrack();
    if (!track) throw new Error(`no ${kind} track`);
    const packets: Uint8Array[] = [];
    for await (const packet of new mb.EncodedPacketSink(track).packets()) packets.push(packet.data);
    return packets;
  } finally {
    input.dispose();
  }
}

/** Appends a top-level uuid box that carries `text`, as a camera or editor may write. */
function withUuidBox(bytes: Uint8Array, text: string): Uint8Array<ArrayBuffer> {
  const payload = new TextEncoder().encode(text);
  const size = 8 + 16 + payload.length;
  const head = new Uint8Array(24);
  new DataView(head.buffer).setUint32(0, size);
  head.set(new TextEncoder().encode('uuid'), 4);
  const out = new Uint8Array(bytes.length + size);
  out.set(bytes);
  out.set(head, bytes.length);
  out.set(payload, bytes.length + 24);
  return out;
}

const bytesOf = async (blob: Blob): Promise<Uint8Array> => new Uint8Array(await blob.arrayBuffer());
const decodeLatin1 = (bytes: Uint8Array): string => Buffer.from(bytes).toString('latin1');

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
  // Changed with the privacy rewrite: an MP4 that fits is rewritten, not returned as the
  // original bytes. The packets stay byte for byte, so the decoded picture and sound do too.
  it('rewrites an H.264 and AAC MP4 with the same packets, not the same bytes', async () => {
    const source = fixture('h264-aac-2s.mp4');
    const result = await prepareFile(source);
    expect(result.type).toBe('clip');
    expect(result.body.type).toBe('video/mp4');
    const output = await bytesOf(result.body);
    expect(output).not.toEqual(await bytesOf(source));
    expect(await packetsOf(output, 'video')).toEqual(await packetsOf(fixtureBytes('h264-aac-2s.mp4'), 'video'));
    expect(await packetsOf(output, 'audio')).toEqual(await packetsOf(fixtureBytes('h264-aac-2s.mp4'), 'audio'));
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
  // Changed with the privacy rewrite: the rewrite runs a conversion, so it reports progress.
  it('is not reported for a GIF, and stays within 0 to 1 for a rewritten clip', async () => {
    const onProgress = vi.fn();
    await prepareFile(new Blob(['GIF89a...']), { onProgress });
    expect(onProgress).not.toHaveBeenCalled();
    await prepareFile(fixture('h264-aac-2s.mp4'), { onProgress });
    expect(onProgress).toHaveBeenCalled();
    for (const [value] of onProgress.mock.calls) expect(value).toBeGreaterThanOrEqual(0);
    for (const [value] of onProgress.mock.calls) expect(value).toBeLessThanOrEqual(1);
  });
});

describe('option validation for the clip policies', () => {
  it('rejects an unknown clipOverlong or clipAudioFallback with a RangeError', async () => {
    const bad = { clipOverlong: 'cut' } as unknown as { clipOverlong: 'refuse' };
    await expect(prepareFile(new Blob(['x']), bad)).rejects.toBeInstanceOf(RangeError);
    const badSound = { clipAudioFallback: 'mute' } as unknown as { clipAudioFallback: 'refuse' };
    await expect(prepareFile(new Blob(['x']), badSound)).rejects.toBeInstanceOf(RangeError);
  });

  it('defaults both policies to refuse, which is the behaviour before they existed', () => {
    expect(defaultOptions.clipOverlong).toBe('refuse');
    expect(defaultOptions.clipAudioFallback).toBe('refuse');
  });
});

describe('metadata is removed before a clip leaves the device', () => {
  it('drops the title, comment, GPS position and dates, and keeps the packets', async () => {
    const source = fixtureBytes('gps-title-aac-2s.mp4');
    const result = await prepareFile(new Blob([source]));
    const output = await bytesOf(result.body);
    const text = decodeLatin1(output);
    expect(text).not.toContain('CanaryTitle7f3a');
    expect(text).not.toContain('CanaryComment9d1e');
    expect(text).not.toContain('51.5007');
    const tags = await (async () => {
      const input = new mb.Input({ formats: mb.ALL_FORMATS, source: new mb.BufferSource(output) });
      try {
        return await input.getMetadataTags();
      } finally {
        input.dispose();
      }
    })();
    expect(tags.title).toBeUndefined();
    expect(tags.raw?.location).toBeUndefined();
    expect(tags.creationTime?.toISOString().startsWith('2019')).not.toBe(true);
    expect(await packetsOf(output, 'video')).toEqual(await packetsOf(source, 'video'));
    expect(await packetsOf(output, 'audio')).toEqual(await packetsOf(source, 'audio'));
  });

  it('drops a box that carries text and that the picture does not need', async () => {
    const source = withUuidBox(fixtureBytes('h264-aac-2s.mp4'), 'CanaryUuidBox5b2c');
    const result = await prepareFile(new Blob([source]));
    expect(decodeLatin1(await bytesOf(result.body))).not.toContain('CanaryUuidBox5b2c');
  });

  it('keeps the rotation matrix, so a sideways phone clip displays the same way', async () => {
    const source = fixtureBytes('rotated-aac-2s.mp4');
    const result = await prepareFile(new Blob([source]));
    const output = await bytesOf(result.body);
    const read = async (bytes: Uint8Array) => {
      const input = new mb.Input({ formats: mb.ALL_FORMATS, source: new mb.BufferSource(bytes) });
      try {
        const track = await input.getPrimaryVideoTrack();
        if (!track) throw new Error('no video track');
        return {
          matrix: await track.getTransformationMatrix(),
          width: track.displayWidth,
          height: track.displayHeight,
        };
      } finally {
        input.dispose();
      }
    };
    expect(await read(output)).toEqual(await read(source));
  });
});

describe('size retries', () => {
  it('tries budgets 1, 0.7 and 0.4 in that order, with the same limits as the reference', () => {
    expect(clipBudgets).toEqual([1, 0.7, 0.4]);
  });

  it('returns the first try that fits, and stops there', async () => {
    const budgets: number[] = [];
    const body = await firstFitting(
      async (budget) => {
        budgets.push(budget);
        return new Blob([new Uint8Array(budget === 1 ? 50 : 5)]);
      },
      10,
      undefined,
    );
    expect(budgets).toEqual([1, 0.7]);
    expect(body.size).toBe(5);
  });

  it('refuses too_large only after the last try', async () => {
    const budgets: number[] = [];
    const error = await firstFitting(
      async (budget) => {
        budgets.push(budget);
        return new Blob([new Uint8Array(50)]);
      },
      10,
      undefined,
    ).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(FileRefused);
    expect((error as FileRefused).code).toBe('too_large');
    expect(budgets).toEqual([1, 0.7, 0.4]);
  });

  it('stops at once when aborted between tries, and does not start the next one', async () => {
    const controller = new AbortController();
    const budgets: number[] = [];
    const reason = new DOMException('stop', 'AbortError');
    const error = await firstFitting(
      async (budget) => {
        budgets.push(budget);
        controller.abort(reason);
        return new Blob([new Uint8Array(50)]);
      },
      10,
      controller.signal,
    ).catch((e: unknown) => e);
    expect(error).toBe(reason);
    expect(budgets).toEqual([1]);
  });

  it('does not retry an attempt that fails, because that is not a size problem', async () => {
    const budgets: number[] = [];
    const failure = new Error('encoder failed');
    const error = await firstFitting(
      async (budget) => {
        budgets.push(budget);
        throw failure;
      },
      10,
      undefined,
    ).catch((e: unknown) => e);
    expect(error).toBe(failure);
    expect(budgets).toEqual([1]);
  });

  it('gives a lower budget a lower bitrate, from the kept duration', () => {
    const limits = { ...defaultOptions };
    const full = videoBitrate(limits, 20, true, 1);
    expect(videoBitrate(limits, 20, true, 0.7)).toBeLessThan(full);
    expect(videoBitrate(limits, 20, true, 0.4)).toBeLessThan(videoBitrate(limits, 20, true, 0.7));
    // 5,000,000 bytes * 8 * 0.9 * 0.7 = 25,200,000 bits; minus 2,560,000 bits of audio; over 20 s.
    expect(videoBitrate(limits, 20, true, 0.7)).toBe(1_132_000);
  });
});

describe('sound fallback', () => {
  const base = { hasAudio: true, codec: 'mp3', canDecode: true, canEncodeAac: true };

  it('copies AAC, and keeps sound that can be decoded and encoded', () => {
    expect(soundPlan({ ...base, codec: 'aac', canEncodeAac: false, fallback: 'refuse' })).toBe('copy');
    expect(soundPlan({ ...base, fallback: 'refuse' })).toBe('encode');
  });

  it('has no sound to keep when the clip has none', () => {
    expect(soundPlan({ ...base, hasAudio: false, fallback: 'refuse' })).toBe('none');
  });

  it('refuses sound that cannot be encoded, and drops it only when asked to', () => {
    expect(soundPlan({ ...base, canEncodeAac: false, fallback: 'refuse' })).toBe('refuse');
    expect(soundPlan({ ...base, canEncodeAac: false, fallback: 'drop' })).toBe('drop');
  });

  it('refuses or drops sound that cannot be decoded, by the same rule', () => {
    expect(soundPlan({ ...base, canDecode: false, fallback: 'refuse' })).toBe('refuse');
    expect(soundPlan({ ...base, canDecode: false, fallback: 'drop' })).toBe('drop');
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
