import { FileRefused } from './errors.js';

/**
 * The size that fits inside a side x side box, keeping the aspect ratio. Never
 * enlarges, and never returns a side below 1.
 */
export function fitWithin(width: number, height: number, side: number): { width: number; height: number } {
  const scale = Math.min(1, side / Math.max(width, height));
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  };
}

/**
 * Redraws a photo as a JPEG. This shrinks it and drops the metadata (location, device,
 * and so on) before anything leaves the device. Transparent pixels become black.
 */
export async function shrinkPhoto(file: Blob, side: number, quality: number): Promise<Blob> {
  const bitmap = await createImageBitmap(file).catch(() => {
    throw new FileRefused('bad_photo');
  });
  try {
    const canvas = document.createElement('canvas');
    const size = fitWithin(bitmap.width, bitmap.height, side);
    canvas.width = size.width;
    canvas.height = size.height;
    const context = canvas.getContext('2d');
    if (!context) throw new FileRefused('bad_photo');
    context.fillStyle = '#000';
    context.fillRect(0, 0, canvas.width, canvas.height);
    context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    const photo = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, 'image/jpeg', quality),
    );
    if (!photo) throw new FileRefused('bad_photo');
    return photo;
  } finally {
    bitmap.close();
  }
}
