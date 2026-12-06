// Framebuffer recordings as minimega's recorder writes them, for the tests of
// the viewer (see src/vnc/fbRecording.js).
import { RAW_ENCODING } from '@/vnc/fbRecording.js';

/**
 * Writes a recording of updates as minimega's recorder does, before gzip:
 * each update, cut into chunks of at most chunkSize bytes, the first with
 * the update's delay.
 *
 * @param {{ delay: number, rects: object[] }[]} updates delays in ns
 */
export function encodeRecording(updates, chunkSize = 4096) {
  const parts = [];
  const encoder = new TextEncoder();
  for (const update of updates) {
    const bytes = [0, 0, update.rects.length >> 8, update.rects.length & 255];
    for (const rect of update.rects) {
      for (const v of [rect.x, rect.y, rect.width, rect.height]) {
        bytes.push(v >> 8, v & 255);
      }
      const e = rect.encoding >>> 0;
      bytes.push(e >>> 24, (e >>> 16) & 255, (e >>> 8) & 255, e & 255);
      if (rect.encoding === RAW_ENCODING) {
        // RGBA to minimega's B, G, R, unused
        for (let i = 0; i < rect.pixels.length; i += 4) {
          bytes.push(rect.pixels[i + 2], rect.pixels[i + 1], rect.pixels[i], 0);
        }
      }
    }
    for (let at = 0; at < bytes.length; at += chunkSize) {
      const chunk = bytes.slice(at, at + chunkSize);
      const delay = at === 0 ? update.delay : 0;
      parts.push(encoder.encode(`${delay} ${chunk.length}\r\n`));
      parts.push(Uint8Array.from(chunk));
      parts.push(encoder.encode('\r\n'));
    }
  }
  const total = parts.reduce((n, p) => n + p.length, 0);
  const out = new Uint8Array(total);
  let at = 0;
  for (const p of parts) {
    out.set(p, at);
    at += p.length;
  }
  return out;
}

/** The recording bytes, gzip-compressed as minimega writes the file. */
export async function gzipped(bytes) {
  const stream = new Blob([bytes])
    .stream()
    .pipeThrough(new CompressionStream('gzip'));
  return new Uint8Array(await new Response(stream).arrayBuffer());
}
