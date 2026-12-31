// The page of the recording player, /recording: what it sends to its worker,
// how it draws the frames and the state, and the keys panel. A stand-in is the
// worker, as happy-dom has none.
import { flushPromises } from '@vue/test-utils';
import { ToastProgrammatic as Toast } from 'buefy';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { nextTick } from 'vue';

const { modules, rbac, resetMocks } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/store.js', modules.store);
vi.mock('@/utils/rbac.js', modules.rbac);
const workers = vi.hoisted(() => []);
vi.mock('@/recordings/playerWorker.js?worker', () => ({
  default: class extends EventTarget {
    sent = [];
    terminate = vi.fn();

    constructor() {
      super();
      workers.push(this);
    }

    postMessage(message) {
      this.sent.push(message);
    }
  },
}));

import RecordingView from '@/views/RecordingView.vue';
import { buttons, byLabel, mountPage, textOf } from './helpers/mount.js';
import { denyOnly } from './helpers/permissions.js';

const ROUTE = '/recording?exp=demo&path=recordings/web-20260929-153012.fb';
const FILES = '/api/v1/experiments/demo/files';
const SCREEN = {
  url: `${FILES}/web-20260929-153012.fb?path=recordings%2Fweb-20260929-153012.fb`,
  token: 't',
};
const KEYS = {
  url: `${FILES}/web-20260929-153012.kb?path=recordings%2Fweb-20260929-153012.kb`,
  token: 't',
};

const openPage = (route = ROUTE) =>
  mountPage(RecordingView, { route, attachTo: document.body });

// a message of the newest worker to the page
async function say(type, fields) {
  const data = { type, ...fields };
  workers.at(-1).dispatchEvent(new MessageEvent('message', { data }));
  await nextTick();
}

const status = (fields) =>
  say('status', {
    state: 'playing',
    playing: true,
    time: 0,
    position: 0,
    progress: 0,
    cut: false,
    error: null,
    ...fields,
  });

const frame = (fields) =>
  say('frame', {
    width: 4,
    height: 2,
    x: 0,
    y: 0,
    w: 4,
    h: 2,
    pixels: new ArrayBuffer(32),
    ...fields,
  });

// what the page sent to the newest worker, without what it sends as it opens
const sent = () => workers.at(-1).sent.slice(3);

const keysButton = (page) =>
  page.findAll('button').find((button) => textOf(button) === 'Keys');

let putImageData;
let requestFullscreen;

beforeEach(() => {
  resetMocks();
  workers.length = 0;
  putImageData = vi.fn();
  requestFullscreen = vi.fn(() => Promise.resolve());
  vi.stubGlobal('Worker', class {});
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    putImageData,
  });
  HTMLElement.prototype.requestFullscreen = requestFullscreen;
  // browsers let a page set window.opener; happy-dom has only a getter
  Object.defineProperty(window, 'opener', {
    value: {},
    writable: true,
    configurable: true,
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  delete window.opener;
  delete HTMLElement.prototype.requestFullscreen;
});

