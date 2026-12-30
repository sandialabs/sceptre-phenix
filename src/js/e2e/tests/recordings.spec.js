// The VNC recordings on the experiment page without minimega: the Recordings
// tab, its upload and replay dialogs, and the VM table, with the stand-ins of
// vnc-support.js and recordings-support.js. Nothing changes the store.
const { test, expect, expectNoAxeViolations, tabTo } = require('./helpers');
const { EXP, VMS, standInExperiment } = require('./vnc-support');
const {
  fixture,
  recording,
  standInRecordings,
} = require('./recordings-support');

const LOGIN = 'recordings/login-setup.kb';
// one row in each state, and an uploaded file, whose name gives no VM
const ROWS = [
  recording('db-20260929-091000.fb', 'full'),
  recording('db-20260929-140240.fb'),
  recording('login-setup.kb'),
  recording('plc-20260929-151240.fb', 'paused'),
  recording('web-20260929-153012.fb', 'recording'),
  recording('web-20260929-153012.kb', 'recording'),
];
const REPLAYS = [
  { vm: 'db', path: LOGIN, paused: false, remainingSeconds: 70, host: '' },
  { vm: 'plc', path: LOGIN, paused: true, host: '' },
];

// Opens the page of the experiment on a tab. `stopped` gives an experiment
// that does not run.
async function openExperiment(page, tab, { stopped = false, ...options } = {}) {
  const servers = await standInExperiment(page);
  const state = await standInRecordings(page, servers, {
    files: { [LOGIN]: fixture('3.6.0.kb') },
    ...options,
  });
  if (stopped) {
    const vms = VMS.map((vm) => ({ ...vm, running: false, state: '' }));
    await page.route(
      (url) => url.pathname === `/api/v1/experiments/${EXP}`,
      (route) =>
        route.fulfill({
          json: { name: EXP, topology: 'e2e', running: false, vlans: [], vms },
        }),
    );
  }
  await page.goto(`/experiment/${EXP}?tab=${tab}`);
  return state;
}

const recordingsTab = (page) => page.locator('.experiment-recordings');
const rowOf = (page, name) =>
  recordingsTab(page).locator('tbody tr', { hasText: name });
// the checkbox of a VM in the VM table: the hidden VNC tab has one too
const selectVm = (page, name) =>
  page
    .getByRole('tabpanel', { name: 'VMs' })
    .locator('label.b-checkbox', { hasText: `Select VM ${name}` })
    .click();
const button = (scope, name) =>
  scope.getByRole('button', { name, exact: true });
const dialogOf = (page, name) => page.getByRole('dialog', { name });

// How many places (left edge and width) the buttons in each of the three
// columns of the row actions have: 1 when they are in line over the rows.
const columnPlaces = (tab) =>
  Promise.all(
    [1, 2, 3].map(async (column) => {
      const places = await tab
        .locator(`.recording-action-${column} .button`)
        .evaluateAll((buttons) =>
          buttons.map((el) => {
            const { left, width } = el.getBoundingClientRect();
            return `${Math.round(left)} ${Math.round(width)}`;
          }),
        );
      return new Set(places).size;
    }),
  );

const kb = (name, bytes = fixture('3.6.0.kb')) => ({
  name,
  mimeType: 'application/octet-stream',
  buffer: bytes,
});

// a promise, and the function that resolves it
function held() {
  let release;
  const promise = new Promise((resolve) => (release = resolve));
  return { promise, release };
}

