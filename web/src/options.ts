/** The kind of file prepareFile returns. */
export type MediaType = 'photo' | 'gif' | 'clip';

/**
 * What to do with a clip longer than clipMaxDuration. 'refuse' rejects it as too_long;
 * 'trim' keeps the first clipMaxDuration seconds and converts those.
 */
export type ClipOverlong = 'refuse' | 'trim';

/**
 * What to do when a clip's sound cannot be decoded or encoded in this browser. 'refuse'
 * rejects the clip as bad_clip; 'drop' returns the clip without sound. A lost video track
 * is always refused.
 */
export type ClipAudioFallback = 'refuse' | 'drop';

/** A file that is ready to upload. */
export interface PreparedFile {
  /** The kind of file that was found by reading its bytes. */
  readonly type: MediaType;
  /** The bytes to upload. Its `type` is the content type to send. */
  readonly body: Blob;
}

/** Options for prepareFile. Every field is optional. */
export interface PrepareOptions {
  /** Largest accepted output, in bytes. Default 5,000,000. */
  maxBytes?: number;
  /** Longest side of a stored photo, in pixels. Default 2048. */
  photoSide?: number;
  /** JPEG quality of a stored photo, above 0 and at most 1. Default 0.85. */
  photoQuality?: number;
  /** Longest side of a clip that is passed through unchanged, in pixels. Default 1920. */
  clipMaxDimension?: number;
  /** Short side a converted clip is scaled to, in pixels. Never enlarged. Default 720. */
  clipHeight?: number;
  /** Longest accepted clip, in seconds. Default 20. Keep it at or below 20.5: the server's limit. */
  clipMaxDuration?: number;
  /** A clip longer than clipMaxDuration: 'refuse' (too_long) or 'trim' to its first seconds. Default 'refuse'. */
  clipOverlong?: ClipOverlong;
  /** A clip whose sound cannot be kept: 'refuse' (bad_clip) or 'drop' the sound. Default 'refuse'. */
  clipAudioFallback?: ClipAudioFallback;
  /**
   * Called with a number from 0 to 1 while a clip is rewritten or converted. A retry at a
   * lower bitrate starts again from 0, so the value can drop back once. Not called for
   * photos or GIFs.
   */
  onProgress?: (progress: number) => void;
  /** Stops the work early. The promise rejects with the signal's reason. */
  signal?: AbortSignal;
}

/** The limits and policies that apply to one call. */
export interface Limits {
  readonly maxBytes: number;
  readonly photoSide: number;
  readonly photoQuality: number;
  readonly clipMaxDimension: number;
  readonly clipHeight: number;
  readonly clipMaxDuration: number;
  readonly clipOverlong: ClipOverlong;
  readonly clipAudioFallback: ClipAudioFallback;
}

/** The defaults used when an option is not given. */
export const defaultOptions: Readonly<Limits> = Object.freeze({
  maxBytes: 5_000_000,
  photoSide: 2048,
  photoQuality: 0.85,
  clipMaxDimension: 1920,
  clipHeight: 720,
  clipMaxDuration: 20,
  clipOverlong: 'refuse',
  clipAudioFallback: 'refuse',
});

/**
 * Fills in the defaults and checks that every number and policy is usable. A bad value is
 * a programming error, so it throws a RangeError rather than refusing the file.
 */
export function resolveOptions(options: PrepareOptions): Limits {
  const numbers = {
    maxBytes: options.maxBytes ?? defaultOptions.maxBytes,
    photoSide: options.photoSide ?? defaultOptions.photoSide,
    photoQuality: options.photoQuality ?? defaultOptions.photoQuality,
    clipMaxDimension: options.clipMaxDimension ?? defaultOptions.clipMaxDimension,
    clipHeight: options.clipHeight ?? defaultOptions.clipHeight,
    clipMaxDuration: options.clipMaxDuration ?? defaultOptions.clipMaxDuration,
  };
  for (const [name, value] of Object.entries(numbers)) {
    if (!Number.isFinite(value) || value <= 0) {
      throw new RangeError(`mediaclean: ${name} must be a positive number`);
    }
  }
  if (numbers.photoQuality > 1) {
    throw new RangeError('mediaclean: photoQuality must be at most 1');
  }
  // Checked at run time too, because a JavaScript caller can pass any value.
  const clipOverlong = options.clipOverlong ?? defaultOptions.clipOverlong;
  if (clipOverlong !== 'refuse' && clipOverlong !== 'trim') {
    throw new RangeError("mediaclean: clipOverlong must be 'refuse' or 'trim'");
  }
  const clipAudioFallback = options.clipAudioFallback ?? defaultOptions.clipAudioFallback;
  if (clipAudioFallback !== 'refuse' && clipAudioFallback !== 'drop') {
    throw new RangeError("mediaclean: clipAudioFallback must be 'refuse' or 'drop'");
  }
  return { ...numbers, clipOverlong, clipAudioFallback };
}
