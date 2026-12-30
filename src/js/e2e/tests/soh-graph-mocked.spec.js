// The State of Health graph of big generated experiments, with the server's
// answers stood in by page.route (fixtures/sohGraph.js): rendering only the
// cards in view, compact cards, group boxes that follow a drag, positions
// kept across a reload, the viewport buttons, custom styles, the run's bar,
// Find a node, the Simple node display and axe scans. It writes nothing to
// the store.
const {
  animationsDone,
  attachCapture,
  expectNoAxeViolations,
  fatalOf,
  isChromium,
} = require('./helpers');
const { test, expect } = require('@playwright/test');
const {
  STYLED,
  sohNetwork,
  sohVmDetail,
  vmName,
} = require('../fixtures/sohGraph');

// Names no real experiment has, so the routes below answer every request
// of the page for it.
const SMALL = 'sohmock-40';
const BIG = 'sohmock-400';
const NETWORKS = {
  [SMALL]: sohNetwork({ vms: 40, running: true }),
  [BIG]: sohNetwork({ vms: 400 }),
};

// Stands in for GET experiments/{name}/soh, its VM details and its VLANs.
// A test may set counts.change, which gives the network that the next GET
// .../soh answers.
async function standIn(page) {
  const counts = { soh: 0, change: null };
  await page.route(
    (url) => /\/api\/v1\/experiments\/sohmock-\d+\//.test(url.pathname),
    (route) => {
      const url = new URL(route.request().url());
      const [, name, rest] =
        /\/api\/v1\/experiments\/([^/]+)\/(.*)$/.exec(url.pathname) ?? [];
      const network = NETWORKS[name];
      if (!network || route.request().method() !== 'GET') {
        return route.fulfill({ status: 404, json: { message: 'not found' } });
      }
      if (rest === 'soh') {
        counts.soh += 1;
        return route.fulfill({ json: counts.change?.(network) ?? network });
      }
      const vm = /^soh\/vms\/([^/]+)$/.exec(rest);
      if (vm) {
        const detail = sohVmDetail(network, decodeURIComponent(vm[1]));
        return detail
          ? route.fulfill({ json: detail })
          : route.fulfill({ status: 404, json: { message: 'not found' } });
      }
      if (rest === 'vlans') {
        return route.fulfill({
          json: {
            experiment: {
              aliases: ['VLAN-1', 'VLAN-2', 'VLAN-3', 'VLAN-4'].map(
                (alias, i) => ({ alias, live: 101 + i }),
              ),
            },
          },
        });
      }
      return route.fulfill({ status: 404, json: { message: 'not found' } });
    },
  );
  return counts;
}

// The viewport transform of the graph, as Vue Flow sets it.
const transform = (page) =>
  page
    .locator('.vue-flow__transformationpane')
    .evaluate((el) => el.style.transform);

// Opens the graph of a generated experiment, with this layout chosen, once
// it is drawn and fitted. With reduced motion the view moves at once, so each
// zoom step starts where the one before ended.
async function openGraph(page, name, layout = 'groups') {
  const issues = [];
  attachCapture(page, issues);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const counts = await standIn(page);
  await page.addInitScript((id) => {
    localStorage.setItem('phenix.soh.graphLayout', id);
  }, layout);
  await page.goto(`/soh/${name}`);
  await expect(page.locator('.soh-flow-node').first()).toBeVisible({
    timeout: 20000,
  });
  await expect(page.locator('.soh-layout-hint')).not.toHaveText(
    'Computing layout…',
    { timeout: 20000 },
  );
  await expect(page.locator('.soh-flow.is-relayout')).toHaveCount(0);
  return { issues, counts };
}

const barButton = (page, name) =>
  page.locator('.soh-graph-bar-end').getByRole('button', { name });

// Picks a VM with Find a node.
async function find(page, vm) {
  await page.getByRole('textbox', { name: 'Find a node' }).fill(vm);
  await page
    .locator('.soh-find .dropdown-item')
    .filter({ hasText: new RegExp(`^\\s*${vm}\\s*$`) })
    .click();
}

// Gives a node's name the focus from the keyboard, so that it shows its
// :focus-visible tip; a focus() after a click does not.
async function keyboardFocus(page, button) {
  await button.focus();
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Tab');
  await expect(button).toBeFocused();
}

