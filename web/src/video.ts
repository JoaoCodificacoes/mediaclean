import type {
  Conversion,
  ConversionAudioOptions,
  ConversionOptions,
  Input,
  InputAudioTrack,
  InputVideoTrack,
} from 'mediabunny';
import { FileRefused } from './errors.js';
import type { ClipAudioFallback, Limits, PreparedFile } from './options.js';

/** Ceiling on the video bitrate, in bits per second: enough for 720p. */
const videoBitrateCap = 3_000_000;
/** Lowest video bitrate tried. Below this the picture is not worth converting. */
const videoBitrateFloor = 100_000;
/** Audio bitrate for audio that is re-encoded, and budgeted for when it is copied. */
const audioBitrate = 128_000;
/** Share of the byte budget that is spent. The rest is headroom for container overhead. */
const budgetShare = 0.9;
/**
 * Shares of the byte budget, tried in order while a conversion is over maxBytes. Each
 * try is a fresh conversion at a lower bitrate. Matches the reference converter.
 */
export const clipBudgets: readonly number[] = [1, 0.7, 0.4];

/** The mediabunny module, as loaded by the dynamic import. */
type MediaBunny = typeof import('mediabunny');

/** What happens to a clip's sound. */
export type SoundPlan = 'none' | 'copy' | 'encode' | 'drop' | 'refuse';

/** What a clip needs, as far as its sound is concerned. */
export interface SoundFacts {
  readonly hasAudio: boolean;
  /** The codec of the first audio track, or null when it is unknown. */
  readonly codec: string | null;
  /** Whether this browser can decode the sound. */
  readonly canDecode: boolean;
  /** Whether this browser can encode AAC, which is what the output carries. */
  readonly canEncodeAac: boolean;
  readonly fallback: ClipAudioFallback;
}

/**
 * Decides what to do with a clip's sound. AAC is copied, so it needs no decoder or
 * encoder. Other sound is decoded and re-encoded to AAC when this browser can. Otherwise
 * it is refused, or dropped when the caller allowed that.
 */
export function soundPlan(facts: SoundFacts): SoundPlan {
  if (!facts.hasAudio) return 'none';
  if (facts.codec === 'aac') return 'copy';
  if (facts.canDecode && facts.canEncodeAac) return 'encode';
  return facts.fallback === 'drop' ? 'drop' : 'refuse';
}

/**
 * Accepts a video as it is when it is an MP4 with H.264 video and AAC or no audio, within
 * the limits. The bytes are rewritten, not returned: the packets are copied without
 * re-encoding and every box, tag and extra track that is not needed to play is left
 * out. Anything else is converted to an MP4 that fits, trimmed to clipMaxDuration when
 * clipOverlong is 'trim'.
 *
 * mediabunny is imported here and nowhere else, so photo-only callers never load it.
 */
export async function prepareVideo(
  file: Blob,
  limits: Limits,
  onProgress: ((progress: number) => void) | undefined,
  signal: AbortSignal | undefined,
): Promise<PreparedFile> {
  const mb = await import('mediabunny');
  const input = new mb.Input({ formats: mb.ALL_FORMATS, source: new mb.BlobSource(file) });
  try {
    throwIfAborted(signal);
    const video = await input.getPrimaryVideoTrack();
    if (!video) throw new FileRefused('bad_clip');
    const audio = await input.getPrimaryAudioTrack();
    const duration = await input.computeDuration();
    const overlong = duration > limits.clipMaxDuration;
    if (overlong && limits.clipOverlong === 'refuse') throw new FileRefused('too_long');
    throwIfAborted(signal);

    const [format, videoCodec, audioCodec] = await Promise.all([
      input.getFormat(),
      video.getCodec(),
      audio ? audio.getCodec() : Promise.resolve(null),
    ]);
    const longSide = Math.max(video.displayWidth, video.displayHeight);
    const fits =
      format === mb.MP4 &&
      videoCodec === 'avc' &&
      (audio === null || audioCodec === 'aac') &&
      longSide <= limits.clipMaxDimension &&
      !overlong &&
      file.size <= limits.maxBytes;
    if (fits) {
      // Rewritten without re-encoding. A rewrite that cannot copy every track, or that
      // comes out over the limit, falls through to the conversion below.
      const rewritten = await rewrite(mb, input, audio !== null, onProgress, signal);
      if (rewritten && rewritten.size <= limits.maxBytes) return { type: 'clip', body: rewritten };
    }

    const context: EncodeContext = {
      input,
      video,
      audio,
      audioCodec,
      kept: Math.min(duration, limits.clipMaxDuration),
      overlong,
      limits,
    };
    const body = await firstFitting(
      (budget) => encodeOnce(mb, context, budget, onProgress, signal),
      limits.maxBytes,
      signal,
    );
    return { type: 'clip', body };
  } catch (error) {
    if (signal?.aborted) throw signal.reason;
    if (error instanceof FileRefused) throw error;
    throw new FileRefused('bad_clip');
  } finally {
    input.dispose();
  }
}

