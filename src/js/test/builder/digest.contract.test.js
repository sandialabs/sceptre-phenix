import { describe, expect, test } from 'vitest';
import { Buffer } from 'node:buffer';
import { createHash, webcrypto } from 'node:crypto';
import fc from 'fast-check';
import { reactive } from 'vue';

import {
  canonicalJSON,
  contentDigestSync,
  isDigest,
  sha256Hex,
} from '@/builder/digest.js';

function hex(buffer) {
  return Array.from(new Uint8Array(buffer), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
}

describe('content digests', () => {
  test('object keys are sorted by code point, as Go sorts them', () => {
    // UTF-16 order puts an emoji before fullwidth forms. Go sorts by code point.
    // The expected digests are the ones builder.ContentDigest computes.
    expect(canonicalJSON({ '🚀': 2, ＡＰＩ: 1 })).toBe('{"ＡＰＩ":1,"🚀":2}');
    expect(contentDigestSync({ '🚀': 2, ＡＰＩ: 1 })).toBe(
      'sha256:7cf16ae08177e0263ec292b10dd7f0a97956bbdafd53b502741f71d8b1364213',
    );

    const metadata = { '🚀': 'b', '𐀀': 'd', '': 'c', ＡＰＩ: 'a' };

    expect(Object.keys(JSON.parse(canonicalJSON(metadata)))).toEqual([
      '',
      'ＡＰＩ',
      '𐀀',
      '🚀',
    ]);
    // The rest of a key decides after the same emoji.
    expect(canonicalJSON({ '🚀🚀': 3, '🚀b': 2, '🚀a': 1 })).toBe(
      '{"🚀a":1,"🚀b":2,"🚀🚀":3}',
    );
    expect(contentDigestSync({ apps: [{ name: 'x', metadata }] })).toBe(
      'sha256:66195a715364924d070855cb9fa3c3d28fa60e0e2c8a529d1865e7b59e4cbad6',
    );
    expect(contentDigestSync({ a: { z: 3, '😀': 2, '️': 1 } })).toBe(
      'sha256:b5d0e07b11cc92d235cbf5eff6ceab9822de3fb5bce0559657d1d32214f3ae7b',
    );
  });

  test('HTML characters are escaped the way encoding/json escapes them', () => {
    expect(canonicalJSON({ a: '<b>&' })).toBe('{"a":"\\u003cb\\u003e\\u0026"}');
  });

  test('undefined members are omitted', () => {
    expect(canonicalJSON({ a: 1, b: undefined })).toBe('{"a":1}');
  });

  test('digests carry the sha256 prefix, ignore key order and are empty for no content', () => {
    const digest = contentDigestSync({ a: 1, b: 2 });

    expect(digest).toMatch(/^sha256:[0-9a-f]{64}$/);
    expect(contentDigestSync({ b: 2, a: 1 })).toBe(digest);
    expect(isDigest(digest)).toBe(true);
    expect(isDigest('sha256:short')).toBe(false);
    expect(isDigest('')).toBe(false);
    expect(contentDigestSync(null)).toBe('');
    expect(contentDigestSync(undefined)).toBe('');
  });

  test('the digest is the SHA-256 of the canonical JSON', async () => {
    const content = { apps: [{ name: 'a<b', metadata: { z: 1, y: 'é' } }] };
    const bytes = new TextEncoder().encode(canonicalJSON(content));
    const expected = `sha256:${hex(await webcrypto.subtle.digest('SHA-256', bytes))}`;

    expect(contentDigestSync(content)).toBe(expected);
  });

  test('an unchanged content object, or its reactive proxy, is not read again', () => {
    // Content can be megabytes. Counting reads of one member shows whether
    // it was serialized again.
    let reads = 0;
    const content = { apps: [] };
    Object.defineProperty(content, 'name', {
      enumerable: true,
      get() {
        reads += 1;

        return 'cached';
      },
    });

    const digest = contentDigestSync(content);
    const readsOnce = reads;

    expect(readsOnce).toBeGreaterThan(0);
    expect(contentDigestSync(content)).toBe(digest);
    expect(contentDigestSync(reactive(content))).toBe(digest);
    expect(reads).toBe(readsOnce);

    // Equal content in a new object is digested again, to the same value.
    expect(contentDigestSync({ apps: [], name: 'cached' })).toBe(digest);
    expect(contentDigestSync({ apps: [], name: 'changed' })).not.toBe(digest);
  });
});

describe('content digest properties', () => {
  test('sha256Hex agrees with node:crypto', () => {
    fc.assert(
      fc.property(fc.uint8Array({ maxLength: 400, size: 'max' }), (bytes) => {
        expect(sha256Hex(bytes)).toBe(
          createHash('sha256').update(bytes).digest('hex'),
        );
      }),
      {
        numRuns: 200,
        // Lengths around the 55/56 and 64 byte block boundaries, and multi-block.
        examples: [0, 1, 55, 56, 63, 64, 65, 119, 120, 1000].map((length) => [
          new Uint8Array(length).map((_, index) => (index * 31) % 256),
        ]),
      },
    );
  });

  test('canonical JSON reads back to the same canonical JSON', () => {
    fc.assert(
      fc.property(fc.jsonValue(), (value) => {
        const text = canonicalJSON(value);

        expect(canonicalJSON(JSON.parse(text))).toBe(text);
      }),
      { numRuns: 200 },
    );
  });

  const object = fc.dictionary(
    fc.string({ unit: 'binary' }),
    fc.jsonValue({ maxDepth: 2 }),
  );

  test('keys are in the order of their UTF-8 bytes', () => {
    const byBytes = (a, b) => Buffer.compare(Buffer.from(a), Buffer.from(b));

    fc.assert(
      fc.property(object, (value) => {
        const entries = Object.keys(value)
          .sort(byBytes)
          .map((key) => `${canonicalJSON(key)}:${canonicalJSON(value[key])}`);

        expect(canonicalJSON(value)).toBe(`{${entries.join(',')}}`);
      }),
      { numRuns: 200 },
    );
  });

  test('the digest of an object does not depend on the order of its keys', () => {
    fc.assert(
      fc.property(object, (value) => {
        const reversed = Object.fromEntries(Object.entries(value).reverse());

        expect(contentDigestSync(reversed)).toBe(contentDigestSync(value));
      }),
      { numRuns: 200 },
    );
  });
});