describe('opening a recording', () => {
  it('starts the worker with the settings, the file, and the token outside the URL', async () => {
    const page = await openPage();
    expect(workers).toHaveLength(1);
    expect(workers[0].sent).toEqual([
      { type: 'speed', speed: 1 },
      { type: 'skipIdle', on: true },
      { type: 'open', ...SCREEN },
    ]);
    expect(textOf(page.find('h1'))).toBe(
      'demo / web Screen recording · 2026-09-29 15:30:12Z',
    );
    expect(window.opener).toBeNull();
    expect(document.activeElement).toBe(page.find('.recording-page').element);
  });

  it('names the file when phenix did not name it', async () => {
    const page = await openPage('/recording?exp=demo&path=recordings/x.fb');
    expect(textOf(page.find('h1'))).toBe('demo / x.fb');
    expect(document.title).toBe('demo/x.fb - Recording - phēnix');
    expect(page.find('canvas').attributes('aria-label')).toBe(
      'The recorded screen',
    );
  });

  it('plays the other file, with the same settings, when the query changes', async () => {
    const page = await openPage();
    // as the router of the app does after each navigation
    page.router.afterEach(() => (document.title = 'Recording - phēnix'));
    expect(document.title).toBe('demo/web - Recording - phēnix');
    await page.find('select').setValue('4');
    await page.find('input[type="checkbox"]').setValue(false);
    expect(sent()).toEqual([
      { type: 'speed', speed: 4 },
      { type: 'skipIdle', on: false },
    ]);
    await frame();
    await status({ state: 'ended', time: 238_000 });

    await page.router.push('/recording?exp=demo&path=recordings/x.fb');
    expect(workers).toHaveLength(2);
    expect(workers[0].terminate).toHaveBeenCalledTimes(1);
    expect(workers[1].sent).toEqual([
      { type: 'speed', speed: 4 },
      { type: 'skipIdle', on: false },
      {
        type: 'open',
        url: `${FILES}/x.fb?path=recordings%2Fx.fb`,
        token: 't',
      },
    ]);
    expect(document.title).toBe('demo/x.fb - Recording - phēnix');
    expect(textOf(page.find('[role="status"]'))).toBe('Loading…');
    expect(page.find('canvas').isVisible()).toBe(false);
  });

  it('keeps playing when the skip link adds #main to the URL', async () => {
    const page = await openPage();
    page.router.afterEach(() => (document.title = 'Recording - phēnix'));
    await page.router.push(`${ROUTE}#main`);
    expect(workers).toHaveLength(1);
    expect(workers[0].terminate).not.toHaveBeenCalled();
    expect(document.title).toBe('demo/web - Recording - phēnix');
  });

  it('ends the worker when the page closes', async () => {
    const page = await openPage();
    expect(workers[0].terminate).not.toHaveBeenCalled();
    page.unmount();
    expect(workers[0].terminate).toHaveBeenCalledTimes(1);
  });

  it('starts no worker for a query that names no recording', async () => {
    const page = await openPage('/recording?exp=demo&path=../web.fb');
    expect(textOf(page.find('h1'))).toBe('No recording to play');
    expect(buttons(page)).toEqual([]);
    expect(workers).toHaveLength(0);
  });

  it.each(['DecompressionStream', 'Worker'])(
    'offers only the download in a browser without %s',
    async (missing) => {
      vi.stubGlobal(missing, undefined);
      const page = await openPage();
      expect(textOf(page)).toMatch(/This browser cannot play recordings\./);
      expect(buttons(page)).toEqual(['Download']);
      await page.find('.recording-page').trigger('keydown', { key: 'f' });
      expect(requestFullscreen).not.toHaveBeenCalled();
      expect(workers).toHaveLength(0);
    },
  );
});

describe('the top bar', () => {
  it('downloads the file under its name, with the token in the URL', async () => {
    const links = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(
      function () {
        links.push([this.getAttribute('href'), this.download]);
      },
    );
    const page = await openPage();
    await page
      .findAll('button')
      .find((button) => textOf(button) === 'Download')
      .trigger('click');
    expect(links).toEqual([
      [`${SCREEN.url}&token=t`, 'web-20260929-153012.fb'],
    ]);
  });

  it('links to the experiment for a role that may get it', async () => {
    const page = await openPage();
    // without `opener` the new tab has no session token
    expect(byLabel(page, 'Experiment demo').attributes()).toMatchObject({
      href: '/experiment/demo',
      target: '_blank',
      rel: 'opener',
    });
    page.unmount();

    rbac.allowed = denyOnly(['experiments', 'get', 'demo']);
    expect(byLabel(await openPage(), 'Experiment demo').exists()).toBe(false);
  });
});