/** What an encode needs from the probed input. */
interface EncodeContext {
  readonly input: Input;
  readonly video: InputVideoTrack;
  readonly audio: InputAudioTrack | null;
  readonly audioCodec: string | null;
  /** The seconds that are kept: the whole clip, or its first clipMaxDuration seconds. */
  readonly kept: number;
  readonly overlong: boolean;
  readonly limits: Limits;
}

/**
 * Runs the same conversion at each budget in clipBudgets until one result fits maxBytes.
 * Refuses too_large only after the last try. An error from a try is not retried, because
 * it is not a size problem.
 */
export async function firstFitting(
  attempt: (budget: number) => Promise<Blob>,
  maxBytes: number,
  signal: AbortSignal | undefined,
): Promise<Blob> {
  for (const budget of clipBudgets) {
    throwIfAborted(signal);
    const body = await attempt(budget);
    if (body.size <= maxBytes) return body;
  }
  throw new FileRefused('too_large');
}

/** Copies the packets of the primary tracks into a fresh MP4. Null when a track would need re-encoding. */
async function rewrite(
  mb: MediaBunny,
  input: Input,
  hasAudio: boolean,
  onProgress: ((progress: number) => void) | undefined,
  signal: AbortSignal | undefined,
): Promise<Blob | null> {
  return convertOnce(
    mb,
    {
      input,
      tracks: 'primary',
      // 'forced' discards a track that cannot be copied instead of re-encoding it, so a
      // privacy rewrite never re-encodes. The caller then converts the clip instead.
      copy: { mode: 'forced' },
      video: { codec: 'avc' },
      audio: hasAudio ? { codec: 'aac' } : { discard: true },
      tags: { creationTime: null },
      showWarnings: false,
    },
    (conversion) => conversion.isValid && conversion.discardedTracks.length === 0,
    onProgress,
    signal,
  );
}

/** One conversion at one budget. Each try re-encodes the picture, so the size really changes. */
async function encodeOnce(
  mb: MediaBunny,
  context: EncodeContext,
  budget: number,
  onProgress: ((progress: number) => void) | undefined,
  signal: AbortSignal | undefined,
): Promise<Blob> {
  const { input, video, audio, audioCodec, kept, overlong, limits } = context;
  if (!(await video.canDecode())) throw new FileRefused('bad_clip');
  const size = outputSize(video.displayWidth, video.displayHeight, limits);
  const quality = new mb.Quality({ bitrate: videoBitrate(limits, kept, audio !== null, budget) });
  if (!(await mb.canEncodeVideo('avc', { width: size.width, height: size.height, quality }))) {
    throw new FileRefused('bad_clip');
  }
  const plan = soundPlan({
    hasAudio: audio !== null,
    codec: audioCodec,
    canDecode: audio !== null && (await audio.canDecode()),
    canEncodeAac:
      audio !== null &&
      audioCodec !== 'aac' &&
      (await mb.canEncodeAudio('aac', { quality: audioQuality(mb) })),
    fallback: limits.clipAudioFallback,
  });
  if (plan === 'refuse') throw new FileRefused('bad_clip');
  const audioOptions: ConversionAudioOptions =
    plan === 'encode'
      ? { codec: 'aac', quality: audioQuality(mb) }
      : plan === 'copy'
        ? { codec: 'aac' }
        : { discard: true };

  const blob = await convertOnce(
    mb,
    {
      input,
      tracks: 'primary',
      // Cut at clipMaxDuration. The server measures every track, so the cut applies to all.
      ...(overlong ? { trim: { end: limits.clipMaxDuration } } : {}),
      video: {
        codec: 'avc',
        width: size.width,
        height: size.height,
        fit: 'fill',
        quality,
        // The reference's choice: without this a copied H.264 track keeps its size.
        forceTranscode: true,
        // Rotation is baked into the pixels so the output displays the same everywhere.
        allowTransformationMetadata: false,
      },
      audio: audioOptions,
      tags: { creationTime: null },
      showWarnings: false,
    },
    (conversion) =>
      conversion.isValid &&
      !isDiscarded(conversion, video) &&
      (audio === null || !isDiscarded(conversion, audio) || limits.clipAudioFallback === 'drop'),
    onProgress,
    signal,
  );
  if (!blob) throw new FileRefused('bad_clip');
  return blob;
}

