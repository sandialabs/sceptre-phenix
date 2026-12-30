// The State of Health graph against the real backend: the seeded, stopped
// experiment of seed.js, whose two VMs share one VLAN. The cards, the
// keyboard path to a VM's card, Find a node, the layouts and the SVG export.
const fs = require('node:fs/promises');
const { attachCapture, fatalOf } = require('./helpers');
const { test, expect } = require('./seed');

const LAYOUTS = [
  'Force',
  'Radial tree',
  'Layered',
  'VLAN groups',
  'ELK layered',
];

// the name button of a VM's card
const nameButton = (page, vm) =>
  page.getByRole('button', {
    name: new RegExp(`^${vm}, .*Open State of Health details$`),
  });

// the State of Health window of a VM
const vmCard = (page, vm) =>
  page
    .locator('.soh-vm-card')
    .filter({ has: page.getByRole('heading', { name: vm, exact: true }) });

// Resolves once the graph is drawn and no layout moves its nodes.
async function settled(page) {
  await expect(page.locator('.soh-layout-hint')).not.toHaveText(
    'Computing layout…',
    { timeout: 20000 },
  );
  await expect(page.locator('.soh-flow.is-relayout')).toHaveCount(0);
}

// Opens the graph of the seeded experiment, with its page errors captured.
async function openGraph(page, seed) {
  const issues = [];
  attachCapture(page, issues);
  await page.goto(`/soh/${seed.experiment}`);
  await expect(page.locator('.soh-flow-node')).toHaveCount(2, {
    timeout: 20000,
  });
  await settled(page);
  return issues;
}

// The pairs of cards and VLAN pills whose boxes on the screen overlap.
async function overlaps(page) {
  const boxes = await page
    .locator('.soh-flow-node, .soh-vlan-node')
    .evaluateAll((els) =>
      els.map((el) => {
        const r = el.getBoundingClientRect();
        return { name: el.textContent.trim().slice(0, 20), r: r.toJSON() };
      }),
    );
  const found = [];
  for (let i = 0; i < boxes.length; i++) {
    for (let j = i + 1; j < boxes.length; j++) {
      const [a, b] = [boxes[i].r, boxes[j].r];
      if (
        a.left < b.right - 0.5 &&
        b.left < a.right - 0.5 &&
        a.top < b.bottom - 0.5 &&
        b.top < a.bottom - 0.5
      ) {
        found.push(`${boxes[i].name} / ${boxes[j].name}`);
      }
    }
  }
  return found;
}

test('goes back to the State of Health overview', async ({ page, seed }) => {
  await openGraph(page, seed);
  await page.getByRole('link', { name: 'Back to State of Health' }).click();
  await expect(page).toHaveURL(/\/soh$/);
});

test('shows a card for each VM with its name and state, and the VLAN', async ({
  page,
  seed,
}) => {
  const issues = await openGraph(page, seed);
  const graph = page.getByRole('group', {
    name: `Topology graph for experiment ${seed.experiment}`,
  });
  for (const vm of ['host-00', 'host-01']) {
    const card = graph.locator('.soh-flow-node').filter({ hasText: vm });
    // the experiment is stopped, which every card says in text
    await expect(card).toContainText('Experiment stopped');
    await expect(nameButton(page, vm)).toBeVisible();
  }
  await expect(graph.locator('.soh-vlan-node')).toContainText('EXP-1');
  expect(fatalOf(issues)).toEqual([]);
});

test('Tab reaches a VM name, Enter opens its card, Escape gives focus back', async ({
  page,
  seed,
}) => {
  await openGraph(page, seed);
  await page.locator('.soh-find input').focus();
  let name = '';
  for (let i = 0; i < 20 && !name; i++) {
    await page.keyboard.press('Tab');
    name = await page.evaluate(() =>
      document.activeElement?.classList.contains('soh-flow-node-name')
        ? document.activeElement.textContent.trim()
        : '',
    );
  }
  expect(name, 'a card name button takes focus').toMatch(/^host-0[01]$/);
  const button = nameButton(page, name);

  await page.keyboard.press('Enter');
  const card = vmCard(page, name);
  await expect(card).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(card).toHaveCount(0);
  await expect(button).toBeFocused();
});