// The boxes that reach out of the box of `outer`, and the pairs of boxes that
// overlap, as text. A box of 1 pixel is text for screen readers only.
const badBoxes = (outer, items) =>
  outer.evaluate((el, selector) => {
    const name = (item) =>
      item.getAttribute('aria-label') || item.textContent.trim().slice(0, 40);
    const edge = el.getBoundingClientRect();
    const boxes = [...el.querySelectorAll(selector)]
      .map((item) => [name(item), item.getBoundingClientRect()])
      .filter(([, box]) => box.width > 1 && box.height > 1);
    if (!boxes.length) return [`no box for ${selector}`];
    const out = boxes.filter(
      ([, box]) => box.left < edge.left - 1 || box.right > edge.right + 1,
    );
    const over = boxes.flatMap(([a, one], i) =>
      boxes
        .slice(i + 1)
        .filter(
          ([, two]) =>
            one.left < two.right - 1 &&
            two.left < one.right - 1 &&
            one.top < two.bottom - 1 &&
            two.top < one.bottom - 1,
        )
        .map(([b]) => `${a} over ${b}`),
    );
    return [...out.map(([a]) => `${a} is outside`), ...over];
  }, items);

// how far the page scrolls sideways
const sideways = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);

test('the tab records, pauses, and stops the VMs of a running experiment', async ({
  page,
}) => {
  const state = await openExperiment(page, 'recordings');
  const tab = recordingsTab(page);
  await expect(
    tab.getByText('This experiment has no recordings'),
  ).toBeVisible();

  await button(tab, 'Record all VMs').click();
  await button(page.locator('.dialog'), 'Record').click();
  await expect(tab.locator('tbody tr')).toHaveCount(4);
  await expect(page.getByRole('tab', { name: /^Recordings/ })).toContainText(
    '4 recording or paused',
  );

  const webScreen = tab.locator('tbody tr', { hasText: /web-.*\.fb/ });
  await webScreen.getByRole('button', { name: /^Pause web-/ }).click();
  await expect(webScreen).toContainText('Paused');
  await button(tab, 'Resume all').click();
  await expect(webScreen).toContainText('Recording');

  await button(tab, 'Stop all').click();
  await button(page.locator('.dialog'), 'Stop').click();
  await expect(tab.locator('.tag', { hasText: 'Stopped' })).toHaveCount(4);
  expect(state.changes).toEqual([
    'start screen+keyboard web',
    'start screen+keyboard db',
    'pause screen web',
    'resume screen+keyboard web',
    'stop screen+keyboard web',
    'stop screen+keyboard db',
  ]);
});

test('the tab of a stopped experiment lists the files with no recording buttons', async ({
  page,
}) => {
  await openExperiment(page, 'recordings', {
    stopped: true,
    recordings: ROWS.map((row) => recording(row.name)),
  });
  const tab = recordingsTab(page);
  await expect(tab.locator('tbody tr')).toHaveCount(ROWS.length);
  await expect(button(tab, 'Upload')).toBeVisible();
  await expect(
    tab.getByRole('button', { name: /^(Record|Pause|Resume|Stop|Replay)/ }),
  ).toHaveCount(0);
  // Download and Delete are in line, also in the row of a keyboard recording,
  // which has no button before them
  await expect(rowOf(page, 'login-setup.kb').locator('.button')).toHaveCount(2);
  expect(await columnPlaces(tab)).toEqual([1, 1, 1]);
  // the player opens in a window of its own, with the session of this one
  const play = tab.getByRole('link', { name: 'Play web-20260929-153012.fb' });
  await expect(play).toHaveAttribute('target', '_blank');
  await expect(play).toHaveAttribute('rel', 'opener');
});

