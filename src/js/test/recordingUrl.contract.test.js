// The query of the recording player (recordings/recordingUrl.js): the file
// that it names, and the VM and the time in the names that phenix gives.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import { parseRecordingQuery } from '@/recordings/recordingUrl.js';

const parse = (path) => parseRecordingQuery({ exp: 'demo', path });

describe('the recording that a query names', () => {
  it('has the experiment, the file, and the keyboard recording beside it', () => {
    expect(parse('recordings/web-20260929-153012.fb')).toEqual({
      experiment: 'demo',
      path: 'recordings/web-20260929-153012.fb',
      name: 'web-20260929-153012.fb',
      vm: 'web',
      started: '2026-09-29 15:30:12Z',
      keysPath: 'recordings/web-20260929-153012.kb',
    });
  });

  it.each([
    ['web-2-20260929-153012.fb', 'web-2', '2026-09-29 15:30:12Z'],
    ['web-20260929-153012_2.fb', 'web', '2026-09-29 15:30:12Z'],
    ['web-20260929-153012_12.fb', 'web', '2026-09-29 15:30:12Z'],
    ['old/web-20260929-153012.fb', 'web', '2026-09-29 15:30:12Z'],
    // names that phenix does not give
    ['training.fb', '', ''],
    ['web-20260929-153012_0.fb', '', ''],
    ['web-20260929.fb', '', ''],
    // times that do not exist
    ['web-20260231-153012.fb', '', ''],
    ['web-20261301-153012.fb', '', ''],
    ['web-20260929-240000.fb', '', ''],
  ])('%s is of VM "%s", started "%s"', (file, vm, started) => {
    expect(parse(`recordings/${file}`)).toMatchObject({ vm, started });
  });

  it('has each VM name and time that phenix writes in the name', () => {
    const date = fc.date({
      min: new Date('2000-01-01T00:00:00Z'),
      max: new Date('2099-12-31T23:59:59Z'),
      noInvalidDate: true,
    });
    fc.assert(
      fc.property(fc.stringMatching(/^[\w-]{1,20}$/), date, (vm, time) => {
        const [day, clock] = time.toISOString().slice(0, 19).split('T');
        const stamp = `${day.replaceAll('-', '')}-${clock.replaceAll(':', '')}`;
        expect(parse(`recordings/${vm}-${stamp}.fb`)).toMatchObject({
          vm,
          started: `${day} ${clock}Z`,
        });
      }),
    );
  });
});

describe('a query that names no screen recording', () => {
  const PATH = 'recordings/web-20260929-153012.fb';

  it.each([
    ['no experiment', { path: PATH }],
    ['an empty experiment', { exp: '', path: PATH }],
    ['two experiments', { exp: ['demo', 'demo'], path: PATH }],
    ['no path', { exp: 'demo' }],
    ['a path with no value', { exp: 'demo', path: null }],
    ['two paths', { exp: 'demo', path: [PATH, PATH] }],
    ['a keyboard recording', { exp: 'demo', path: 'recordings/web.kb' }],
    ['a file outside recordings/', { exp: 'demo', path: 'files/web.fb' }],
  ])('gives null for %s', (_, query) => {
    expect(parseRecordingQuery(query)).toBeNull();
  });
});
