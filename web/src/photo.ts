// Photos are shrunk and re-encoded in the browser before they upload. The
// re-encoding also drops EXIF metadata such as the GPS location.

export const maxSide = 2048;

/** The message for a photo the browser can't decode. */
export const unreadable = "This photo can't be read. Try another one.";

/**
 * Returns the size of a width × height photo whose longer side is at most
 * limit: the same size when it fits, otherwise scaled down with its shape
 * kept, each side rounded and at least 1.
 */
export function scaledSize(width: number, height: number, limit: number): { width: number; height: number } {
  const longer = Math.max(width, height);
  if (longer <= limit) return { width, height };
  const f = limit / longer;
  return {
    width: Math.min(limit, Math.max(1, Math.round(width * f))),
    height: Math.min(limit, Math.max(1, Math.round(height * f))),
  };
}

/**
 * Decodes a photo with its EXIF orientation applied, shrinks it to
 * maxSide and encodes it as a JPEG of quality 0.85. It throws Error with
 * the unreadable message when the browser can't decode the file.
 */
export async function prepare(file: Blob): Promise<Blob> {
  let bitmap: ImageBitmap;
  try {
    bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
  } catch {
    throw new Error(unreadable);
  }
  try {
    const { width, height } = scaledSize(bitmap.width, bitmap.height, maxSide);
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error(unreadable);
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(bitmap, 0, 0, width, height);
    const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, "image/jpeg", 0.85));
    if (!blob) throw new Error(unreadable);
    return blob;
  } finally {
    bitmap.close();
  }
}