test(
  'the upload dialog takes files from the keyboard alone',
  { tag: '@cross-browser' },
  async ({ page }) => {
    const second = held();
    const state = await openExperiment(page, 'recordings', {
      beforeUpload: (name) =>
        name.endsWith('.kb') ? second.promise : undefined,
    });
    const upload = recordingsTab(page).getByRole('button', { name: /^Upload/ });
    await upload.focus();
    await page.keyboard.press('Enter');
    const dialog = dialogOf(page, 'Upload a Recording');
    await expect(dialog).toBeVisible();

    await tabTo(page, dialog.locator('input[type="file"]'));
    const [chooser] = await Promise.all([
      page.waitForEvent('filechooser'),
      page.keyboard.press('Enter'),
    ]);
    await chooser.setFiles([
      kb('hmi walkthrough.fb', fixture('3.6.0.fb')),
      kb('hmi walkthrough.kb', Buffer.alloc(fixture('3.6.0.fb').length)),
      kb('notes.txt'),
    ]);
    const files = dialog.getByRole('listitem');
    await expect(files).toHaveCount(3);

    await tabTo(page, dialog.getByRole('combobox', { name: 'VM (optional)' }));
    await page.keyboard.press('d');
    await expect(files.first()).toContainText(/Saves as db-\d{8}-\d{6}\.fb/);
    await tabTo(page, button(dialog, 'Upload 2 files'));
    await page.keyboard.press('Enter');

    // one file after the other, and closing the dialog stops nothing
    await expect(files.first()).toContainText('Uploaded');
    await expect(files.nth(1)).toContainText('Uploading');
    await expect(dialog.locator(':focus')).toHaveText('Close');
    await page.keyboard.press('Enter');
    await expect(dialog).toBeHidden();
    await expect(upload).toHaveText(/Uploading \d+%/);
    await expect(upload).toBeFocused();
    second.release();
    await expect(rowOf(page, '.kb')).toContainText('db');
    await expect(upload).toHaveText('Upload');
    const [first, last] = state.changes;
    expect(first).toMatch(/^upload db-\d{8}-\d{6}\.fb$/);
    expect(last).toBe(first.replace(/fb$/, 'kb'));
  },
);

test('the replay dialog starts a recording on the VMs that the user checks', async ({
  page,
}) => {
  const state = await openExperiment(page, 'recordings', {
    recordings: [recording('login-setup.kb')],
  });
  await rowOf(page, 'login-setup.kb')
    .getByRole('button', { name: 'Replay login-setup.kb' })
    .click();
  const dialog = page.locator('.replay-card');
  await expect(dialog.getByRole('status')).toHaveText(
    '4 s of input · 54 events',
  );
  await expect(dialog.locator('.replay-vm[disabled]')).toHaveText([
    /historian.*not running/,
    /plc.*not running/,
  ]);
  await button(dialog, 'Select all').click();
  await button(dialog, 'Replay on 2 VMs').click();
  await expect(dialog).toHaveCount(0);
  const replays = page.getByRole('group', { name: 'Replays' });
  await expect(replays).toContainText(/db\s*01:(10|0\d) left/);
  await button(replays, 'Pause the replay on db').click();
  await expect(replays).toContainText(/db\s*paused/);
  await button(replays, 'Stop the replay on web').click();
  await expect(replays).not.toContainText('web');
  expect(state.changes).toEqual([
    `start replay db ${LOGIN}`,
    `start replay web ${LOGIN}`,
    'pause replay db',
    'stop replay web',
  ]);
});

// Chromium keeps the error of a script that did not load, and sends no second
// request for its URL.
for (const [name, code, card] of [
  // neither the script nor the styles
  ['Upload', /\/assets\/UploadModal-/, '.upload-card'],
  ['Replay login-setup.kb', /\/assets\/ReplayModal-[^/]*\.js/, '.replay-card'],
]) {
  test(
    `${name} opens its dialog on the next click when the code did not load`,
    { tag: '@cross-browser' },
    async ({ page, issues }) => {
      await openExperiment(page, 'recordings', {
        recordings: [recording('login-setup.kb')],
      });
      const opener = button(recordingsTab(page), name);
      await expect(opener).toBeVisible();
      await page.route(code, (route) => route.abort());
      await opener.focus();
      await page.keyboard.press('Enter');
      const notices = page.locator('.notices [role="alert"]');
      await expect(notices).toHaveText(/Could not load the dialog\. Try again/);
      await expect(opener).toBeFocused();
      const dialog = page.locator(card);
      await expect(dialog).toHaveCount(0);

      await page.unroute(code);
      await page.keyboard.press('Enter');
      await expect(dialog).toBeVisible();
      await expect(dialog.locator('.modal-card-body')).toHaveCSS(
        'display',
        'flex',
      );
      await expect(notices).toHaveCount(1);
      await page.keyboard.press('Escape');
      await expect(dialog).toBeHidden();
      await expect(opener).toBeFocused();

      // the requests that the test aborted
      const other = issues.filter(({ loc }) => !code.test(loc));
      issues.splice(0, issues.length, ...other);
    },
  );
}

