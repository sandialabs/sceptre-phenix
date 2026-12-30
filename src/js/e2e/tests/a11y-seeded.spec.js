// Accessibility scans of the views, modals and editors that only render with
// data. Each test seeds its own topology, scenario, stopped experiment and
// user through the REST API (no minimega needed, see seed.js), scans with the
// same axe policy as routes.spec.js, and deletes what it created.
const {
  attachCapture,
  fatalOf,
  gotoSeeded,
  expectNoAxeViolations,
  animationsDone,
  motionOffenders,
} = require('./helpers');
const { test, expect } = require('./seed');

// Opens `path`, waits for `ready`, and returns the console and page errors.
async function open(page, path, ready) {
  const issues = [];
  attachCapture(page, issues);
  await gotoSeeded(page, path);
  // Each route's page loader disables this button until its first load ends.
  await expect(
    page.getByRole('button', { name: /^Refresh this page's data/ }),
  ).toBeEnabled({ timeout: 20000 });
  await animationsDone(page);
  expect(new URL(page.url()).pathname, 'route should not redirect').toBe(path);
  if (ready) {
    await expect(ready(page)).toBeVisible({ timeout: 20000 });
  }
  return issues;
}

async function scan(page, issues, label) {
  await animationsDone(page);
  const fatal = fatalOf(issues);
  expect.soft(fatal, JSON.stringify(fatal, null, 2)).toHaveLength(0);
  await expectNoAxeViolations(page, label);
}

// Above ten users the table pages; show every row so the seeded one is there.
async function showAllUsers(page) {
  await expect(page.locator('table tbody tr').first()).toBeVisible();
  const paginate = page.getByRole('checkbox', { name: 'Paginate' });
  if ((await paginate.count()) > 0 && (await paginate.isChecked())) {
    await page.getByText('Paginate', { exact: true }).click();
  }
}

// Filters the configs table to one name and opens that config's viewer.
async function openConfigViewer(page, kind, name) {
  await page.getByPlaceholder('Find a Config').fill(name);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: `View ${kind} ${name}` }).click();
  const viewer = page.getByRole('dialog', { name: `${kind}/${name}` });
  await expect(viewer).toBeVisible();
  return viewer;
}

async function openConfigEditor(page, seed) {
  const viewer = await openConfigViewer(page, 'Topology', seed.topology);
  await viewer.getByTestId('viewer-edit').click();
  await expect(page.locator('.ace_editor')).toBeVisible({ timeout: 20000 });
  await expect(page.locator('.ace_content')).toContainText(seed.topology, {
    timeout: 20000,
  });
}

const pages = [
  { path: () => '/experiments', ready: (p) => p.locator('tbody tr').first() },
  {
    path: (s) => `/experiment/${s.experiment}`,
    ready: (p) => p.getByText('host-00', { exact: true }).first(),
  },
  {
    path: (s) => `/soh/${s.experiment}`,
    ready: (p) => p.locator('.soh-flow-node').first(),
  },
  { path: (s) => `/scorch/${s.experiment}` },
  { path: () => '/configs/', ready: (p) => p.locator('tbody tr').first() },
  { path: () => '/users', ready: (p) => p.locator('tbody tr').first() },
  { path: () => '/settings' },
];

for (const { path, ready } of pages) {
  const label = path({ experiment: '<name>' });
  test(`seeded ${label}`, { tag: '@axe' }, async ({ page, seed }) => {
    const issues = await open(page, path(seed), ready);
    await scan(page, issues, label);
  });
}

test('seeded SOH VM card', { tag: '@axe' }, async ({ page, seed }) => {
  const issues = await open(page, `/soh/${seed.experiment}`, (p) =>
    p.locator('.soh-flow-node').first(),
  );
  await page
    .getByRole('button', { name: /^host-00, .*Open State of Health details$/ })
    .click();
  const card = page.locator('.soh-vm-card');
  await expect(card.getByRole('heading', { name: 'host-00' })).toBeVisible();
  // the configured file shows once the VM's detail has loaded
  await expect(card.getByText('/etc/hosts').first()).toBeVisible();
  await scan(page, issues, 'SOH VM card');
});

test('seeded config viewer', { tag: '@axe' }, async ({ page, seed }) => {
  const issues = await open(page, '/configs/', (p) =>
    p.locator('tbody tr').first(),
  );
  await openConfigViewer(page, 'Topology', seed.topology);
  await scan(page, issues, 'config viewer');
});