const nameButton = (page, vm) =>
  page.getByRole('button', {
    name: new RegExp(`^${vm}, .*Open State of Health details$`),
  });

test('renders only the cards in view of a 400 VM graph, and fits it whole', async ({
  page,
}) => {
  const { issues } = await openGraph(page, BIG, 'force');
  const fitted = await transform(page);
  // zoomed in on one VM, most cards are out of view
  await find(page, vmName(200));
  await expect(nameButton(page, vmName(200))).toBeFocused();
  const shown = await page.locator('.soh-flow-node').count();
  expect(shown).toBeGreaterThan(0);
  expect(shown).toBeLessThan(400);
  // Fit works from the model, also for cards it never measured
  await barButton(page, 'Fit').click();
  await expect.poll(() => transform(page)).toBe(fitted);
  expect(fatalOf(issues)).toEqual([]);
});

test('shows compact cards below zoom 0.55', async ({ page }) => {
  await openGraph(page, SMALL);
  await find(page, vmName(5));
  const card = page.locator('.soh-flow-node').filter({ hasText: vmName(5) });
  await expect(card).not.toHaveClass(/is-compact/);
  await expect(card.locator('.soh-flow-node-tally')).toBeVisible();
  // each step zooms out by 1.2: from 1 to below 0.55 in four
  for (let i = 0; i < 4; i++) await barButton(page, 'Zoom out').click();
  await expect(card).toHaveClass(/is-compact/);
  await expect(card.locator('.soh-flow-node-tally')).toHaveCount(0);
  await expect(card.locator('.soh-flow-node-badge')).toBeVisible();
});

test('moves the group box of a card that is dragged, and keeps the place on a reload', async ({
  page,
}) => {
  const { counts } = await openGraph(page, SMALL);
  const card = page.locator('.vue-flow__node-sohVm').filter({
    hasText: vmName(9),
  });
  const groups = () =>
    page
      .locator('.vue-flow__node-sohGroup')
      .evaluateAll((els) =>
        els.map((el) => JSON.stringify(el.getBoundingClientRect())),
      );
  const before = await groups();
  const box = await card.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height - 8);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 160, box.y + box.height + 120, {
    steps: 10,
  });
  await page.mouse.up();
  // with reduced motion, the drag still ends with 0.01ms transitions
  await animationsDone(page);
  expect(await groups()).not.toEqual(before);
  // the drag opened no card
  await expect(page.locator('.soh-vm-card')).toHaveCount(0);

  // the reload stops the VM, with the same nodes and edges: the card shows
  // the new status once the page has applied it
  const dragged = await card.boundingBox();
  const status = card.locator('.soh-flow-node-status');
  await expect(status).toHaveText('Running');
  counts.change = (network) => ({
    ...network,
    nodes: network.nodes.map((n) =>
      n.label === vmName(9) ? { ...n, status: 'notrunning' } : n,
    ),
  });
  const refresh = page.getByRole('button', { name: 'Refresh Network' });
  await refresh.click();
  await expect(status).toHaveText('Not running');
  await expect(refresh).toBeEnabled();
  await expect(page.locator('.soh-layout-hint')).not.toHaveText(
    'Computing layout…',
  );
  await expect(page.locator('.soh-flow.is-relayout')).toHaveCount(0);
  expect(await card.boundingBox()).toEqual(dragged);
});

test('Fit, Zoom in and Zoom out change the view', async ({ page }) => {
  await openGraph(page, SMALL);
  const fitted = await transform(page);
  await barButton(page, 'Zoom in').click();
  await expect.poll(() => transform(page)).not.toBe(fitted);
  const zoomed = await transform(page);
  await barButton(page, 'Zoom out').click();
  await expect.poll(() => transform(page)).not.toBe(zoomed);
  await barButton(page, 'Fit').click();
  await expect.poll(() => transform(page)).toBe(fitted);
});

