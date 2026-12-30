// The names that the files of an upload get on the server, and why a file is
// refused before it is sent (recordings/uploadNames.js).
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  nameProblem,
  uploadNames,
  uploadPlan,
} from '@/recordings/uploadNames.js';

const TIME = new Date('2026-09-29T16:15:02.900Z');
const AT = '20260929-161502';
const EXISTS =
  'A file with this name exists. An upload does not replace a file.';

const files = (...names) => names.map((name) => ({ name }));
const taken = (...names) => new Set(names);

describe('uploadNames', () => {
  it('keeps the names without a VM', () => {
    expect(
      uploadNames(files('b.fb', 'my file.kb', 'b.fb'), '', TIME, taken('b.fb')),
    ).toEqual(['b.fb', 'my file.kb', 'b.fb']);
  });

  it.each([
    [
      'gives a pair one base name',
      ['x.fb', 'x.kb'],
      [`hmi-${AT}.fb`, `hmi-${AT}.kb`],
    ],
    [
      'pairs files that others stand between',
      ['x.fb', 'y.kb', 'x.kb'],
      [`hmi-${AT}.fb`, `hmi-${AT}_1.kb`, `hmi-${AT}.kb`],
    ],
    [
      'cuts only the last extension',
      ['x.1.fb', 'x.2.kb', 'x.1.kb'],
      [`hmi-${AT}.fb`, `hmi-${AT}_1.kb`, `hmi-${AT}.kb`],
    ],
    // such as the same file names from two folders
    [
      'starts a new pair at a name that it has',
      ['x.fb', 'x.kb', 'x.fb', 'x.kb'],
      [`hmi-${AT}.fb`, `hmi-${AT}.kb`, `hmi-${AT}_1.fb`, `hmi-${AT}_1.kb`],
    ],
  ])('%s', (_, names, want) => {
    expect(uploadNames(files(...names), 'hmi', TIME, taken())).toEqual(want);
  });

  it('skips a base name that either type of file has', () => {
    expect(
      uploadNames(
        files('a.kb', 'b.kb'),
        'hmi',
        TIME,
        taken(`hmi-${AT}.fb`, `hmi-${AT}_2.kb`, `web-${AT}_1.kb`),
      ),
    ).toEqual([`hmi-${AT}_1.kb`, `hmi-${AT}_3.kb`]);
  });

  it('has names up to _99', () => {
    const many = files(...Array.from({ length: 102 }, (_, i) => `${i}.kb`));
    const names = uploadNames(many, 'hmi', TIME, taken());
    expect(names.slice(98)).toEqual([
      `hmi-${AT}_98.kb`,
      `hmi-${AT}_99.kb`,
      null,
      null,
    ]);
  });

  it('takes the UTC time, on any machine', () => {
    const late = new Date('2026-09-29T23:30:00Z');
    expect(uploadNames(files('a.kb'), 'hmi', late, taken())).toEqual([
      'hmi-20260929-233000.kb',
    ]);
  });
});

describe('nameProblem', () => {
  const EXTENSION = 'Only .kb and .fb files are recordings.';
  const CHARACTERS =
    'The name can have only letters, digits, and the characters . _ and -';
  const START = 'The name must start with a letter or a digit.';
  const LENGTH = 'The name is longer than 255 characters.';

  it.each([
    ['web-20260929-153012_1.kb', ''],
    ['0.fb', ''],
    [`${'a'.repeat(252)}.kb`, ''],
    ['notes.txt', EXTENSION],
    ['a.KB', EXTENSION],
    ['a.fb.gz', EXTENSION],
    ['kb', EXTENSION],
    ['', EXTENSION],
    ['my recording.kb', CHARACTERS],
    ['phēnix.fb', CHARACTERS],
    ['a/b.kb', CHARACTERS],
    ['.kb', START],
    ['-a.kb', START],
    ['mm_vnc_1.kb', 'A name that starts with mm_vnc_ is reserved.'],
    [`${'a'.repeat(253)}.kb`, LENGTH],
  ])('%s: "%s"', (name, want) => {
    expect(nameProblem(name)).toBe(want);
  });
});