test('seeded config editor', { tag: '@axe' }, async ({ page, seed }) => {
  const issues = await open(page, '/configs/', (p) =>
    p.locator('tbody tr').first(),
  );
  await openConfigEditor(page, seed);
  await scan(page, issues, 'config editor');
});

test(
  'experiment create modal, topology chosen',
  { tag: '@axe' },
  async ({ page, seed }) => {
    const issues = await open(page, '/experiments');
    await page.getByRole('button', { name: 'Create a new experiment' }).click();
    const modal = page.locator('.modal.is-active');
    await expect(
      modal.getByText('Create a New Experiment', { exact: true }),
    ).toBeVisible();
    await modal.locator('select').first().selectOption(seed.topology);
    await expect(
      modal.locator('option', { hasText: seed.scenario }),
    ).toHaveCount(1);
    await scan(page, issues, 'experiment create modal');

    // Advanced Options open, with a custom annotation in each list
    await modal.getByRole('button', { name: 'Advanced Options' }).click();
    for (const name of ['Annotations for Every VM', 'Experiment Annotations']) {
      const list = modal.getByRole('group', { name });
      await list.getByRole('button', { name: 'Add annotation' }).click();
      await page.getByRole('menuitem', { name: /Custom annotation/ }).click();
      await list
        .getByRole('textbox', { name: / key$/ })
        .last()
        .fill('e2e/note');
      await list.getByRole('textbox', { name: 'e2e/note value' }).fill('a11y');
    }
    await scan(page, issues, 'experiment create modal, advanced options');
  },
);

test('user create modal', { tag: '@axe' }, async ({ page }) => {
  const issues = await open(page, '/users');
  await page.getByRole('button', { name: 'Create a new user' }).click();
  await expect(
    page.getByText('Create a New User', { exact: true }),
  ).toBeVisible();
  await scan(page, issues, 'user create modal');
});

test('user edit modal', { tag: '@axe' }, async ({ page, seed }) => {
  const issues = await open(page, '/users');
  await showAllUsers(page);
  await page.getByRole('button', { name: `Edit user ${seed.user}` }).click();
  await expect(
    page.getByText(`User ${seed.user}`, { exact: true }),
  ).toBeVisible();
  await scan(page, issues, 'user edit modal');
});

// WCAG 2.1.2: the Ace editor must let the keyboard leave. With keyboard
// accessibility on, Enter starts typing and Escape stops, so Tab moves on.
test('config editor does not trap the keyboard', async ({ page, seed }) => {
  await open(page, '/configs/', (p) => p.locator('tbody tr').first());
  await openConfigEditor(page, seed);
  const editor = page.locator('.ace_editor');
  const scroller = editor.locator('.ace_scroller');
  const outside = () =>
    page.evaluate(() => !document.activeElement.closest('.ace_editor'));

  await scroller.focus();
  await page.keyboard.press('Enter');
  await expect(editor.locator('textarea.ace_text-input')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(scroller).toBeFocused();
  await page.keyboard.press('Tab');
  expect(await outside(), 'Tab moves focus out of the editor').toBe(true);

  // Backward: Shift+Tab passes the gutter, the editor's other tab stop.
  await scroller.focus();
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Shift+Tab');
  expect(await outside(), 'Shift+Tab moves focus out of the editor').toBe(true);
});

// WCAG 2.3.3: with prefers-reduced-motion: reduce, nothing animates or
// transitions for longer than 0.01s.
test.describe('reduced motion', () => {
  test.use({ reducedMotion: 'reduce' });

  const views = [
    { label: '/experiments', path: () => '/experiments' },
    {
      label: '/experiments, create modal',
      path: () => '/experiments',
      act: (p) =>
        p.getByRole('button', { name: 'Create a new experiment' }).click(),
    },
    { label: '/experiment/<name>', path: (s) => `/experiment/${s.experiment}` },
    { label: '/configs/', path: () => '/configs/' },
    { label: '/users', path: () => '/users' },
  ];

  for (const { label, path, act } of views) {
    test(label, async ({ page, seed }) => {
      await open(page, path(seed));
      if (act) {
        await act(page);
        await expect(page.locator('.modal.is-active')).toBeVisible();
      }
      const offenders = await motionOffenders(page);
      expect(offenders, 'motion longer than 0.01s').toEqual([]);
    });
  }
});