test('fits the view again when the graph changes size, until the user zooms', async ({
  page,
}) => {
  await openGraph(page, SMALL);
  const fitted = await transform(page);
  await page.setViewportSize({ width: 1200, height: 800 });
  await expect.poll(() => transform(page)).not.toBe(fitted);
  await barButton(page, 'Fit').click();
  const refitted = await transform(page);

  const pane = await page.locator('.vue-flow__pane').boundingBox();
  await page.mouse.move(pane.x + pane.width / 2, pane.y + pane.height / 2);
  await page.mouse.wheel(0, -200);
  await expect.poll(() => transform(page)).not.toBe(refitted);
  const zoomed = await transform(page);
  await page.setViewportSize({ width: 1600, height: 900 });
  await animationsDone(page);
  expect(await transform(page)).toBe(zoomed);
});

// Zooms one step in with the wheel at the middle of the graph; resolves to
// the new view.
async function wheelZoom(page) {
  const before = await transform(page);
  const pane = await page.locator('.vue-flow__pane').boundingBox();
  await page.mouse.move(pane.x + pane.width / 2, pane.y + pane.height / 2);
  await page.mouse.wheel(0, -200);
  await expect.poll(() => transform(page)).not.toBe(before);
  await animationsDone(page);
  return transform(page);
}

// Expects the view to leave `before` and to be the one that Fit gives.
async function expectFitted(page, before) {
  await expect.poll(() => transform(page)).not.toBe(before);
  await animationsDone(page);
  const view = await transform(page);
  await barButton(page, 'Fit').click();
  await animationsDone(page);
  expect(await transform(page)).toBe(view);
}

test('keeps the zoom of the user on a reload with another VM, and fits a layout or filter picked', async ({
  page,
}) => {
  const { counts } = await openGraph(page, SMALL);
  const cards = page.locator('.soh-flow-node');
  await expect(cards).toHaveCount(40);
  const drawn = async () => {
    await expect(page.locator('.soh-layout-hint')).not.toHaveText(
      'Computing layout…',
      { timeout: 20000 },
    );
    await expect(page.locator('.soh-flow.is-relayout')).toHaveCount(0);
  };

  // a VM that is new to the graph lays it out again, and the view stays
  let zoomed = await wheelZoom(page);
  counts.change = (network) => ({
    ...network,
    nodes: [
      ...network.nodes,
      { ...network.nodes[1], id: 900, label: 'late-vm' },
    ],
    edges: [
      ...network.edges,
      { ...network.edges.at(-1), id: 900, source: 900 },
    ],
  });
  await page.getByRole('button', { name: 'Refresh Network' }).click();
  await expect(cards).toHaveCount(41);
  await drawn();
  await animationsDone(page);
  expect(await transform(page)).toBe(zoomed);

  await page.locator('.soh-layout-seg [aria-label="Layered"]').click();
  await drawn();
  await expectFitted(page, zoomed);

  zoomed = await wheelZoom(page);
  counts.change = (network) => ({
    ...network,
    nodes: network.nodes.filter((n) => n.status !== 'running'),
  });
  await page
    .locator('.soh-filter')
    .getByText('Not running', { exact: true })
    .click();
  await expect(cards).not.toHaveCount(41);
  await drawn();
  await expectFitted(page, zoomed);
});

test('draws every card in view after a new layout of a 400 VM graph', async ({
  page,
}) => {
  await openGraph(page, BIG, 'force');
  // most cards are out of view, and so not rendered, when the layout changes
  await find(page, vmName(200));
  await expect(nameButton(page, vmName(200))).toBeFocused();
  const cards = page.locator('.soh-flow-node');
  await expect.poll(() => cards.count()).toBeLessThan(400);
  await page.locator('.soh-layout-seg [aria-label="Layered"]').click();
  await expect(page.locator('.soh-layout-hint')).toHaveText(
    'Top-down tiers (dagre)',
    { timeout: 20000 },
  );
  // the whole graph is fitted in view
  await expect(cards).toHaveCount(400);
});

for (const [display, vlan] of [
  ['Detailed', '.vue-flow__node-sohVlan'],
  ['Simple', '.vue-flow__node-sohSimpleVlan .soh-simple-node-circle'],
]) {
  test(`a click on a VLAN of the ${display} display opens no VM card`, async ({
    page,
  }) => {
    await openGraph(page, SMALL);
    if (display === 'Simple') await pickNodes(page, display);
    await page.locator(vlan).first().click();
    // a card open over the graph would hold this click
    await nameButton(page, vmName(1)).click();
    await expect(
      page
        .locator('.soh-vm-card')
        .getByRole('heading', { name: vmName(1), exact: true }),
    ).toBeVisible();
    await expect(page.locator('.soh-vm-card')).toHaveCount(1);
  });
}

