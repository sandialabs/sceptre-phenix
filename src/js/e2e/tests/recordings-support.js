// A stand-in for the VNC recordings and replays of an experiment that
// vnc-support.js stands in for, without minimega: their REST routes, the bulk
// VM actions, the files to play, and the websocket events. A change that the
// page asks for changes the lists, as on the server.
const fs = require('node:fs');
const path = require('node:path');
const { EXP, VMS } = require('./vnc-support');

const FIXTURES = path.resolve(__dirname, '../../test/fixtures/recordings');
// the bytes of a recording of test/fixtures/recordings
const fixture = (name) => fs.readFileSync(path.join(FIXTURES, name));

const EXTENSIONS = { screen: 'fb', keyboard: 'kb' };
const SUPPORT = { available: true, pause: true, version: '3.6.0' };
const isActive = (row) => ['recording', 'paused'].includes(row.state);

// The row of a recording file. A name such as web-20260929-153012.fb gives
// the VM and the start time.
function recording(name, state = 'stopped', fields = {}) {
  const [, vm = '', ...t] =
    /^(.+)-(\d{4})(\d\d)(\d\d)-(\d\d)(\d\d)(\d\d)\.[fk]b$/.exec(name) ?? [];
  return {
    path: `recordings/${name}`,
    name,
    vm,
    type: name.endsWith('.fb') ? 'screen' : 'keyboard',
    state,
    started: vm ? `${t.slice(0, 3).join('-')}T${t.slice(3).join(':')}Z` : '',
    // minimega gives the time while it records, the server that of a file
    ...(state === 'recording'
      ? { elapsedSeconds: 133 }
      : vm && { durationSeconds: 268 }),
    size: 4096,
    host: state === 'stopped' ? '' : 'compute-1',
    ...fields,
  };
}

// The file name of a multipart upload of one file.
const uploadName = (request) =>
  /filename="([^"]+)"/.exec(request.postDataBuffer().toString('latin1'))[1];

// Answers a GET of a file, or of the range of it that the player asks for.
function sendFile(route, bytes) {
  if (!bytes) return route.fulfill({ status: 404, json: { message: 'none' } });
  const range = /^bytes=(\d+)-(\d+)$/.exec(route.request().headers().range);
  if (!range) return route.fulfill({ body: bytes });
  const part = bytes.subarray(Number(range[1]), Number(range[2]) + 1);
  const end = Number(range[1]) + part.length - 1;
  return route.fulfill({
    status: 206,
    headers: {
      ETag: '"e2e"',
      'Content-Range': `bytes ${range[1]}-${end}/${bytes.length}`,
    },
    body: part,
  });
}

/**
 * Stands in for the recordings of an experiment. Call it after
 * standInExperiment, whose result is `servers`: the route added last answers
 * first.
 *
 * @param {import('@playwright/test').Page} page
 * @param {{ notify: (message: object) => void }} servers
 * @param {object} [options]
 * @param {object[]} [options.recordings] rows of recording()
 * @param {object[]} [options.playbacks]
 * @param {object} [options.support] the RecordingSupport
 * @param {Record<string, Buffer>} [options.files] the files to play, by path
 * @param {(name: string) => Promise<void>} [options.beforeUpload] what the
 *   answer to the upload of a file waits for
 * @returns {Promise<{ recordings: object[], playbacks: object[],
 *   changes: string[] }>} the lists as they are now, and each change that the
 *   page asked for
 */
