// @vitest-environment node
// The bounds of the caches: past its limit a cache starts again, so what
// it held is worked out again.

import { afterEach, expect, test, vi } from 'vitest';

vi.mock('@/builder/digest.js', { spy: true });

import { sha256Hex } from '@/builder/digest.js';
import { iconImageId, iconSrc } from '@/builder/icons.js';
import { matcherPatternRule } from '@/builder/layerMatchers.js';
import { validateIcons } from '@/builder/validate.js';

import { base64Of, png } from './png.js';

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const dataOf = (i) => base64Of(png(1, 1, [i % 256, i >> 8, 9, 255]));

test('at most 512 compiled patterns are kept', () => {
  const Real = RegExp;
  const made = [];

  vi.stubGlobal(
    'RegExp',
    class extends Real {
      constructor(source, flags) {
        super(source, flags);
        made.push(source);
      }
    },
  );
  matcherPatternRule('^kept$');
  matcherPatternRule('^kept$');
  expect(made.filter((source) => source === '^kept$')).toHaveLength(1);
  for (let i = 0; i < 512; i += 1) {
    matcherPatternRule(`^host-${i}$`);
  }
  matcherPatternRule('^kept$');
  expect(made.filter((source) => source === '^kept$')).toHaveLength(2);
});

// Counts how often `data` is checked as base64, which only a miss does.
function checksOf(data) {
  const spy = vi.spyOn(RegExp.prototype, 'test');

  return () => spy.mock.calls.filter(([text]) => text === data).length;
}

test.each([
  ['icon address', (data, name) => iconSrc(name, { [name]: { data } })],
  ['checked icon', (data) => validateIcons({ plc: { data } })],
])('at most 256 of each %s are kept', (_, use) => {
  const data = dataOf(1000);
  const checks = checksOf(data);

  use(data, 'kept');
  const first = checks();

  use(data, 'kept');
  expect(checks()).toBe(first);
  for (let i = 0; i < 256; i += 1) {
    use(dataOf(i), `icon-${i}`);
  }
  use(data, 'kept');
  expect(checks()).toBeGreaterThan(first);
});

test('at most 256 image IDs are kept', () => {
  const data = dataOf(1000);
  const hashed = () => vi.mocked(sha256Hex).mock.calls.length;

  iconImageId(data);
  const first = hashed();

  iconImageId(data);
  expect(hashed()).toBe(first);
  for (let i = 0; i < 256; i += 1) {
    iconImageId(dataOf(i));
  }
  const before = hashed();

  iconImageId(data);
  expect(hashed()).toBe(before + 1);
});