test('draws a VM with its custom style', async ({ page }) => {
  await openGraph(page, SMALL);
  const card = page.locator('.soh-flow-node').filter({ hasText: vmName(3) });
  const style = await card.evaluate((el) => {
    const s = getComputedStyle(el);
    return {
      border: s.borderTopColor,
      dash: s.borderTopStyle,
      accent: getComputedStyle(el, '::before').backgroundColor,
    };
  });
  const rgb = (hex) =>
    `rgb(${[1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)).join(', ')})`;
  expect(style).toEqual({
    border: rgb(STYLED.stroke),
    dash: 'dashed',
    accent: rgb(STYLED.fill),
  });
});

test('shows the bar of a run in progress next to its button', async ({
  page,
}) => {
  await openGraph(page, SMALL);
  const bar = page.locator('.soh-actions .exp-progress');
  await expect(bar).toBeVisible();
  await expect(bar).toContainText('Files');
  await expect(bar.getByRole('progressbar')).toHaveAccessibleName(
    `Progress of the State of Health checks of experiment ${SMALL}`,
  );
  await expect(
    page
      .locator('.soh-actions')
      .getByRole('button', { name: 'SOH Is Running' }),
  ).toBeDisabled();
});

test('Find a node goes to a VM out of view and focuses its name', async ({
  page,
}) => {
  await openGraph(page, BIG, 'force');
  // zoomed in on one VM first, so the other is out of view
  await find(page, vmName(10));
  await expect(nameButton(page, vmName(10))).toBeFocused();
  const far = nameButton(page, vmName(391));
  if ((await far.count()) > 0) await expect(far).not.toBeInViewport();
  await find(page, vmName(391));
  await expect(far).toBeFocused();
  await expect(far).toBeInViewport();
  await expect(page.locator('.soh-flow-node.is-highlighted')).toContainText(
    vmName(391),
  );
});

for (const scheme of ['light', 'dark']) {
  test(
    `the 40 VM graph and a VM card pass axe in the ${scheme} color scheme`,
    { tag: '@axe' },
    async ({ page }) => {
      test.skip(!isChromium(page), 'axe scans run only in Chromium');
      await page.emulateMedia({ colorScheme: scheme });
      const { issues } = await openGraph(page, SMALL);
      await expectNoAxeViolations(page, `SOH graph, ${scheme}`);

      // a VM with a failing check, as its card shows it
      await nameButton(page, vmName(1)).click();
      const card = page.locator('.soh-vm-card');
      await expect(
        card.getByRole('heading', { name: vmName(1), exact: true }),
      ).toBeVisible();
      await expect(card.getByText('nginx is not running')).toBeVisible();
      await expectNoAxeViolations(page, `SOH VM card, ${scheme}`);
      expect(fatalOf(issues)).toEqual([]);
    },
  );
}

// Picks a node display with the Nodes toggle, and waits until the graph is
// drawn again in it.
async function pickNodes(page, label) {
  await page.locator(`.soh-mode-seg [aria-label="${label}"]`).click();
  await expect(
    page.locator(label === 'Simple' ? '.soh-simple-node' : '.soh-flow-node'),
  ).not.toHaveCount(0, { timeout: 20000 });
  await expect(page.locator('.soh-layout-hint')).not.toHaveText(
    'Computing layout…',
    { timeout: 20000 },
  );
  await expect(page.locator('.soh-flow.is-relayout')).toHaveCount(0);
  // the page fits the new nodes in a frame after it draws them
  await expect
    .poll(() =>
      page.evaluate(async () => {
        const pane = document.querySelector('.vue-flow__transformationpane');
        const before = pane?.style.transform;
        await new Promise((r) =>
          requestAnimationFrame(() => requestAnimationFrame(r)),
        );
        return before === pane?.style.transform;
      }),
    )
    .toBe(true);
}

