// The VNC console page and the live tiles without minimega (T39, T40), with
// the stand-in experiment and RFB servers of vnc-support.js.
const { test, expect, expectNoAxeViolations, tabTo } = require('./helpers');
const {
  EXP,
  WIDTH,
  HEIGHT,
  COLORS,
  VMS,
  SET_PIXEL_FORMAT,
  SET_ENCODINGS,
  UPDATE_REQUEST,
  standInExperiment,
} = require('./vnc-support');
const {
  fixture,
  recording,
  standInRecordings,
} = require('./recordings-support');

const consoleOf = (page, vm) =>
  page.getByRole('application', {
    name: `Console of VM ${vm} in experiment ${EXP}`,
  });

const paneOf = (page, n, vm) =>
  page.getByRole('region', { name: `Pane ${n}: ${vm}` });

// The RGBA color at the center of the canvas of a console.
const centerColor = (canvas) =>
  canvas.evaluate((c) =>
    Array.from(
      c
        .getContext('2d')
        .getImageData(Math.floor(c.width / 2), Math.floor(c.height / 2), 1, 1)
        .data,
    ),
  );

async function expectDrawn(canvas, vm) {
  await expect(canvas).toHaveJSProperty('width', WIDTH);
  await expect(canvas).toHaveJSProperty('height', HEIGHT);
  await expect.poll(() => centerColor(canvas)).toEqual([...COLORS[vm], 255]);
}

const consoleUrl = (...vms) =>
  `/vnc?${vms.map((vm) => `vm=${EXP}/${vm}`).join('&')}`;

// turns the pane headers of split view off, in the View panel
async function hidePaneHeaders(page) {
  await page
    .getByRole('group', { name: 'Console controls' })
    .getByRole('button', { name: 'View', exact: true })
    .click();
  await page.locator('label.b-checkbox', { hasText: 'Pane headers' }).click();
  await page.keyboard.press('Escape');
  await expect(page.locator('.vnc-pane-header')).toHaveCount(0);
}

