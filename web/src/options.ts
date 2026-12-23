/** The kind of file prepareFile returns. */
export type MediaType = 'photo' | 'gif' | 'clip';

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
  /** Longest accepted clip, in seconds. Longer clips are refused, not trimmed. Default 20. */
  clipMaxDuration?: number;
  /** Called with a number from 0 to 1 while a clip is converted. Not called when nothing is. */
  onProgress?: (progress: number) => void;
  /** Stops the work early. The promise rejects with the signal's reason. */
  signal?: AbortSignal;
}

/** The numeric limits that apply to one call. */
export interface Limits {
  readonly maxBytes: number;
  readonly photoSide: number;
  readonly photoQuality: number;
  readonly clipMaxDimension: number;
  readonly clipHeight: number;
  readonly clipMaxDuration: number;
}

/** The defaults used when an option is not given. */
export const defaultOptions: Readonly<Limits> = Object.freeze({
  maxBytes: 5_000_000,
  photoSide: 2048,
  photoQuality: 0.85,
  clipMaxDimension: 1920,
  clipHeight: 720,
  clipMaxDuration: 20,
});

/**
 * Fills in the defaults and checks that every number is usable. A bad number is a
 * programming error, so it throws a RangeError rather than refusing the file.
 */
export function resolveOptions(options: PrepareOptions): Limits {
  const limits: Limits = {
    maxBytes: options.maxBytes ?? defaultOptions.maxBytes,
    photoSide: options.photoSide ?? defaultOptions.photoSide,
    photoQuality: options.photoQuality ?? defaultOptions.photoQuality,
    clipMaxDimension: options.clipMaxDimension ?? defaultOptions.clipMaxDimension,
    clipHeight: options.clipHeight ?? defaultOptions.clipHeight,
    clipMaxDuration: options.clipMaxDuration ?? defaultOptions.clipMaxDuration,
  };
  for (const [name, value] of Object.entries(limits)) {
    if (!Number.isFinite(value) || value <= 0) {
      throw new RangeError(`mediaclean: ${name} must be a positive number`);
    }
  }
  if (limits.photoQuality > 1) {
    throw new RangeError('mediaclean: photoQuality must be at most 1');
  }
  return limits;
}