test('switches to Simple round nodes and back to cards, and fits each', async ({
  page,
}) => {
  const { issues } = await openGraph(page, SMALL);
  const cards = await transform(page);
  await expect(
    page.locator('.soh-mode-seg').getByRole('radio', { name: 'Detailed' }),
  ).toBeChecked();
  // a zoom by the user does not stop the fit for the new node size
  const pane = await page.locator('.vue-flow__pane').boundingBox();
  await page.mouse.move(pane.x + pane.width / 2, pane.y + pane.height / 2);
  await page.mouse.wheel(0, -200);
  await expect.poll(() => transform(page)).not.toBe(cards);
  const zoomed = await transform(page);

  await pickNodes(page, 'Simple');
  await expect(
    page.locator('.soh-mode-seg').getByRole('radio', { name: 'Simple' }),
  ).toBeChecked();
  await expect(page.locator('.soh-flow-node')).toHaveCount(0);
  // 40 VMs and 4 VLANs, each a round node, in their VLAN boxes
  await expect(page.locator('.soh-simple-node')).toHaveCount(44);
  await expect(page.locator('.vue-flow__node-sohGroup')).toHaveCount(4);
  await expect(page.locator('.soh-legend.is-simple')).toHaveCount(1);
  // the smaller graph is fitted again, closer in
  await expect.poll(() => transform(page)).not.toBe(cards);
  await expect.poll(() => transform(page)).not.toBe(zoomed);
  const simpleFit = await transform(page);
  await barButton(page, 'Fit').click();
  await expect.poll(() => transform(page)).toBe(simpleFit);

  await pickNodes(page, 'Detailed');
  await expect(page.locator('.soh-simple-node')).toHaveCount(0);
  await expect.poll(() => transform(page)).toBe(cards);
  expect(fatalOf(issues)).toEqual([]);
});

test('draws a Simple VM with its custom style and its status in a tip', async ({
  page,
}) => {
  await openGraph(page, SMALL);
  await pickNodes(page, 'Simple');
  const node = page.locator('.soh-simple-node').filter({ hasText: vmName(3) });
  const style = await node.locator('.soh-simple-node-circle').evaluate((el) => {
    const s = getComputedStyle(el);
    return {
      border: s.borderTopColor,
      dash: s.borderTopStyle,
      fill: s.backgroundColor,
      radius: s.borderTopLeftRadius,
    };
  });
  const rgb = (hex) =>
    `rgb(${[1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)).join(', ')})`;
  expect(style).toEqual({
    border: rgb(STYLED.stroke),
    dash: 'dashed',
    fill: rgb(STYLED.fill),
    radius: '50%',
  });
  // the tip says the state in text on focus, and Escape hides it
  const button = nameButton(page, vmName(3));
  const tip = node.locator('.soh-simple-node-tip');
  await expect(tip).toBeHidden();
  await keyboardFocus(page, button);
  await expect(tip).toBeVisible();
  await expect(tip).toContainText('Running');
  await page.keyboard.press('Escape');
  await expect(tip).toBeHidden();
});

// The screen rect of each element, and the zoom of the view.
const rectsOf = (page, selector) =>
  page
    .locator(selector)
    .evaluateAll((els) => els.map((el) => el.getBoundingClientRect().toJSON()));
const zoomOf = async (page) =>
  Number(/scale\(([\d.]+)\)/.exec(await transform(page))[1]);

// Drags with the mouse from the middle of an element to a point.
async function dragTo(page, handle, x, y) {
  const box = await handle.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(x, y, { steps: 10 });
  await page.mouse.up();
  // with reduced motion, the drag still ends with 0.01ms transitions
  await animationsDone(page);
}