describe('the screen', () => {
  it('shows with the first frame, and each frame is drawn at its place and answered', async () => {
    const page = await openPage();
    const canvas = page.find('canvas');
    expect(canvas.attributes('aria-label')).toBe(
      'The recorded screen of VM web',
    );
    expect(canvas.isVisible()).toBe(false);

    const setWidth = vi.spyOn(HTMLCanvasElement.prototype, 'width', 'set');
    const setHeight = vi.spyOn(HTMLCanvasElement.prototype, 'height', 'set');
    await frame();
    expect(canvas.isVisible()).toBe(true);
    expect([canvas.element.width, canvas.element.height]).toEqual([4, 2]);
    expect(sent()).toEqual([{ type: 'drawn' }]);

    // the pixels of one column
    const pixels = Uint8Array.of(1, 2, 3, 255, 4, 5, 6, 255);
    await frame({ x: 3, w: 1, pixels: pixels.buffer });
    const [image, x, y] = putImageData.mock.lastCall;
    expect([image.width, image.height, x, y]).toEqual([1, 2, 3, 0]);
    expect([...image.data]).toEqual([...pixels]);
    expect(sent()).toEqual([{ type: 'drawn' }, { type: 'drawn' }]);
    // setting the size clears the canvas
    expect(setWidth).toHaveBeenCalledTimes(1);
    expect(setHeight).toHaveBeenCalledTimes(1);

    await frame({ height: 3 });
    expect(canvas.element.height).toBe(3);
  });

  const error = (kind, reason) => ({
    state: 'error',
    time: 12_900,
    error: { kind, reason },
  });

  it.each([
    [{ state: 'loading' }, 'Pause', 'Loading…', ''],
    [{ state: 'playing' }, 'Pause', '', ''],
    [{ state: 'paused', playing: false }, 'Play', '', ''],
    [{ state: 'seeking', progress: 0.4 }, 'Pause', 'Seeking… 40%', ''],
    [
      { state: 'ended', time: 238_400 },
      'Play',
      'The recording ends at 03:58',
      '',
    ],
    [
      { state: 'ended', time: 238_400, cut: true },
      'Play',
      'The recording ends early at 03:58',
      '',
    ],
    [
      error('format', 'it holds no screen'),
      'Play',
      '',
      'This file is not a screen recording.',
    ],
    [
      error('damaged', 'the gzip data is not valid'),
      'Play',
      '',
      'The recording is damaged at 00:12: the gzip data is not valid.',
    ],
    [
      error('load', 'the server does not answer'),
      'Play',
      '',
      'Could not load the recording: the server does not answer',
    ],
  ])('shows the status %o', async (fields, button, note, problem) => {
    const page = await openPage();
    await frame();
    await status(fields);
    const alert = page.find('[role="alert"]');
    expect(textOf(page.find('[role="status"]'))).toBe(note);
    expect(alert.exists() ? textOf(alert) : '').toBe(problem);
    expect(buttons(page)[2]).toBe(button);
    expect(page.find('canvas').isVisible()).toBe(true);
  });

  it('hides the percent of a seek from a screen reader', async () => {
    const page = await openPage();
    await status({ state: 'seeking', progress: 0.4 });
    const percent = page.find('[role="status"] [aria-hidden="true"]');
    expect(textOf(percent)).toBe('40%');
  });

  it('says that the player did not start', async () => {
    const page = await openPage();
    workers[0].dispatchEvent(new Event('error'));
    await nextTick();
    expect(textOf(page.find('[role="alert"]'))).toBe(
      'Could not load the recording: the player did not start',
    );
    expect(textOf(page.find('[role="status"]'))).toBe('');
  });

  it.each(['Play', 'Restart'])(
    'starts a new player with %s after the player did not start',
    async (label) => {
      const page = await openPage();
      workers[0].dispatchEvent(new Event('error'));
      await nextTick();
      expect(workers[0].terminate).toHaveBeenCalledTimes(1);
      await keysButton(page).trigger('click');
      const note = () => textOf(page.find('.recording-keys-note'));
      expect(note()).toBe('Could not load the keys: the player did not start');

      await byLabel(page, label).trigger('click');
      expect(workers).toHaveLength(2);
      expect(workers[1].sent).toEqual([
        { type: 'speed', speed: 1 },
        { type: 'skipIdle', on: true },
        { type: 'open', ...SCREEN },
        { type: 'keys', ...KEYS },
      ]);
      expect(page.find('[role="alert"]').exists()).toBe(false);
      expect(note()).toBe('Loading…');
    },
  );

  it('keeps the player when the one of the file before it fails late', async () => {
    const page = await openPage();
    await page.router.push('/recording?exp=demo&path=recordings/x.fb');
    workers[0].dispatchEvent(new Event('error'));
    await nextTick();
    expect(workers[1].terminate).not.toHaveBeenCalled();
    expect(page.find('[role="alert"]').exists()).toBe(false);
  });
});

