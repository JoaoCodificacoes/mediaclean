/** What the first bytes of a file say it is. */
export type FileKind = 'photo' | 'gif' | 'video';

// HEIC and AVIF photos use the same container as MP4; the brand tells them apart.
const photoBrands = ['heic', 'heix', 'heim', 'heis', 'mif1', 'msf1', 'avif', 'avis'];

/**
 * Reads the first bytes of a file. The name and the browser-reported type are often
 * wrong, so neither is used. Anything that is not a GIF or a known video signature is
 * treated as a photo, and the photo decoder then decides whether it is one.
 */
export async function fileKind(file: Blob): Promise<FileKind> {
  const head = String.fromCharCode(...new Uint8Array(await file.slice(0, 12).arrayBuffer()));
  if (head.startsWith('GIF8')) return 'gif';
  if (head.startsWith('\x1a\x45\xdf\xa3')) return 'video'; // WebM and Matroska
  if (head.slice(4, 8) !== 'ftyp') return 'photo';
  return photoBrands.includes(head.slice(8, 12)) ? 'photo' : 'video';
}
