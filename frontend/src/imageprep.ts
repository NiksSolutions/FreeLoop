import { fit, halvings, IMAGE_TYPES, keepAsIs, MAX_BYTES } from "./images.ts";
import { t } from "./i18n.ts";

// prepareImage turns a pasted, dropped or chosen file into what a message
// carries (SES-015): base64 data of an allowed type, within the size
// limits. A picture that is too large is drawn smaller in a canvas, with the
// best smoothing the page has, so small text stays legible; a PNG stays a PNG
// when it fits, anything else becomes a JPEG.

export interface PreparedImage {
  mediaType: string;
  data: string; // base64
  url: string; // an object URL for the thumbnail; revoke when done
}

export async function prepareImage(file: Blob): Promise<PreparedImage> {
  if (!IMAGE_TYPES.includes(file.type)) throw new Error(file.type ? t("attach.notPictureType", { type: file.type }) : t("attach.notPicture"));
  const bitmap = await createImageBitmap(file);
  try {
    if (keepAsIs(file.type, file.size, bitmap.width, bitmap.height)) return finish(file, file.type);
    let canvas: HTMLCanvasElement | undefined;
    for (const { w, h } of halvings(bitmap.width, bitmap.height, fit(bitmap.width, bitmap.height))) {
      const next = document.createElement("canvas");
      next.width = w;
      next.height = h;
      const ctx = next.getContext("2d");
      if (!ctx) throw new Error(t("attach.cannotScale"));
      ctx.imageSmoothingEnabled = true;
      ctx.imageSmoothingQuality = "high";
      ctx.drawImage(canvas ?? bitmap, 0, 0, w, h);
      canvas = next;
    }
    if (!canvas) throw new Error(t("attach.cannotScale"));
    if (file.type === "image/png") {
      const png = await blob(canvas, "image/png");
      if (png.size <= MAX_BYTES) return finish(png, "image/png");
    }
    for (const q of [0.92, 0.85, 0.7, 0.5]) {
      const jpeg = await blob(canvas, "image/jpeg", q);
      if (jpeg.size <= MAX_BYTES) return finish(jpeg, "image/jpeg");
    }
    throw new Error(t("attach.tooLargePicture"));
  } finally {
    bitmap.close();
  }
}

function blob(canvas: HTMLCanvasElement, type: string, quality?: number): Promise<Blob> {
  return new Promise((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error(t("attach.cannotEncode")))), type, quality));
}

async function finish(b: Blob, mediaType: string): Promise<PreparedImage> {
  const bytes = new Uint8Array(await b.arrayBuffer());
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return { mediaType, data: btoa(bin), url: URL.createObjectURL(b) };
}