test.describe('the VNC console page', () => {
  test(
    'draws the screen of a VM between its banners',
    { tag: ['@vnc', '@cross-browser'] },
    async ({ page }) => {
      const servers = await standInExperiment(page);
      await page.goto(consoleUrl('web'));

      await expectDrawn(consoleOf(page, 'web').locator('canvas'), 'web');
      await expect(
        page.getByRole('button', { name: /Connected/ }).first(),
      ).toBeVisible();
      await expect(page.getByText(`EXP: ${EXP} - VM: web`)).toHaveCount(2);
      expect(servers.of('web')).toHaveLength(1);
      expect(servers.of('web')[0].types.slice(0, 3)).toEqual([
        SET_PIXEL_FORMAT,
        SET_ENCODINGS,
        UPDATE_REQUEST,
      ]);
    },
  );

  test(
    'lays out split panes and keeps their connections when the layout changes',
    { tag: ['@vnc', '@cross-browser'] },
    async ({ page }) => {
      const servers = await standInExperiment(page);
      await page.goto(consoleUrl('web', 'db'));

      const first = paneOf(page, 1, 'web');
      const second = paneOf(page, 2, 'db');
      await expectDrawn(consoleOf(page, 'web').locator('canvas'), 'web');
      await expectDrawn(consoleOf(page, 'db').locator('canvas'), 'db');

      // two VMs open in two columns
      const layout = page.getByRole('group', { name: 'Layout' });
      await expect(
        layout.getByRole('button', { name: 'Two columns' }),
      ).toHaveAttribute('aria-pressed', 'true');
      let [a, b] = [await first.boundingBox(), await second.boundingBox()];
      expect(b.x).toBeGreaterThanOrEqual(a.x + a.width - 1);
      expect(Math.abs(b.y - a.y)).toBeLessThan(2);

      await layout.getByRole('button', { name: 'Two rows' }).click();
      await expect(page).toHaveURL(/[?&]layout=rows(&|$)/);
      await expect
        .poll(async () => {
          [a, b] = [await first.boundingBox(), await second.boundingBox()];
          return b.y >= a.y + a.height - 1 && Math.abs(b.x - a.x) < 2;
        })
        .toBe(true);

      await layout
        .getByRole('button', { name: 'One large pane and two stacked' })
        .click();
      await expect(page.getByText('Empty pane')).toHaveCount(1);
      await layout.getByRole('button', { name: 'Grid of four' }).click();
      await expect(page.getByText('Empty pane')).toHaveCount(2);
      await expect(
        layout.getByRole('button', { name: 'One pane' }),
      ).toHaveAttribute('aria-disabled', 'true');

      // the panes moved, but each VM kept its one connection
      await expectDrawn(consoleOf(page, 'web').locator('canvas'), 'web');
      await expectDrawn(consoleOf(page, 'db').locator('canvas'), 'db');
      expect(servers.of('web')).toHaveLength(1);
      expect(servers.of('db')).toHaveLength(1);
    },
  );

  test(
    'moves the keyboard to another pane and out of the console with Ctrl+]',
    { tag: ['@vnc', '@cross-browser'] },
    async ({ page }) => {
      const servers = await standInExperiment(page);
      await page.goto(consoleUrl('web', 'db'));
      const web = consoleOf(page, 'web').locator('canvas');
      const db = consoleOf(page, 'db').locator('canvas');
      await expectDrawn(web, 'web');
      await expectDrawn(db, 'db');
      const keyboardTag = (n, vm) => paneOf(page, n, vm).getByText('Keyboard');

      await web.click();
      await expect(keyboardTag(1, 'web')).toBeVisible();
      await page.keyboard.press('a');
      await expect.poll(() => servers.keysymsOf('web')).toContain(0x61);

      // Ctrl+] then 2 gives the keyboard to pane 2
      await page.keyboard.press('Control+BracketRight');
      await page.keyboard.press('Digit2');
      await expect(keyboardTag(2, 'db')).toBeVisible();
      await expect(keyboardTag(1, 'web')).toHaveCount(0);
      await page.keyboard.press('b');
      await expect.poll(() => servers.keysymsOf('db')).toContain(0x62);

      // Ctrl+] then Tab leaves the console for the top bar
      await page.keyboard.press('Control+BracketRight');
      await page.keyboard.press('Tab');
      await expect(
        page.getByRole('group', { name: 'Console controls' }).locator(':focus'),
      ).toHaveCount(1);
      await expect(keyboardTag(2, 'db')).toHaveCount(0);

      // a key typed on each console after the chords shows that every key
      // sent before it has arrived: the chord keys never reached a VM
      await db.click();
      await page.keyboard.press('c');
      await expect.poll(() => servers.keysymsOf('db')).toContain(0x63);
      await web.click();
      await page.keyboard.press('d');
      await expect.poll(() => servers.keysymsOf('web')).toContain(0x64);
      const chordKeys = [0x5d, 0x32, 0xff09];
      for (const vm of ['web', 'db']) {
        expect(
          servers.keysymsOf(vm).filter((k) => chordKeys.includes(k)),
          `chord keys sent to ${vm}`,
        ).toEqual([]);
      }
    },
  );
});