async function standInRecordings(
  page,
  servers,
  {
    experiment = EXP,
    recordings = [],
    playbacks = [],
    support = SUPPORT,
    files = {},
    beforeUpload = async () => {},
  } = {},
) {
  const state = { recordings, playbacks, changes: [] };
  const list = (rows, replays) => ({
    recordings: rows,
    playbacks: replays,
    support,
    maxSizeMiB: 10240,
  });
  const notify = (kind, action, vm, result) =>
    servers.notify({
      resource: {
        type: `experiment/vm/${kind}`,
        name: `${experiment}/${vm}`,
        action,
      },
      result,
    });

  // each change of the recordings of a VM, by the action of its event
  const RECORD = {
    start(vm, types) {
      const stamp = new Date().toISOString().slice(0, 19).replace(/[-:]/g, '');
      for (const type of types) {
        const name = `${vm}-${stamp.replace('T', '-')}.${EXTENSIONS[type]}`;
        state.recordings.push(
          recording(name, 'recording', { elapsedSeconds: 0 }),
        );
      }
    },
    pause: (vm, types) => setState(vm, types, 'paused'),
    resume: (vm, types) => setState(vm, types, 'recording'),
    stop: (vm, types) => setState(vm, types, 'stopped'),
  };
  function setState(vm, types, next) {
    state.recordings = state.recordings.map((row) =>
      row.vm === vm && isActive(row) && types.includes(row.type)
        ? recording(row.name, next)
        : row,
    );
  }
  function record(action, vm, types = Object.keys(EXTENSIONS)) {
    state.changes.push(`${action} ${types.join('+')} ${vm}`);
    RECORD[action](vm, types);
    notify('recording', action, vm, { types });
  }

  function replay(action, vm, file) {
    state.changes.push(`${action} replay ${vm}${file ? ` ${file}` : ''}`);
    const others = state.playbacks.filter((row) => row.vm !== vm);
    const row = {
      ...state.playbacks.find((playback) => playback.vm === vm),
      ...(file && { vm, path: file, host: 'compute-1' }),
      paused: action === 'pause',
      remainingSeconds: action === 'pause' ? undefined : 70,
    };
    state.playbacks = action === 'stop' ? others : [...others, row];
    notify('playback', action, vm);
  }

  const JOB_ACTIONS = {
    record: (vm, { types }) => record('start', vm, types),
    pauseRecording: (vm, { types }) => record('pause', vm, types),
    resumeRecording: (vm, { types }) => record('resume', vm, types),
    stopRecording: (vm, { types }) => record('stop', vm, types),
    replay: (vm, body) => replay('start', vm, body.path),
  };
  const jobs = new Map();
  function startJob(body) {
    for (const vm of body.vms) JOB_ACTIONS[body.action](vm, body);
    const now = new Date().toISOString();
    const job = {
      id: `e2e-${jobs.size + 1}`,
      kind: 'vms.action',
      experiment,
      title: body.action,
      owner: 'global-admin',
      status: 'succeeded',
      cancelable: false,
      progress: { done: body.vms.length, total: body.vms.length },
      items: body.vms.map((name) => ({
        name,
        status: 'succeeded',
        result: null,
      })),
      created: now,
      updated: now,
      started: now,
      finished: now,
      revision: 1,
    };
    jobs.set(job.id, job);
    return job;
  }

  async function ofVm(route, vm, what) {
    const request = route.request();
    const type = new URL(request.url()).searchParams.get('type');
    const types = type ? [type] : undefined;
    const body = request.postDataJSON();
    if (request.method() === 'GET') {
      const listed = (row) => row.vm === vm && row.state !== 'stopped';
      // this route does not read the files, which give the duration
      const withoutFile = ({ durationSeconds: _, ...row }) => row;
      return route.fulfill({
        json: list(
          state.recordings.filter(listed).map(withoutFile),
          state.playbacks.filter((row) => row.vm === vm),
        ),
      });
    }
    const change = what === 'playback' ? replay : record;
    const action = {
      POST: 'start',
      PATCH: body?.paused ? 'pause' : 'resume',
      DELETE: 'stop',
    }[request.method()];
    change(
      action,
      vm,
      what === 'playback' ? body?.path : (body?.types ?? types),
    );
    return route.fulfill(
      action === 'start' && what === 'recordings'
        ? { status: 201, json: { paths: [] } }
        : { status: 204 },
    );
  }

  const root = `/api/v1/experiments/${experiment}/`;
  await page.route(
    (url) => url.pathname.startsWith(root),
    async (route) => {
      const request = route.request();
      const url = new URL(request.url());
      const rest = url.pathname.slice(root.length);
      const vm = /^vms\/([^/]+)\/(recordings|playback)$/.exec(rest);
      if (vm) return ofVm(route, vm[1], vm[2]);
      if (rest === 'vms' && request.method() === 'GET') {
        return route.fulfill({ json: { vms: VMS, total: VMS.length } });
      }
      if (rest === 'vms/actions') {
        const json = startJob(request.postDataJSON());
        return route.fulfill({ status: 202, json });
      }
      if (rest.startsWith('files/') && request.method() === 'GET') {
        return sendFile(route, files[url.searchParams.get('path')]);
      }
      if (rest !== 'recordings') return route.fallback();
      if (request.method() === 'GET') {
        return route.fulfill({ json: list(state.recordings, state.playbacks) });
      }
      const name = uploadName(request);
      state.changes.push(`upload ${name}`);
      await beforeUpload(name);
      // the server gives an uploaded file no duration
      const uploaded = recording(name, 'stopped', {
        durationSeconds: undefined,
      });
      state.recordings = [...state.recordings, uploaded];
      return route.fulfill({
        status: 201,
        json: { paths: [`recordings/${name}`] },
      });
    },
  );
  await page.route(
    (url) => /\/api\/v1\/jobs\/e2e-\d+$/.test(url.pathname),
    (route) => {
      const id = new URL(route.request().url()).pathname.split('/').at(-1);
      return route.fulfill({ json: jobs.get(id) });
    },
  );
  return state;
}

module.exports = { fixture, recording, standInRecordings };