function audioQuality(mb: MediaBunny) {
  return new mb.Quality({ bitrate: audioBitrate });
}

function isDiscarded(conversion: Conversion, track: InputVideoTrack | InputAudioTrack): boolean {
  return conversion.discardedTracks.some((discarded) => discarded.track.id === track.id);
}

/**
 * Runs one conversion into a fresh in-memory MP4. Returns null, without doing the work,
 * when `accept` rejects how the conversion was set up. Whatever happens, the output and
 * the conversion are released before this returns.
 */
async function convertOnce(
  mb: MediaBunny,
  options: Omit<ConversionOptions, 'output'>,
  accept: (conversion: Conversion) => boolean,
  onProgress: ((progress: number) => void) | undefined,
  signal: AbortSignal | undefined,
): Promise<Blob | null> {
  throwIfAborted(signal);
  const target = new mb.BufferTarget();
  const output = new mb.Output({
    format: new mb.Mp4OutputFormat({ fastStart: 'in-memory' }),
    target,
  });
  let conversion: Conversion | undefined;
  try {
    conversion = await mb.Conversion.init({ ...options, output });
    if (!accept(conversion)) return null;
    await execute(conversion, onProgress, signal);
    const buffer = target.buffer;
    return buffer ? new Blob([buffer], { type: 'video/mp4' }) : null;
  } finally {
    if (conversion && conversion.state !== 'done') await conversion.cancel().catch(() => undefined);
    if (output.state !== 'finalized') await output.cancel().catch(() => undefined);
  }
}

/**
 * Runs a conversion, reporting progress and stopping it when the signal aborts. Progress
 * starts again from 0 for each try of a retry, and always stays between 0 and 1.
 */
async function execute(
  conversion: Conversion,
  onProgress: ((progress: number) => void) | undefined,
  signal: AbortSignal | undefined,
): Promise<void> {
  throwIfAborted(signal);
  const onAbort = (): void => {
    conversion.cancel().catch(() => undefined);
  };
  conversion.onProgress = (progress) => onProgress?.(Math.min(1, Math.max(0, progress)));
  signal?.addEventListener('abort', onAbort, { once: true });
  try {
    await conversion.execute();
  } finally {
    signal?.removeEventListener('abort', onAbort);
  }
}

/**
 * The output size: scaled so the short side is at most limits.clipHeight and the long
 * side at most limits.clipMaxDimension, never enlarged, with both sides even.
 */
export function outputSize(
  width: number,
  height: number,
  limits: Limits,
): { width: number; height: number } {
  const scale = Math.min(
    1,
    limits.clipHeight / Math.min(width, height),
    limits.clipMaxDimension / Math.max(width, height),
  );
  return {
    width: evenAtLeastTwo(width * scale),
    height: evenAtLeastTwo(height * scale),
  };
}

function evenAtLeastTwo(side: number): number {
  return Math.max(2, Math.floor(side / 2) * 2);
}

/**
 * The video bitrate that lets the whole file fit the byte budget with headroom, after
 * the audio share, capped at a 720p rate. `budget` is the share of the byte budget to
 * aim for: 1 for the first try, less for a retry.
 */
export function videoBitrate(
  limits: Limits,
  duration: number,
  hasAudio: boolean,
  budget = 1,
): number {
  const seconds = Math.max(duration, 0.1);
  const budgetBits = limits.maxBytes * 8 * budgetShare * budget;
  const audioBits = hasAudio ? audioBitrate * seconds : 0;
  const derived = Math.floor((budgetBits - audioBits) / seconds);
  return Math.min(videoBitrateCap, Math.max(videoBitrateFloor, derived));
}

function throwIfAborted(signal: AbortSignal | undefined): void {
  if (signal?.aborted) throw signal.reason;
}