test.describe('recordings and replays on the VNC console page', () => {
  const LOGIN = 'recordings/login-setup.kb';
  const WEB = [
    recording('web-20260929-153012.fb', 'recording'),
    recording('web-20260929-153012.kb', 'recording'),
  ];
  const REPLAY = { vm: 'web', path: LOGIN, paused: false, host: 'compute-1' };

  async function openConsole(page, vms, options = {}) {
    const servers = await standInExperiment(page);
    const state = await standInRecordings(page, servers, {
      files: { [LOGIN]: fixture('3.6.0.kb') },
      ...options,
    });
    await page.goto(consoleUrl(...vms));
    for (const vm of vms) {
      await expectDrawn(consoleOf(page, vm).locator('canvas'), vm);
    }
    return { servers, state };
  }
  const bar = (page) => page.getByRole('group', { name: 'Console controls' });
  const barButton = (page, name) =>
    bar(page)
      .getByRole('group', { name: 'VM actions' })
      .getByRole('button', { name, exact: true });

  test(
    'record, pause, and stop from the keyboard alone',
    { tag: ['@vnc', '@cross-browser'] },
    async ({ page }) => {
      const { state } = await openConsole(page, ['web']);
      const tag = page.locator('.vnc-rec-tag');
      // presses the focused button, which then takes the name `next`
      const press = async (name, next) => {
        await expect(barButton(page, name)).toBeFocused();
        await page.keyboard.press('Enter');
        await expect(barButton(page, next)).toBeFocused();
      };
      await consoleOf(page, 'web').locator('canvas').click();
      await page.keyboard.press('Control+BracketRight');
      await page.keyboard.press('Tab');
      await tabTo(page, barButton(page, 'Record'));

      await press('Record', 'Stop recording');
      await expect(tag).toHaveText(/REC\s*\d\d:\d\d/);
      await page.keyboard.press('Shift+Tab');
      await press('Pause recording', 'Resume recording');
      await expect(tag).toHaveText(/REC\s*paused/);
      await press('Resume recording', 'Pause recording');
      await expect(tag).toHaveText(/REC\s*\d\d:\d\d/);
      await page.keyboard.press('Tab');
      await press('Stop recording', 'Record');
      await expect(tag).toHaveCount(0);
      expect(state.changes).toEqual(
        ['start', 'pause', 'resume', 'stop'].map(
          (action) => `${action} screen+keyboard web`,
        ),
      );
    },
  );

  test(
    'the Actions menu records one type, and opens the replay dialog',
    { tag: '@vnc' },
    async ({ page }) => {
      const { state } = await openConsole(page, ['web'], {
        recordings: [recording('login-setup.kb')],
      });
      const menu = page.getByRole('menu', { name: 'VM actions' });
      const item = async (name) => {
        await page.locator('.vnc-actions-trigger').click();
        await menu.getByRole('menuitem', { name, exact: true }).click();
      };
      await item('Record screen');
      await expect(page.locator('.vnc-rec-tag')).toBeVisible();
      await item('Stop screen recording');
      await expect(page.locator('.vnc-rec-tag')).toHaveCount(0);

      await item('Replay a recording…');
      const dialog = page.locator('.replay-card');
      await expect(menu).toBeHidden();
      await dialog.getByRole('button', { name: 'Replay on 1 VM' }).click();
      const tag = page.locator('.vnc-replay-tag');
      await expect(tag).toHaveText(/REPLAY\s*01:(10|0\d) left/);
      await tag.click();
      const panel = page.getByRole('dialog', { name: 'Replay' });
      await panel.getByRole('button', { name: 'Pause' }).click();
      await expect(tag).toHaveText(/REPLAY\s*paused/);
      await panel.getByRole('button', { name: 'Stop' }).click();
      await expect(tag).toHaveCount(0);
      expect(state.changes).toEqual([
        'start screen web',
        'stop screen web',
        `start replay web ${LOGIN}`,
        'pause replay web',
        'stop replay web',
      ]);
    },
  );

  test(
    'the tags have a gap after their icon, and the panel opens under its tag',
    { tag: '@vnc' },
    async ({ page }) => {
      await page.setViewportSize({ width: 1280, height: 720 });
      await openConsole(page, ['web'], {
        recordings: WEB,
        playbacks: [{ ...REPLAY, remainingSeconds: 70 }],
      });
      for (const name of ['.vnc-rec-tag', '.vnc-replay-tag']) {
        const gap = await page.locator(name).evaluate((el) => {
          const text = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
          while (text.nextNode() && !text.currentNode.data.trim());
          const range = document.createRange();
          range.selectNodeContents(text.currentNode);
          const icon = el.querySelector('svg, i').getBoundingClientRect();
          return range.getBoundingClientRect().left - icon.right;
        });
        expect(gap, `gap after the icon of ${name}`).toBeGreaterThanOrEqual(3);
      }
      const tag = page.locator('.vnc-replay-tag');
      await tag.click();
      const panel = page.locator('#vnc-panel-replay');
      await expect(panel).toBeInViewport({ ratio: 1 });
      const [above, below] = [
        await tag.boundingBox(),
        await panel.boundingBox(),
      ];
      expect(below.y).toBeGreaterThanOrEqual(above.y + above.height - 1);
      expect(below.x).toBeLessThan(above.x + above.width);
      expect(below.x + below.width).toBeGreaterThan(above.x);
    },
  );

  test(
    'the REC tag shows over the screen while the toolbar is hidden, and takes no click',
    { tag: '@vnc' },
    async ({ page }) => {
      const { servers } = await openConsole(page, ['web'], { recordings: WEB });
      const overlay = paneOf(page, 1, 'web').locator('.vnc-rec-overlay');
      const tags = page.locator('.vnc-rec-tag').filter({ visible: true });
      const hide = page.getByRole('button', { name: 'Hide toolbar' });
      const show = page.getByRole('button', { name: 'Show toolbar' });
      await expect(tags).toHaveCount(1);
      await expect(overlay).toHaveCount(0);
      await hide.click();
      await expect(overlay).toHaveText(/^\s*REC\s*$/);
      await expect(tags).toHaveCount(1);

      // a pane in the shape of the screen has no empty space under the tag
      const { width, height } = page.viewportSize();
      const area = await page.locator('.vnc-pane-screen').boundingBox();
      await page.setViewportSize({
        width: Math.ceil(800 + width - area.width),
        height: Math.ceil(600 + height - area.height),
      });
      const canvas = consoleOf(page, 'web').locator('canvas');
      await expect
        .poll(async () => Math.round((await canvas.boundingBox()).width))
        .toBe(800);
      const [tag, screen] = [
        await overlay.boundingBox(),
        await canvas.boundingBox(),
      ];
      expect(tag.x).toBeGreaterThan(screen.x);
      expect(tag.y).toBeGreaterThan(screen.y);
      const [web] = servers.of('web');
      expect(web.presses).toBe(0);
      await page.mouse.click(tag.x + tag.width / 2, tag.y + tag.height / 2);
      await expect.poll(() => web.presses).toBe(1);

      await show.click();
      await expect(overlay).toHaveCount(0);
      // not a click: the tooltip under the mouse covers the button
      await barButton(page, 'Pause recording').press('Enter');
      await hide.click();
      await expect(overlay).toHaveText(/^\s*REC paused\s*$/);
      await expect(tags).toHaveCount(1);
    },
  );

  test(
    'each pane shows its REC tag over its screen while the pane headers are off',
    { tag: '@vnc' },
    async ({ page }) => {
      await openConsole(page, ['web', 'db'], {
        recordings: [
          recording('web-20260929-153012.fb', 'recording'),
          recording('db-20260929-153012.fb', 'paused'),
        ],
      });
      const tags = page.locator('.vnc-rec-tag').filter({ visible: true });
      const overlay = (n, vm) =>
        paneOf(page, n, vm).locator('.vnc-pane-screen .vnc-rec-overlay');
      await expect(tags).toHaveCount(2);
      await expect(page.locator('.vnc-rec-overlay')).toHaveCount(0);
      await hidePaneHeaders(page);
      await expect(overlay(1, 'web')).toHaveText(/^\s*REC\s*$/);
      await expect(overlay(2, 'db')).toHaveText(/^\s*REC paused\s*$/);
      await expect(tags).toHaveCount(2);
    },
  );
});

