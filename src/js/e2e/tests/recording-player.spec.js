// The player of a screen recording (/recording), with a recording that the
// recorder of minimega made (src/js/test/fixtures/recordings). Its screen has
// 64 by 48 pixels, 80 by 60 from 3.2 s, and 72 by 40 from 3.7 s to its end at
// 4.3 s. Nothing changes the store.
const { test, expect, expectNoAxeViolations, tabTo } = require('./helpers');
const { EXP, standInExperiment } = require('./vnc-support');
const { fixture, standInRecordings } = require('./recordings-support');

const PATH = 'recordings/web-20260929-153012';
const playerUrl = (path) =>
  `/recording?exp=${EXP}&path=${encodeURIComponent(path)}`;

// Opens the player on a file, whose bytes are `screen`.
async function openPlayer(page, screen = fixture('3.6.0.fb')) {
  const servers = await standInExperiment(page);
  await standInRecordings(page, servers, {
    files: { [`${PATH}.fb`]: screen, [`${PATH}.kb`]: fixture('3.6.0.kb') },
  });
  await page.goto(playerUrl(`${PATH}.fb`));
}

const stage = (page) =>
  page.getByRole('img', { name: 'The recorded screen of VM web' });
const control = (page, name) => page.getByRole('button', { name, exact: true });
// the size of the screen that the player shows
const expectScreen = async (page, width, height) => {
  await expect(stage(page)).toHaveJSProperty('width', width);
  await expect(stage(page)).toHaveJSProperty('height', height);
};

test(
  'the player plays, seeks, and shows the keys from the keyboard alone',
  { tag: '@cross-browser' },
  async ({ page }) => {
    await openPlayer(page);
    await expect(page).toHaveTitle(/^e2e-vnc\/web - Recording/);
    await expectScreen(page, 64, 48);

    // no click first: the page has the focus
    await page.keyboard.press('Space');
    await expect(control(page, 'Play')).toBeVisible();
    await page.keyboard.press('ArrowRight');
    await expect(page.getByText('The recording ends at 00:04')).toBeVisible();
    await expectScreen(page, 72, 40);

    // a step back from the end plays on from there
    await page.keyboard.press('ArrowLeft');
    await expect(control(page, 'Pause')).toBeVisible();
    await expectScreen(page, 64, 48);
    await page.keyboard.press('Space');
    await expect(control(page, 'Play')).toBeVisible();

    await tabTo(page, control(page, 'Keys'));
    await page.keyboard.press('Enter');
    const lines = page
      .getByRole('region', { name: 'Keys' })
      .getByRole('button');
    await expect(lines).toHaveText([
      /^\s*00:00\s*admin ⏎/,
      /^\s*00:00\s*Pw1\[Backspace ×2\]! ⏎/,
      /^\s*00:03\s*\[Ctrl\+Alt\+Del\]/,
      /^\s*00:03\s*\[Win\+R\]/,
      /^\s*00:03\s*\[Win\]/,
      /^\s*00:03\s*ls ⏎/,
    ]);
    await tabTo(page, lines.nth(2));
    await page.keyboard.press('Enter');
    await expect(lines.nth(2)).toHaveAttribute('aria-current', 'true');
    await expectScreen(page, 80, 60);
    await expect(page.locator('.recording-clock')).toHaveText('00:03');

    await page.keyboard.press('Home');
    await expect(page.locator('.recording-clock')).toHaveText('00:00');
    await expectScreen(page, 64, 48);
    await expect(control(page, 'Play')).toBeVisible();
  },
);

test('the player fits its window with the keys open', async ({ page }) => {
  await page.setViewportSize({ width: 800, height: 450 });
  await openPlayer(page);
  await expectScreen(page, 64, 48);
  await control(page, 'Keys').click();
  await expect(page.locator('.recording-key').first()).toBeVisible();
  const { width, height } = await page.evaluate(() => ({
    width: document.documentElement.scrollWidth - window.innerWidth,
    height: document.documentElement.scrollHeight - window.innerHeight,
  }));
  expect(width, 'the page scrolls sideways').toBeLessThanOrEqual(0);
  expect(height, 'the page scrolls down').toBeLessThanOrEqual(0);
  await expect(control(page, 'Full screen')).toBeInViewport({ ratio: 1 });
});

test('axe scans of the player', { tag: '@axe' }, async ({ page }) => {
  await openPlayer(page);
  await expectScreen(page, 64, 48);
  await page.keyboard.press('Space');
  await control(page, 'Keys').click();
  await page.locator('.recording-key').nth(2).click();
  await expect(page.locator('.recording-key[aria-current]')).toHaveCount(1);
  await expectNoAxeViolations(page, 'recording-player-keys');

  await page.keyboard.press('ArrowRight');
  await expect(page.getByText('The recording ends at 00:04')).toBeVisible();
  await expectNoAxeViolations(page, 'recording-player-end');
});

test(
  'axe scan of the player with a file that is not a recording',
  { tag: '@axe' },
  async ({ page }) => {
    await openPlayer(page, fixture('3.6.0.kb'));
    await expect(page.locator('.recording-note.is-shown')).toHaveText(
      'This file is not a screen recording.',
    );
    await expectNoAxeViolations(page, 'recording-player-error');
  },
);
