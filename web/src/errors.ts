/** Why a file was refused. Each value is stable, so a caller can map it to a message. */
export type RefusalCode = 'too_large' | 'bad_photo' | 'bad_clip' | 'too_long';

/**
 * A file that cannot be accepted. It is thrown instead of returned so a caller can
 * stop before uploading anything. It never carries file contents.
 */
export class FileRefused extends Error {
  /** The reason the file was refused. */
  readonly code: RefusalCode;

  constructor(code: RefusalCode) {
    super(code);
    this.name = 'FileRefused';
    this.code = code;
  }
}
