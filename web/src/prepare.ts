import { FileRefused } from './errors.js';
import { type PrepareOptions, type PreparedFile, resolveOptions } from './options.js';
import { shrinkPhoto } from './photo.js';
import { fileKind } from './sniff.js';
import { prepareVideo } from './video.js';

/**
 * Checks a file in the browser and returns the bytes to upload. The file's own bytes
 * decide its kind, so a renamed or mislabelled file is treated by what it really is.
 *
 * - Photos are redrawn as JPEG, which shrinks them and drops metadata.
 * - GIFs are passed through unchanged, because re-encoding would alter animation.
 * - An H.264 and AAC video that already fits the limits is rewritten as MP4 with its packets copied, so no
 *   metadata, extra track or unknown box reaches the caller. Other videos (MP4, MOV,
 *   WebM) are converted to an MP4 that fits the limits, retrying at lower bitrates.
 *
 * Rejects with FileRefused when the file cannot be accepted, and with RangeError when
 * an option is not usable. Nothing is uploaded here: the caller uploads the result.
 */
export async function prepareFile(file: Blob, options: PrepareOptions = {}): Promise<PreparedFile> {
  const limits = resolveOptions(options);
  const { signal, onProgress } = options;
  throwIfAborted(signal);
  const kind = await fileKind(file);
  throwIfAborted(signal);

  let prepared: PreparedFile;
  switch (kind) {
    case 'photo':
      prepared = {
        type: 'photo',
        body: await shrinkPhoto(file, limits.photoSide, limits.photoQuality),
      };
      break;
    case 'gif':
      prepared = { type: 'gif', body: file.slice(0, file.size, 'image/gif') };
      break;
    case 'video':
      prepared = await prepareVideo(file, limits, onProgress, signal);
      break;
  }
  throwIfAborted(signal);
  if (prepared.body.size > limits.maxBytes) throw new FileRefused('too_large');
  return prepared;
}

function throwIfAborted(signal: AbortSignal | undefined): void {
  if (signal?.aborted) throw signal.reason;
}