test('the VM table records one VM from its row and the selected VMs from the toolbar', async ({
  page,
}) => {
  const state = await openExperiment(page, 'vms');
  const row = (name) =>
    page.locator('.b-table tbody tr').filter({
      has: page.getByRole('button', { name, exact: true }),
    });
  const mark = (name) => row(name).locator('.recording-mark');
  await button(row('web'), 'Record').click();
  await expect(mark('web')).toHaveAccessibleName(
    /^Recording the screen and the keyboard, started /,
  );
  await expect(button(row('web'), 'Pause recording')).toBeVisible();
  // the button that was pressed keeps the focus with its new name
  await expect(button(row('web'), 'Stop recording')).toBeFocused();

  for (const name of ['web', 'db']) {
    await selectVm(page, name);
  }
  // the menu of the selected VMs, from the keyboard alone
  const toolbar = page.locator('.vm-selection-toolbar');
  await button(toolbar, 'Recording of selected VMs').press('Enter');
  await toolbar
    .getByRole('menuitem', { name: 'Pause recording of selected VMs' })
    .press('Enter');
  await expect(mark('web')).toHaveAccessibleName('Recording paused');
  await expect(
    page.getByText('The db VM is not being recorded.'),
  ).toBeVisible();
  expect(state.changes).toEqual([
    'start screen+keyboard web',
    'pause screen+keyboard web',
  ]);
});

test('the Recording menu is one Tab stop, and shows why an item with the focus is greyed out', async ({
  page,
}) => {
  const reason = 'requires minimega 3.6.0 or later; the head node runs 3.4.0';
  await openExperiment(page, 'vms', {
    support: { available: true, pause: false, pauseReason: reason },
  });
  await selectVm(page, 'web');
  const toolbar = page.locator('.vm-selection-toolbar');
  await button(toolbar, 'Modify state of selected VMs').focus();
  await page.keyboard.press('Tab');
  await expect(button(toolbar, 'Recording of selected VMs')).toBeFocused();
  await page.keyboard.press('Enter');
  await toolbar
    .getByRole('menuitem', { name: 'Pause recording of selected VMs' })
    .focus();
  const tip = page.locator('.tooltip-content:visible', {
    hasText: `Cannot pause recording: ${reason}`,
  });
  await expect(tip).toBeVisible();
  // in front of the page, as when the pointer is over the item: Buefy keeps
  // a closed tooltip of the page body behind the page
  await expect(tip.locator('xpath=../..')).toHaveCSS('z-index', '99');
});