test('moves the group box of a dragged Simple node, sized for round nodes', async ({
  page,
}) => {
  await openGraph(page, SMALL);
  await pickNodes(page, 'Simple');
  const node = page
    .locator('.vue-flow__node-sohSimpleVm')
    .filter({ hasText: vmName(9) });
  const holding = (groups, r) =>
    groups.filter(
      (g) =>
        g.left <= r.left + 0.5 &&
        g.right >= r.right - 0.5 &&
        g.top <= r.top + 0.5 &&
        g.bottom >= r.bottom - 0.5,
    );
  const before = await rectsOf(page, '.vue-flow__node-sohGroup');
  const [own] = holding(
    before,
    await node.evaluate((el) => el.getBoundingClientRect().toJSON()),
  );
  // out of its group box, on the side with room in the pane
  const pane = await page.locator('.vue-flow__pane').boundingBox();
  const right = own.right + 60 < pane.x + pane.width - 80;
  const circle = await node.locator('.soh-simple-node-circle').boundingBox();
  await dragTo(
    page,
    node.locator('.soh-simple-node-circle'),
    right ? own.right + 60 : own.left - 60,
    circle.y + circle.height / 2,
  );
  expect(await rectsOf(page, '.vue-flow__node-sohGroup')).not.toEqual(before);
  await expect(page.locator('.soh-vm-card')).toHaveCount(0);

  // the box holds the node with the room of a round node, not of a card
  const moved = await node.evaluate((el) =>
    el.getBoundingClientRect().toJSON(),
  );
  const holders = holding(
    await rectsOf(page, '.vue-flow__node-sohGroup'),
    moved,
  );
  expect(holders.length).toBeGreaterThan(0);
  const margin = Math.min(
    ...holders.map((g) =>
      right ? g.right - moved.right : moved.left - g.left,
    ),
  );
  // 16 graph units of group padding; a card-size box would add 56 more
  const units = margin / (await zoomOf(page));
  expect(units).toBeGreaterThan(8);
  expect(units).toBeLessThan(40);
});

test('drags a Simple VLAN node as a VLAN pill, without moving the view', async ({
  page,
}) => {
  await openGraph(page, SMALL);
  await pickNodes(page, 'Simple');
  const vlan = page.locator('.vue-flow__node-sohSimpleVlan').first();
  const view = await transform(page);
  const before = await vlan.boundingBox();
  await dragTo(
    page,
    vlan.locator('.soh-simple-node-circle'),
    before.x + before.width / 2 + 80,
    before.y + before.height / 2 + 60,
  );
  expect(await transform(page)).toBe(view);
  expect(await vlan.boundingBox()).not.toEqual(before);
});

test('opens the card of a Simple node with the keyboard, and gives focus back', async ({
  page,
}) => {
  await openGraph(page, SMALL);
  await pickNodes(page, 'Simple');
  const button = nameButton(page, vmName(1));
  await button.focus();
  await page.keyboard.press('Enter');
  const card = page.locator('.soh-vm-card');
  await expect(
    card.getByRole('heading', { name: vmName(1), exact: true }),
  ).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(card).toHaveCount(0);
  await expect(button).toBeFocused();
});

test('Find a node goes to a Simple node out of view and focuses it', async ({
  page,
}) => {
  await openGraph(page, BIG, 'force');
  await pickNodes(page, 'Simple');
  await find(page, vmName(10));
  await expect(nameButton(page, vmName(10))).toBeFocused();
  const far = nameButton(page, vmName(391));
  if ((await far.count()) > 0) await expect(far).not.toBeInViewport();
  await find(page, vmName(391));
  await expect(far).toBeFocused();
  await expect(far).toBeInViewport();
  await expect(page.locator('.soh-simple-node.is-highlighted')).toContainText(
    vmName(391),
  );
  // Simple nodes render only in view too
  expect(await page.locator('.soh-simple-node').count()).toBeLessThan(400);
});

for (const scheme of ['light', 'dark']) {
  test(
    `the 40 VM graph of Simple nodes passes axe in the ${scheme} color scheme`,
    { tag: '@axe' },
    async ({ page }) => {
      test.skip(!isChromium(page), 'axe scans run only in Chromium');
      await page.emulateMedia({ colorScheme: scheme });
      const { issues } = await openGraph(page, SMALL);
      await pickNodes(page, 'Simple');
      await expectNoAxeViolations(page, `SOH graph of Simple nodes, ${scheme}`);
      // with a tip shown on a focused node
      await keyboardFocus(page, nameButton(page, vmName(1)));
      await expect(
        page
          .locator('.soh-simple-node')
          .filter({ hasText: vmName(1) })
          .locator('.soh-simple-node-tip'),
      ).toBeVisible();
      await expectNoAxeViolations(
        page,
        `SOH graph of Simple nodes with a tip, ${scheme}`,
      );
      expect(fatalOf(issues)).toEqual([]);
    },
  );
}