// Opens the details window of web, which records, on the experiment page.
async function openRecordedDetails(page) {
  const servers = await standInExperiment(page);
  await standInRecordings(page, servers, {
    recordings: [recording('web-20260929-153012.kb', 'recording')],
  });
  await page.goto(`/experiment/${EXP}?vm=web`);
  await expectDrawn(consoleOf(page, 'web').locator('canvas'), 'web');
  const card = page.locator('.vm-card');
  return { servers, card, tag: card.locator('.vnc-rec-overlay') };
}

test(
  'the VM details window shows the REC tag over the screen, before and after Take control',
  { tag: '@vnc' },
  async ({ page }) => {
    const { servers, card, tag } = await openRecordedDetails(page);
    await expect(tag).toHaveText(/^\s*REC\s*$/);
    const [at, screen] = [
      await tag.boundingBox(),
      await card.locator('.vnc-preview-screen').boundingBox(),
    ];
    expect(at.x - screen.x).toBeCloseTo(8, 0);
    expect(at.y - screen.y).toBeCloseTo(8, 0);
    // a click on the tag goes to the link under it, which opens the console
    const under = await tag.evaluate((el) => {
      const { x, y, width, height } = el.getBoundingClientRect();
      return document.elementFromPoint(x + width / 2, y + height / 2).className;
    });
    expect(under).toBe('vnc-preview-link');

    await card.getByRole('button', { name: 'Take control' }).click();
    await page.keyboard.press('a');
    await expect.poll(() => servers.keysymsOf('web')).toContain(0x61);
    await expect(tag).toHaveText(/^\s*REC\s*$/);
  },
);