test.describe('layout', () => {
  for (const width of [1280, 1600]) {
    test(`nothing overlaps on the experiment page at ${width} pixels`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await openExperiment(page, 'vms', { recordings: ROWS });
      await expect(page.locator('.recording-mark').first()).toBeVisible();
      const experimentPage = page.locator('body');
      const controls =
        '.b-tabs > nav.tabs li, .exp-toolbar button, .exp-toolbar input[type="text"]';
      expect(await badBoxes(experimentPage, controls)).toEqual([]);
      // the count has a gap before it, which the tab takes out of its left
      // padding: the count stays inside the room that the toolbar leaves
      const spaces = await page
        .locator('.b-tabs > nav.tabs a', {
          has: page.locator('.recordings-count'),
        })
        .evaluate((tab) => [
          getComputedStyle(tab.querySelector('.recordings-count')).marginLeft,
          getComputedStyle(tab).paddingLeft,
          getComputedStyle(tab).paddingRight,
        ]);
      expect(spaces).toEqual(['6px', '10px', '16px']);

      await selectVm(page, 'web');
      await expect(page.locator('.vm-selection-toolbar')).toBeVisible();
      expect(await badBoxes(experimentPage, controls)).toEqual([]);

      await page.getByRole('tab', { name: /^Recordings/ }).click();
      const tab = recordingsTab(page);
      await expect(tab.locator('tbody tr')).toHaveCount(ROWS.length);
      expect(
        await badBoxes(tab, '.recordings-bar button, tbody .button'),
      ).toEqual([]);
      // Play and Replay, and Stop and Delete, have one size and one place
      expect(await columnPlaces(tab)).toEqual([1, 1, 1]);
      expect(await badBoxes(experimentPage, controls)).toEqual([]);
      expect(await sideways(page)).toBeLessThanOrEqual(0);
    });
  }

  test('nothing overlaps on the page of a stopped experiment at 1280 pixels', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await openExperiment(page, 'vms', { stopped: true });
    await expect(page.getByRole('tab', { name: 'Recordings' })).toBeVisible();
    expect(
      await badBoxes(
        page.locator('body'),
        '.b-tabs > nav.tabs li, .exp-toolbar button, .exp-toolbar input[type="text"]',
      ),
    ).toEqual([]);
  });

  test('the reason of a greyed button at the right edge stays in the window', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await openExperiment(page, 'recordings', {
      recordings: ROWS,
      support: {
        available: true,
        pause: false,
        pauseReason:
          'requires minimega 3.6.0 or later; the head node runs 3.4.0',
      },
    });
    const pause = rowOf(page, 'web-20260929-153012.fb').getByRole('button', {
      name: /^Pause/,
    });
    await pause.hover();
    const tip = page.locator('.tooltip-content').filter({
      hasText: 'Cannot pause: requires minimega 3.6.0',
      visible: true,
    });
    await expect(tip).toBeVisible();
    const [box, at] = [await tip.boundingBox(), await pause.boundingBox()];
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(1280);
    expect(box.x + box.width).toBeLessThanOrEqual(at.x + 1);
  });

  test('the dialogs fit a window of 800 by 600 pixels, with long file names', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 800, height: 600 });
    const long = `${'a-very-long-name-'.repeat(14)}.kb`;
    await openExperiment(page, 'recordings', { recordings: [recording(long)] });

    await recordingsTab(page).getByRole('button', { name: 'Upload' }).click();
    const upload = dialogOf(page, 'Upload a Recording');
    await upload
      .locator('input[type="file"]')
      .setInputFiles([kb(`b${long}`), kb('notes.txt')]);
    await expect(upload.getByRole('listitem')).toHaveCount(2);
    const parts = '.upload-line > *, footer button';
    expect(await badBoxes(upload.locator('.modal-card'), parts)).toEqual([]);
    await expect(button(upload, 'Upload 1 file')).toBeInViewport({ ratio: 1 });
    await button(upload, 'Cancel').click();

    await recordingsTab(page)
      .getByRole('button', { name: /^Replay/ })
      .click();
    const replay = page.locator('.replay-card');
    await expect(replay.locator('.replay-vm')).toHaveCount(VMS.length);
    expect(
      await badBoxes(replay, 'select, .replay-tools > *, footer button'),
    ).toEqual([]);
    await expect(button(replay, 'Cancel')).toBeInViewport({ ratio: 1 });
  });
});

