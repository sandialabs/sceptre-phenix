// Builders of .fb files made by hand, for what the recordings in
// test/fixtures/recordings do not hold. The files are not compressed.

const encoder = new TextEncoder();

const u16 = (n) => [n >> 8, n & 0xff];

const rect = (x, y, w, h, encoding) => [
  ...[x, y, w, h].flatMap(u16),
  ...u16((encoding >> 16) & 0xffff),
  ...u16(encoding & 0xffff),
];

// a Raw rectangle in one color
export const rawRect = (x, y, w, h, [r, g, b]) => [
  ...rect(x, y, w, h, 0),
  ...Array.from({ length: w * h }, () => [b, g, r, 0]).flat(),
];

// a DesktopSize rectangle
export const sizeRect = (w, h) => rect(0, 0, w, h, -223);

// a FramebufferUpdate; without a rectangle it is the stop marker
export const update = (...rects) =>
  Uint8Array.from([0, 0, ...u16(rects.length), ...rects.flat()]);

// a chunk `ms` after the chunk before it
export const chunk = (ms, bytes) =>
  joined(
    encoder.encode(`${Math.round(ms * 1e6)} ${bytes.length}\r\n`),
    bytes,
    encoder.encode('\r\n'),
  );

export const joined = (...parts) =>
  Uint8Array.from(parts.flatMap((part) => [...part]));

// the file as readRecordingFile gives it, in blocks of `size` bytes
export async function* blocks(bytes, size = bytes.length) {
  for (let at = 0; at < bytes.length; at += size)
    yield { bytes: bytes.slice(at, at + size), length: bytes.length };
}