test.describe('the live tiles of the VNC tab', () => {
  test(
    'show the running and paused VMs live and send no input to them',
    { tag: ['@vnc', '@cross-browser'] },
    async ({ page }) => {
      const servers = await standInExperiment(page);
      await page.goto(`/experiment/${EXP}?tab=vnc`);

      const tiles = page.locator('.vnc-tile');
      await expect(tiles).toHaveCount(VMS.length);
      const live = page.locator('.vnc-tile.is-live');
      await expect(live).toHaveCount(3);
      for (const vm of ['web', 'db', 'plc']) {
        const canvas = page
          .getByRole('application', {
            name: `Live screen of VM ${vm} in experiment ${EXP}`,
          })
          .locator('canvas');
        await expectDrawn(canvas, vm);
      }
      // the shut down VM has no screen and no tag
      await expect(page.locator('.vnc-tile-tag')).toHaveText([
        'LIVE',
        'LIVE',
        'PAUSED',
      ]);

      // the pointer and keys of a user, and the same events sent straight
      // to each canvas, where a console that is not view only takes them
      for (let i = 0; i < 3; i++) {
        await live.nth(i).hover();
        await page.mouse.wheel(0, 40);
      }
      for (let i = 0; i < 3; i++) {
        await live
          .nth(i)
          .locator('canvas')
          .evaluate((c) => {
            const box = c.getBoundingClientRect();
            const at = {
              clientX: box.x + 10,
              clientY: box.y + 10,
              bubbles: true,
            };
            c.dispatchEvent(new MouseEvent('mousemove', at));
            c.dispatchEvent(new MouseEvent('mousedown', at));
            // noVNC takes the mouse until a mouseup on its capture element
            const capture = document.getElementById('noVNC_mouse_capture_elem');
            (capture ?? c).dispatchEvent(new MouseEvent('mouseup', at));
            c.dispatchEvent(new WheelEvent('wheel', { ...at, deltaY: 40 }));
            for (const type of ['keydown', 'keyup']) {
              c.dispatchEvent(
                new KeyboardEvent(type, {
                  key: 'x',
                  code: 'KeyX',
                  bubbles: true,
                }),
              );
            }
          });
      }
      await page.keyboard.press('x');

      // A screen update makes each tile ask for the next one. Its request
      // comes after any input the tile sent, so then no input can still come.
      const tileConnections = servers.connections.filter((c) =>
        ['web', 'db', 'plc'].includes(c.vm),
      );
      expect(tileConnections).toHaveLength(3);
      for (const conn of tileConnections) conn.sendUpdate();
      await expect
        .poll(() =>
          tileConnections.every((c) =>
            c.types.slice(c.pushed).includes(UPDATE_REQUEST),
          ),
        )
        .toBe(true);
      for (const conn of tileConnections) {
        expect(
          [...new Set(conn.types)].sort(),
          `message types from the tile of ${conn.vm}`,
        ).toEqual([SET_PIXEL_FORMAT, SET_ENCODINGS, UPDATE_REQUEST]);
      }
    },
  );
});

test.describe('axe scans of the VNC console', () => {
  test(
    'the console page, alone and split, and the VNC tab',
    { tag: ['@axe', '@vnc'] },
    async ({ page }) => {
      await standInExperiment(page);

      await page.goto(consoleUrl('web'));
      await expectDrawn(consoleOf(page, 'web').locator('canvas'), 'web');
      await expectNoAxeViolations(page, 'vnc-single');

      await page.goto(`${consoleUrl('web', 'db')}&layout=grid`);
      await expectDrawn(consoleOf(page, 'web').locator('canvas'), 'web');
      await expectDrawn(consoleOf(page, 'db').locator('canvas'), 'db');
      await expectNoAxeViolations(page, 'vnc-split');

      await page.goto(`/experiment/${EXP}?tab=vnc`);
      await expect(page.locator('.vnc-tile.is-live')).toHaveCount(3);
      await expectNoAxeViolations(page, 'vnc-tab');
    },
  );

  test(
    'the console page with recordings and a replay',
    { tag: ['@axe', '@vnc'] },
    async ({ page }) => {
      const servers = await standInExperiment(page);
      await standInRecordings(page, servers, {
        recordings: [
          recording('web-20260929-153012.fb', 'recording'),
          recording('db-20260929-153012.fb', 'paused'),
        ],
        playbacks: [
          {
            vm: 'web',
            path: 'recordings/login-setup.kb',
            paused: false,
            remainingSeconds: 70,
            host: 'compute-1',
          },
        ],
      });
      await page.goto(consoleUrl('web'));
      await expect(page.locator('.vnc-rec-tag')).toBeVisible();
      await page.locator('.vnc-replay-tag').click();
      await expect(page.locator('#vnc-panel-replay')).toBeVisible();
      await expectNoAxeViolations(page, 'vnc-recording-replay');

      await page.goto(consoleUrl('web', 'db'));
      await expect(page.locator('.vnc-rec-tag')).toHaveText([
        /^\s*REC\s*$/,
        /REC\s*paused/,
      ]);
      await expectNoAxeViolations(page, 'vnc-recording-split');

      await hidePaneHeaders(page);
      await expect(page.locator('.vnc-rec-overlay')).toHaveCount(2);
      await expectNoAxeViolations(page, 'vnc-recording-overlay');
    },
  );

  test(
    'the VM details window of a VM that records',
    { tag: ['@axe', '@vnc'] },
    async ({ page }) => {
      const { tag } = await openRecordedDetails(page);
      await expect(tag).toBeVisible();
      await expectNoAxeViolations(page, 'vnc-recording-details');
    },
  );
});