describe('uploadPlan', () => {
  const MIB = 1024 ** 2;
  const entry = (name, fields = {}) => ({
    name,
    size: 10,
    gzip: name.endsWith('.fb') ? true : null,
    ...fields,
  });
  const plan = (entries, options = {}) =>
    uploadPlan(entries, {
      vm: '',
      time: TIME,
      taken: taken(),
      maxSizeMiB: 10240,
      ...options,
    });
  const refused = (problem, saveAs = null) => ({ saveAs, problem });

  it.each([
    [entry('a.txt'), {}, 'Only .kb and .fb files are recordings.'],
    [
      entry('a.kb', { size: 10240 * MIB + 1 }),
      {},
      'The file is larger than the limit of 10 GiB.',
    ],
    [
      entry('a.fb', { size: 513 * MIB, gzip: false }),
      { maxSizeMiB: 512 },
      'The file is larger than the limit of 512 MiB.',
    ],
    [entry('a.fb', { gzip: false }), {}, 'The file is not a screen recording.'],
    // a VM changes none of these
    [entry('a.txt'), { vm: 'hmi' }, 'Only .kb and .fb files are recordings.'],
  ])('refuses the file %j with %j', (file, options, problem) => {
    expect(plan([file], options)).toEqual([refused(problem)]);
  });

  it.each([
    [entry('a.kb', { size: 10240 * MIB }), {}],
    [entry('a.kb', { size: 99 * 10240 * MIB }), { maxSizeMiB: 0 }],
    [entry('a.kb', { size: 99 * 10240 * MIB }), { maxSizeMiB: null }],
    // phēnix does not check the content of a keyboard recording
    [entry('a.kb', { gzip: false }), {}],
  ])('takes the file %j with %j', (file, options) => {
    expect(plan([file], options)).toEqual([{ saveAs: 'a.kb', problem: '' }]);
  });

  it('checks the name that the file gets, not the one that it has', () => {
    const names = [entry('my file.kb'), entry('mm_vnc_1.kb')];
    expect(plan(names).map(({ problem }) => problem)).toEqual([
      nameProblem('my file.kb'),
      nameProblem('mm_vnc_1.kb'),
    ]);
    expect(plan(names, { vm: 'hmi' })).toEqual([
      { saveAs: `hmi-${AT}.kb`, problem: '' },
      { saveAs: `hmi-${AT}_1.kb`, problem: '' },
    ]);
    expect(plan([entry('a.kb')], { vm: 'a b' })).toEqual([
      refused(nameProblem('a b.kb'), `a b-${AT}.kb`),
    ]);
  });

  it('refuses a name that the server or an earlier file has', () => {
    expect(
      plan([entry('a.kb'), entry('b.kb'), entry('b.kb')], {
        taken: taken('a.kb'),
      }),
    ).toEqual([
      refused(EXISTS, 'a.kb'),
      { saveAs: 'b.kb', problem: '' },
      refused(EXISTS, 'b.kb'),
    ]);
  });

  it('gives no name to a file that is refused before', () => {
    expect(
      plan([entry('a.txt'), entry('b.fb', { gzip: false }), entry('c.kb')], {
        vm: 'hmi',
      }).map(({ saveAs }) => saveAs),
    ).toEqual([null, null, `hmi-${AT}.kb`]);
  });

  it('refuses more recordings of one VM than there are names', () => {
    const many = Array.from({ length: 101 }, (_, i) => entry(`${i}.kb`));
    expect(plan(many, { vm: 'hmi' }).at(-1)).toEqual(
      refused('Upload at most 100 recordings of one VM at a time.'),
    );
  });

  it('gives each file with a VM a name of its own that is free', () => {
    const name = fc
      .tuple(fc.string({ maxLength: 4 }), fc.constantFrom('.kb', '.fb'))
      .map((parts) => parts.join(''));
    const used = fc
      .tuple(fc.constantFrom('', '_1', '_2', '_3'), fc.constantFrom('kb', 'fb'))
      .map(([suffix, type]) => `${suffix}.${type}`);
    fc.assert(
      fc.property(
        fc.stringMatching(/^[a-z0-9][a-z0-9-]*$/),
        fc.array(name, { maxLength: 20 }),
        fc.array(used),
        (vm, names, others) => {
          const there = taken(...others.map((end) => `${vm}-${AT}${end}`));
          const plans = plan(
            names.map((n) => entry(n)),
            { vm, taken: there },
          );
          const saved = plans.map(({ saveAs }) => saveAs);
          expect(plans.every(({ problem }) => problem === '')).toBe(true);
          expect(new Set(saved).size).toBe(names.length);
          expect(saved.filter((n) => nameProblem(n) || there.has(n))).toEqual(
            [],
          );
        },
      ),
    );
  });
});