describe('the controls', () => {
  it('play, pause, and restart', async () => {
    const page = await openPage();
    await status();
    await byLabel(page, 'Pause').trigger('click');
    await status({ state: 'paused', playing: false });
    await byLabel(page, 'Play').trigger('click');
    await byLabel(page, 'Restart').trigger('click');
    // the worker is still in `playing` after the end, and Play starts again
    await status({ state: 'ended' });
    await byLabel(page, 'Play').trigger('click');
    expect(sent().map(({ type }) => type)).toEqual([
      'pause',
      'play',
      'restart',
      'play',
    ]);
  });

  const FOCUSED = {
    page: '.recording-page',
    'seek bar': '.recording-seek',
    button: '[aria-label="Restart"]',
    link: '[aria-label="Experiment demo"]',
    checkbox: 'input[type="checkbox"]',
    select: 'select',
  };
  const back = { type: 'step', ms: -5000 };
  const forward = { type: 'step', ms: 5000 };

  // null when the key keeps what it does in the browser
  it.each([
    [' ', 'page', {}, [{ type: 'pause' }]],
    [' ', 'seek bar', {}, [{ type: 'pause' }]],
    [' ', 'page', { repeat: true }, []],
    [' ', 'button', {}, null],
    [' ', 'link', {}, null],
    [' ', 'checkbox', {}, [{ type: 'skipIdle', on: false }]],
    [' ', 'select', {}, null],
    ['ArrowLeft', 'page', {}, [back]],
    ['ArrowLeft', 'seek bar', {}, [back]],
    ['ArrowLeft', 'page', { altKey: true }, null],
    ['ArrowRight', 'page', {}, [forward]],
    ['ArrowRight', 'seek bar', { repeat: true }, [forward]],
    ['ArrowRight', 'select', {}, null],
    ['Home', 'page', {}, [{ type: 'restart' }]],
    ['Home', 'seek bar', {}, [{ type: 'restart' }]],
    ['Home', 'page', { metaKey: true }, null],
    ['f', 'page', {}, ['full screen']],
    ['F', 'page', { shiftKey: true }, ['full screen']],
    ['f', 'button', {}, ['full screen']],
    ['f', 'page', { repeat: true }, []],
    ['f', 'page', { ctrlKey: true }, null],
    ['f', 'select', {}, null],
    ['x', 'page', {}, null],
  ])('the key "%s" on the %s with %o does %o', async (key, on, keys, does) => {
    const page = await openPage();
    await status();
    const event = new KeyboardEvent('keydown', {
      key,
      ...keys,
      bubbles: true,
      cancelable: true,
    });
    page.find(FOCUSED[on]).element.dispatchEvent(event);
    await nextTick();
    const screens = requestFullscreen.mock.calls.map(() => 'full screen');
    expect([...sent(), ...screens]).toEqual(does ?? []);
    expect(event.defaultPrevented).toBe(does !== null);
  });

  it('show the full screen of the page, and stay as they are when the browser refuses', async () => {
    const page = await openPage();
    requestFullscreen.mockRejectedValueOnce(new TypeError('refused'));
    await byLabel(page, 'Full screen').trigger('click');
    const root = page.find('.recording-page').element;
    expect(requestFullscreen.mock.contexts).toEqual([root]);

    const element = vi.fn(() => root);
    const exitFullscreen = vi.fn(() => Promise.resolve());
    Object.defineProperty(document, 'fullscreenElement', {
      get: element,
      configurable: true,
    });
    document.exitFullscreen = exitFullscreen;
    try {
      document.dispatchEvent(new Event('fullscreenchange'));
      await nextTick();
      await byLabel(page, 'Exit full screen').trigger('click');
      expect(exitFullscreen).toHaveBeenCalledTimes(1);
      element.mockReturnValue(null);
      document.dispatchEvent(new Event('fullscreenchange'));
      await nextTick();
      expect(byLabel(page, 'Full screen').exists()).toBe(true);
    } finally {
      delete document.fullscreenElement;
      delete document.exitFullscreen;
    }
  });
});

it('shows the notices of the app in its full screen, until it closes', async () => {
  const showToastOver = async (element) => {
    Object.defineProperty(document, 'fullscreenElement', {
      value: element,
      configurable: true,
    });
    document.dispatchEvent(new Event('fullscreenchange'));
    new Toast().open({ message: 'You will be signed out' });
    await flushPromises();
    return textOf(element);
  };
  const page = await openPage();
  const root = page.find('.recording-page').element;
  try {
    expect(await showToastOver(root)).toContain('You will be signed out');
    page.unmount();
    const other = document.createElement('div');
    document.body.append(other);
    expect(await showToastOver(other)).toBe('');
  } finally {
    delete document.fullscreenElement;
  }
});

