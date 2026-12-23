import type {
  Conversion,
  ConversionOptions,
  ConversionVideoOptions,
  Input,
  InputAudioTrack,
  InputVideoTrack,
} from 'mediabunny';
import { FileRefused } from './errors.js';
import type { Limits, PreparedFile } from './options.js';

/** Ceiling on the video bitrate, in bits per second: enough for 720p. */
const videoBitrateCap = 3_000_000;
/** Lowest video bitrate tried. Below this the picture is not worth converting. */
const videoBitrateFloor = 100_000;
/** Audio bitrate for audio that is re-encoded, and budgeted for when it is copied. */
const audioBitrate = 128_000;
/** Share of the byte budget that is spent. The rest is headroom for container overhead. */
const budgetShare = 0.9;

/** The mediabunny module, as loaded by the dynamic import. */
type MediaBunny = typeof import('mediabunny');

/**
 * Accepts a video as it is when it is an MP4 with H.264 video and AAC or no audio,
 * within the size and dimension limits. Otherwise converts it to an MP4 that fits.
 * Clips longer than the limit are refused before any conversion starts.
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
    if (duration > limits.clipMaxDuration) throw new FileRefused('too_long');
    throwIfAborted(signal);

    const [format, videoCodec, audioCodec, tracks] = await Promise.all([
      input.getFormat(),
      video.getCodec(),
      audio ? audio.getCodec() : Promise.resolve(null),
      input.getTracks(),
    ]);
    const onlyPrimaryTracks = tracks.length === (audio ? 2 : 1);
    const longSide = Math.max(video.displayWidth, video.displayHeight);
    const audioPlayable = audio === null || audioCodec === 'aac';
    if (
      format === mb.MP4 &&
      videoCodec === 'avc' &&
      audioPlayable &&
      onlyPrimaryTracks &&
      longSide <= limits.clipMaxDimension &&
      file.size <= limits.maxBytes
    ) {
      onProgress?.(1);
      return { type: 'clip', body: file.slice(0, file.size, 'video/mp4') };
    }
    return await convert(mb, input, video, audio, audioCodec, duration, limits, onProgress, signal);
  } catch (error) {
    if (signal?.aborted) throw signal.reason;
    if (error instanceof FileRefused) throw error;
    throw new FileRefused('bad_clip');
  } finally {
    input.dispose();
  }
}

async function convert(
  mb: MediaBunny,
  input: Input,
  video: InputVideoTrack,
  audio: InputAudioTrack | null,
  audioCodec: string | null,
  duration: number,
  limits: Limits,
  onProgress: ((progress: number) => void) | undefined,
  signal: AbortSignal | undefined,
): Promise<PreparedFile> {
  if (!(await video.canDecode())) throw new FileRefused('bad_clip');
  const size = outputSize(video.displayWidth, video.displayHeight, limits);
  const bitrate = videoBitrate(limits, duration, audio !== null);
  const quality = new mb.Quality({ bitrate });
  if (!(await mb.canEncodeVideo('avc', { width: size.width, height: size.height, quality }))) {
    throw new FileRefused('bad_clip');
  }
  // Whether audio can be decoded and re-encoded is left to the conversion: an audio
  // track it cannot handle is reported in discardedTracks and refused below.
  const copiesAudio = audioCodec === 'aac';

  const videoOptions: ConversionVideoOptions = {
    codec: 'avc',
    width: size.width,
    height: size.height,
    fit: 'fill',
    quality,
    allowTransformationMetadata: false,
  };
  const target = new mb.BufferTarget();
  const output = new mb.Output({
    format: new mb.Mp4OutputFormat({ fastStart: 'in-memory' }),
    target,
  });
  try {
    const options: ConversionOptions = {
      input,
      output,
      tracks: 'primary',
      video: videoOptions,
      tags: {},
      showWarnings: false,
    };
    if (audio) {
      // AAC is copied when the source already has it, so its quality is not used.
      options.audio = copiesAudio
        ? { codec: 'aac' }
        : { codec: 'aac', quality: new mb.Quality({ bitrate: audioBitrate }) };
    }
    const conversion = await mb.Conversion.init(options);
    // A dropped sound track would silently ship a silent clip, so it is refused.
    if (!conversion.isValid) throw new FileRefused('bad_clip');
    if (audio && conversion.discardedTracks.some((d) => d.track.id === audio.id)) {
      throw new FileRefused('bad_clip');
    }
    await execute(conversion, onProgress, signal);
    const buffer = target.buffer;
    if (!buffer) throw new FileRefused('bad_clip');
    const body = new Blob([buffer], { type: 'video/mp4' });
    if (body.size > limits.maxBytes) throw new FileRefused('too_large');
    return { type: 'clip', body };
  } catch (error) {
    if (output.state !== 'finalized') await output.cancel().catch(() => undefined);
    throw error;
  }
}

async function execute(
  conversion: Conversion,
  onProgress: ((progress: number) => void) | undefined,
  signal: AbortSignal | undefined,
): Promise<void> {
  const onAbort = (): void => {
    conversion.cancel().catch(() => undefined);
  };
  conversion.onProgress = (progress) => onProgress?.(progress);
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
 * the audio share, capped at a 720p rate.
 */
export function videoBitrate(limits: Limits, duration: number, hasAudio: boolean): number {
  const seconds = Math.max(duration, 0.1);
  const budgetBits = limits.maxBytes * 8 * budgetShare;
  const audioBits = hasAudio ? audioBitrate * seconds : 0;
  const derived = Math.floor((budgetBits - audioBits) / seconds);
  return Math.min(videoBitrateCap, Math.max(videoBitrateFloor, derived));
}

function throwIfAborted(signal: AbortSignal | undefined): void {
  if (signal?.aborted) throw signal.reason;
}