test('a click on a card opens its VM card', async ({ page, seed }) => {
  await openGraph(page, seed);
  await page
    .locator('.soh-flow-node')
    .filter({ hasText: 'host-01' })
    .locator('.soh-flow-node-row')
    .click();
  await expect(vmCard(page, 'host-01')).toBeVisible();
  await page.locator('.soh-vm-card .soh-vm-close').click();
  await expect(nameButton(page, 'host-01')).toBeFocused();
});

test('Find a node rings the node and focuses its name', async ({
  page,
  seed,
}) => {
  await openGraph(page, seed);
  const find = page.getByRole('textbox', { name: 'Find a node' });
  await find.fill('host-01');
  await page
    .locator('.soh-find .dropdown-item', { hasText: 'host-01' })
    .click();
  await expect(page.locator('.soh-flow-node.is-highlighted')).toContainText(
    'host-01',
  );
  await expect(nameButton(page, 'host-01')).toBeFocused();
  await find.focus();
  await page.keyboard.press('Escape');
  await expect(page.locator('.soh-flow-node.is-highlighted')).toHaveCount(0);
});

test('draws every layout with no card or VLAN over another', async ({
  page,
  seed,
}) => {
  await openGraph(page, seed);
  for (const layout of LAYOUTS) {
    await page.locator(`.soh-layout-seg [aria-label="${layout}"]`).click();
    await settled(page);
    await expect(page.locator('.soh-flow-node')).toHaveCount(2);
    expect(await overlaps(page), layout).toEqual([]);
  }
});

test('downloads an SVG of the graph with every VM', async ({ page, seed }) => {
  await openGraph(page, seed);
  await page.getByRole('button', { name: 'Download' }).click();
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    page.getByRole('menuitem', { name: /SVG/ }).click(),
  ]);
  expect(download.suggestedFilename()).toMatch(
    new RegExp(`^${seed.experiment}-soh-\\w+-\\d{8}-\\d{6}\\.svg$`),
  );
  const svg = await fs.readFile(await download.path(), 'utf8');
  expect(svg).toContain(`>State of Health: ${seed.experiment}<`);
  for (const vm of ['host-00', 'host-01']) expect(svg).toContain(`>${vm}<`);
  expect(svg).toContain('<g class="soh-vlan">');
  expect(svg).not.toContain('foreignObject');
});

test('draws Simple round nodes in every layout with no node over another, and downloads them', async ({
  page,
  seed,
}) => {
  await openGraph(page, seed);
  await page.locator('.soh-mode-seg [aria-label="Simple"]').click();
  await expect(page.locator('.soh-simple-node')).toHaveCount(3, {
    timeout: 20000,
  });
  await settled(page);
  const nodes = () =>
    page
      .locator('.soh-simple-node')
      .evaluateAll((els) =>
        els.map((el) => el.getBoundingClientRect().toJSON()),
      );
  for (const layout of LAYOUTS) {
    await page.locator(`.soh-layout-seg [aria-label="${layout}"]`).click();
    await settled(page);
    const boxes = await nodes();
    for (let i = 0; i < boxes.length; i++) {
      for (let j = i + 1; j < boxes.length; j++) {
        const [a, b] = [boxes[i], boxes[j]];
        const apart =
          a.right <= b.left + 0.5 ||
          b.right <= a.left + 0.5 ||
          a.bottom <= b.top + 0.5 ||
          b.bottom <= a.top + 0.5;
        expect(apart, `${layout}: nodes ${i} and ${j}`).toBe(true);
      }
    }
  }
  // the experiment is stopped: each VM's circle shows its image
  for (const vm of ['host-00', 'host-01']) {
    await expect(nameButton(page, vm)).toBeVisible();
    const image = nameButton(page, vm).locator('.soh-simple-node-circle img');
    await expect(image).toBeVisible();
    await expect(image).toHaveAttribute('src', /.+/);
  }

  await page.getByRole('button', { name: 'Download' }).click();
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    page.getByRole('menuitem', { name: /SVG/ }).click(),
  ]);
  const svg = await fs.readFile(await download.path(), 'utf8');
  expect(svg.match(/<g class="soh-simple">/g)).toHaveLength(2);
  expect(svg).toContain('<g class="soh-simple-vlan">');
  expect(svg).not.toContain('<g class="soh-card">');
});