describe('the seek bar', () => {
  const at = (position) => status({ time: 72_900, position });

  // moves the thumb, without letting go of it
  const dragTo = (seek, value) => {
    seek.element.value = value;
    return seek.trigger('input');
  };

  it('shows the place in the file, and seeks only when the user drops the thumb', async () => {
    const page = await openPage();
    const seek = page.find('.recording-seek');
    await at(0.27);
    expect(seek.element.value).toBe('270');
    expect(seek.attributes('aria-valuetext')).toBe('01:12, 27% of the file');

    await dragTo(seek, '350');
    await dragTo(seek, '400');
    expect(sent()).toEqual([]);
    await at(0.28);
    expect(seek.element.value).toBe('400');
    expect(seek.attributes('aria-valuetext')).toBe('01:12, 40% of the file');

    await seek.trigger('change');
    expect(sent()).toEqual([{ type: 'seek', fraction: 0.4 }]);
    expect(seek.element.value).toBe('400');
    await at(0.41);
    expect(seek.element.value).toBe('410');
  });

  it.each(['pointerup', 'pointercancel'])(
    'follows the recording again after %s without a change',
    async (event) => {
      const page = await openPage();
      const seek = page.find('.recording-seek');
      await at(0.27);
      await dragTo(seek, '400');
      await dragTo(seek, '270');
      await at(0.28);
      expect(seek.element.value).toBe('270');
      await seek.trigger(event);
      await at(0.3);
      expect(seek.element.value).toBe('300');
      expect(sent()).toEqual([]);
    },
  );
});

describe('the keys panel', () => {
  const LINES = [
    { time: 4000, text: 'admin ⏎' },
    { time: 72_000, text: '[Ctrl+C]' },
    { time: 80_500, text: 'exit ⏎' },
  ];
  const asked = () => sent().filter(({ type }) => type === 'keys');
  const note = (page) => textOf(page.find('.recording-keys-note'));

  it('asks for the keys one time, when it opens', async () => {
    const page = await openPage();
    await status();
    expect(asked()).toEqual([]);
    expect(keysButton(page).attributes('aria-expanded')).toBe('false');

    await keysButton(page).trigger('click');
    expect(asked()).toEqual([{ type: 'keys', ...KEYS }]);
    expect(keysButton(page).attributes('aria-expanded')).toBe('true');
    expect(note(page)).toBe('Loading…');

    await say('keys', { lines: LINES });
    await keysButton(page).trigger('click');
    expect(page.find('.recording-keys').exists()).toBe(false);
    await keysButton(page).trigger('click');
    expect(page.findAll('.recording-key').map(textOf)).toEqual([
      '00:04 admin ⏎',
      '01:12 [Ctrl+C]',
      '01:20 exit ⏎',
    ]);
    expect(asked()).toHaveLength(1);
  });

  it.each([
    [
      { status: 404, message: 'file not found' },
      'This recording has no keyboard recording.',
    ],
    [
      { message: 'the server does not answer' },
      'Could not load the keys: the server does not answer',
    ],
  ])('shows the error %o, and asks again when it opens', async (err, text) => {
    const page = await openPage();
    await keysButton(page).trigger('click');
    await say('keysError', err);
    expect(note(page)).toBe(text);
    await keysButton(page).trigger('click');
    expect(asked()).toHaveLength(1);
    await keysButton(page).trigger('click');
    expect(asked()).toHaveLength(2);
    expect(note(page)).toBe('Loading…');
  });

  it('says that no keys were typed', async () => {
    const page = await openPage();
    await keysButton(page).trigger('click');
    await say('keys', { lines: [] });
    expect(note(page)).toBe('No keys were typed.');
  });

  it('keeps the keys when the player fails after them', async () => {
    const page = await openPage();
    await keysButton(page).trigger('click');
    await say('keys', { lines: LINES });
    workers[0].dispatchEvent(new Event('error'));
    await nextTick();
    expect(page.findAll('.recording-key')).toHaveLength(3);
  });

  it('marks the line of the moment, scrolls to it, and seeks to a line', async () => {
    const scrolled = vi.spyOn(Element.prototype, 'scrollIntoView');
    const page = await openPage();
    await keysButton(page).trigger('click');
    await say('keys', { lines: LINES });
    const current = () => page.findAll('[aria-current="true"]').map(textOf);
    expect(current()).toEqual([]);
    expect(scrolled).not.toHaveBeenCalled();

    await status({ time: 72_000 });
    expect(current()).toEqual(['01:12 [Ctrl+C]']);
    await nextTick();
    expect(scrolled.mock.contexts.map(textOf)).toEqual(['01:12 [Ctrl+C]']);

    await page.findAll('.recording-key')[2].trigger('click');
    expect(sent().at(-1)).toEqual({ type: 'seek', time: 80_500 });
  });

  it('asks for the keys of the other file when the query changes', async () => {
    const page = await openPage();
    await keysButton(page).trigger('click');
    await say('keys', { lines: LINES });
    await page.router.push('/recording?exp=demo&path=recordings/x.fb');
    expect(asked()).toEqual([
      { type: 'keys', url: `${FILES}/x.kb?path=recordings%2Fx.kb`, token: 't' },
    ]);
    expect(note(page)).toBe('Loading…');
  });
});