test.describe('axe scans of the recordings', () => {
  test(
    'the Recordings tab, with a row in each state',
    { tag: '@axe' },
    async ({ page }) => {
      await openExperiment(page, 'recordings', {
        recordings: ROWS,
        playbacks: REPLAYS,
      });
      await expect(page.getByRole('group', { name: 'Replays' })).toBeVisible();
      await expectNoAxeViolations(page, 'recordings-tab');
    },
  );

  test(
    'the Recordings tab with a minimega that cannot record',
    { tag: '@axe' },
    async ({ page }) => {
      const reason =
        'requires minimega 3.4.0 or later; the head node runs 3.3.0';
      await openExperiment(page, 'recordings', {
        support: {
          available: false,
          reason,
          pause: false,
          pauseReason: reason,
        },
      });
      await expect(
        page.getByText('VNC recordings are not available.'),
      ).toBeVisible();
      await expectNoAxeViolations(page, 'recordings-tab-unavailable');
    },
  );

  test(
    'the Recordings tab of a stopped experiment',
    { tag: '@axe' },
    async ({ page }) => {
      await openExperiment(page, 'recordings', {
        stopped: true,
        recordings: [
          recording('db-20260929-140240.fb'),
          recording('login-setup.kb'),
        ],
      });
      await expect(recordingsTab(page).locator('tbody tr')).toHaveCount(2);
      await expectNoAxeViolations(page, 'recordings-tab-stopped');
    },
  );

  test(
    'the upload dialog in its four states',
    { tag: '@axe' },
    async ({ page }) => {
      const second = held();
      await openExperiment(page, 'recordings', {
        recordings: [recording('login-setup.kb')],
        beforeUpload: (name) =>
          name.endsWith('.kb') ? second.promise : undefined,
      });
      await button(recordingsTab(page), 'Upload').click();
      const dialog = dialogOf(page, 'Upload a Recording');
      await expect(dialog).toBeVisible();
      await expectNoAxeViolations(page, 'upload-empty');

      await dialog
        .locator('input[type="file"]')
        .setInputFiles([
          kb('hmi-walkthrough.fb', fixture('3.6.0.fb')),
          kb('hmi-walkthrough.kb'),
          kb('login-setup.kb'),
          kb('my recording.kb'),
          kb('notes.fb'),
          kb('notes.txt'),
        ]);
      await expect(dialog.getByText('Refused')).toHaveCount(4);
      await expectNoAxeViolations(page, 'upload-files');

      await button(dialog, 'Upload 2 files').click();
      await expect(dialog.getByRole('progressbar')).toBeVisible();
      await expectNoAxeViolations(page, 'upload-running');

      second.release();
      await expect(dialog.getByText('2 of 6 files uploaded.')).toBeVisible();
      await expectNoAxeViolations(page, 'upload-done');
    },
  );

  test('the replay dialog', { tag: '@axe' }, async ({ page }) => {
    await openExperiment(page, 'recordings', { recordings: ROWS });
    await rowOf(page, 'login-setup.kb')
      .getByRole('button', { name: /^Replay/ })
      .click();
    const dialog = page.locator('.replay-card');
    await button(dialog, 'Select all').click();
    await expect(button(dialog, 'Replay on 2 VMs')).toBeVisible();
    await expectNoAxeViolations(page, 'replay-dialog');
  });

  test(
    'the VM table with marks and the buttons of the selected VMs',
    { tag: '@axe' },
    async ({ page }) => {
      await openExperiment(page, 'vms', { recordings: ROWS });
      await expect(page.locator('.recording-mark')).toHaveCount(2);
      await selectVm(page, 'web');
      const toolbar = page.locator('.vm-selection-toolbar');
      await expect(toolbar).toBeVisible();
      await expectNoAxeViolations(page, 'recordings-vm-table');

      await button(toolbar, 'Recording of selected VMs').click();
      await expect(
        toolbar.getByRole('menu', { name: 'Recording of selected VMs' }),
      ).toBeVisible();
      await expectNoAxeViolations(
        page,
        'recordings-vm-menu',
        '.vm-recording-menu',
      );
    },
  );
});
