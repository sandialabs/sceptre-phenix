// Each test writes the Builder docs image it is named after, from data that
// it stores on the server and then deletes (see README).
const { randomUUID } = require('node:crypto');
const { readFileSync } = require('node:fs');
const path = require('node:path');
const {
  API,
  changeTemplate,
  expect,
  labDocument,
  openConfigs,
  seedIcon,
  seedLayerSet,
  seedTemplates,
  test: base,
} = require('../tests/builder-support');
const { image, settled, shoot, shootRegion } = require('./support');

const EXAMPLES = path.resolve(
  __dirname,
  '../../../../docs/content/builder/examples',
);
const exampleFile = (name) => path.join(EXAMPLES, name);
const example = (name) => readFileSync(exampleFile(name), 'utf8');
const diagram = (name) => JSON.parse(example(`${name}.builder.json`));

// The user, the time and the config revision that the images show in place of
// the server's own.
const USER = 'darrow';
const SAVED_AT = '2026-11-03T03:16:36Z';
const REVISION = 1;

const steady = (text) =>
  text
    .replaceAll('"global-admin"', `"${USER}"`)
    .replace(/"20\d\d-\d\d-\d\dT[\d:.]+Z"/g, (time) =>
      time > `"${SAVED_AT}"` ? `"${SAVED_AT}"` : time,
    );

// The Example Plant Templates of node-templates.yaml. A server reads such a
// file at its start only, so its collection is added to the server's answer.
const PLANT_TEMPLATES = [
  {
    name: 'PLC',
    description: 'Programmable logic controller on the control network',
    like: 'server',
  },
  {
    name: 'HMI',
    description: 'Operator workstation running the plant HMI',
    like: 'workstation',
  },
  {
    name: 'Plant router',
    description: 'Routes between the control and corporate networks',
    like: 'router',
  },
];
const PLANT_COLLECTION = 'example-plant-templates';

function withPlantTemplates(library) {
  const templates = PLANT_TEMPLATES.map(({ name, description, like }) => ({
    ...library.builtins.find(({ id }) => id === like),
    id: `plant-${like}`,
    source: 'preloaded',
    name,
    description,
    collections: [PLANT_COLLECTION],
  }));
  const collection = {
    id: PLANT_COLLECTION,
    source: 'preloaded',
    name: 'Example Plant Templates',
    description: 'Devices of a small water treatment plant.',
    templateIds: templates.map(({ id }) => id),
    version: 1,
    etag: '"1"',
  };

  return { ...library, preloaded: [{ collection, templates }] };
}

// A PNG icon of one color with a darker border, as base64.
function iconData(page, color) {
  return page.evaluate((fill) => {
    const canvas = document.createElement('canvas');
    canvas.width = 64;
    canvas.height = 64;
    const context = canvas.getContext('2d');
    context.fillStyle = fill;
    context.fillRect(0, 0, 64, 64);
    context.fillStyle = 'rgb(0 0 0 / 45%)';
    context.fillRect(0, 0, 64, 64);
    context.fillStyle = fill;
    context.fillRect(6, 6, 52, 52);

    return canvas.toDataURL('image/png').split(',')[1];
  }, color);
}

// What a test stores on the server, and the pages it opens.
class Docs {
  constructor({ page, request, tracker, answers }) {
    Object.assign(this, { page, request, tracker, answers });
  }

  // Stores an example config, in place of one that an earlier run left.
  async config(text) {
    const kind = text.match(/^kind: (\S+)/m)[1];
    const name = text.match(/^ {2}name: (\S+)/m)[1];
    await this.request.delete(`${API}/configs/${kind}/${name}`);
    const made = await this.request.post(`${API}/configs`, {
      data: text,
      headers: { 'Content-Type': 'application/x-yaml' },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    this.tracker.config(kind, name);
  }

  // The configs and the template library of the Riverside Water lab.
  async lab() {
    await this.config(example('corp-services.topology.yaml'));
    await this.config(example('riverside-water.topology.yaml'));
    await this.config(example('riverside-water.scenario.yaml'));

    const library = await this.request.get(`${API}/builder/templates`);
    const { builtins } = await library.json();
    const { ids, collection } = await seedTemplates(
      this.request,
      this.tracker,
      builtins.map(({ name, description, device }) => ({
        name,
        description,
        device,
      })),
      {
        collection: {
          name: 'Riverside lab',
          description: 'Devices of the Riverside Water lab',
        },
      },
    );
    this.collection = collection;
    this.templates = Object.fromEntries(
      builtins.map(({ name }, index) => [name, ids[index]]),
    );
    this.answers.change('GET /builder/templates', withPlantTemplates);
  }

  // Creates an experiment of the lab, in place of one that an earlier run left.
  async experiment(name) {
    await this.request.delete(`${API}/configs/Experiment/${name}`);
    const made = await this.request.post(`${API}/experiments`, {
      data: {
        name,
        topology: 'riverside-water',
        scenario: 'riverside-water',
      },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    this.tracker.config('Experiment', name);
  }

  // Stores a draft. The options are other fields of the request.
  async draft(document, title = document.metadata.name, options = {}) {
    const made = await this.request.post(`${API}/builder/drafts`, {
      data: { title, document, ...options },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    const draft = await made.json();
    this.tracker.draft(draft);

    return draft;
  }

  // Generates a draft from a stored config, as Import does.
  async imported(source, title = '') {
    const made = await this.request.post(`${API}/builder/generate`, {
      data: { source },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    const { document } = await made.json();
    document.metadata.name = title || document.metadata.name;

    return this.draft(document, undefined, { sourceToken: source });
  }

  // Opens a draft in the editor and waits until the editor has drawn it.
  async open(draft, settings = {}) {
    await this.page.addInitScript((wanted) => {
      localStorage.setItem('phenix.builder.settings', JSON.stringify(wanted));
    }, settings);
    await this.page.goto(`/builder?draft=${draft.id}`);
    await this.drawn();
  }

  // Waits until the editor has drawn the diagram and the templates, and takes
  // the focus from the heading, whose ring is around the header.
  async drawn() {
    await expect(this.page.locator('.vue-flow__node').first()).toBeVisible();
    if (this.collection) {
      await expect(
        this.page.getByTestId(
          new RegExp(`^palette-section-.*${this.collection}$`),
        ),
      ).toBeVisible();
    }
    await this.saved();
    await this.page.evaluate(() => document.activeElement?.blur());
  }

  async saved() {
    await expect(this.page.getByTestId('builder-save-state')).toHaveClass(
      /builder-status--saved/,
    );
    await settled(this.page);
  }

  // Makes an edit and waits until the server has it.
  async edit(action) {
    const stored = this.page.waitForResponse(
      (response) =>
        response.request().method() === 'POST' &&
        new URL(response.url()).pathname.endsWith('/snapshots'),
    );
    await action();
    await stored;
    await this.saved();
  }

  // Picks an item of a toolbar menu that changes the diagram.
  async pick(menu, item) {
    await this.tool(menu).click();
    await this.edit(() =>
      this.page.getByTestId(`toolbar-${menu}-item-${item}`).click(),
    );
  }

  // Opens the draft again, with the view that the settings ask for.
  async reopen() {
    await this.page.reload();
    await this.drawn();
  }

  // Selects a node by its name and moves the canvas to it.
  async goTo(label) {
    await this.page.keyboard.press('Control+k');
    await this.page.getByTestId('command-palette-input').fill(`@${label}`);
    await this.page.keyboard.press('Enter');
    await expect(this.page.getByTestId('commands-dialog')).toHaveCount(0);
    await expect(
      this.page.locator('.vue-flow__node[aria-pressed="true"]'),
    ).toContainText(label);
  }

  // Selects a node by its name with a click, which leaves the canvas as it is.
  async select(label) {
    const { page } = this;
    await page
      .locator('.vue-flow__node')
      .filter({ has: page.getByText(label, { exact: true }) })
      .last()
      .click();
  }

  get palette() {
    return this.page.locator('.builder-layout__side--start');
  }

  get inspector() {
    return this.page.locator('.builder-layout__side--end');
  }

  // The first Inspector field for a property of the node, in part of the
  // Inspector when more than one form has it.
  field(property, scope = this.inspector) {
    return scope
      .locator(`[id^="#/properties/${property}"][id$="-input"]`)
      .first();
  }

  // A list or a group of the Inspector, by the path of its property.
  section(outline) {
    return this.inspector.locator(`[data-outline="${outline}"]`);
  }

  tool(action) {
    return this.page.getByTestId(`toolbar-${action}`);
  }
}

// Hides the tooltips. A dialog goes to whole pixels, on a plain ground that
// hides the page behind its round corners.
const PLAIN = `
  .builder-tooltip { display: none !important; }
  dialog[open]:not(.builder-command-palette) { margin-top: 40px !important; }
  dialog::backdrop { background: #0d1117 !important; }
`;

const test = base.extend({
  // A browser on Linux, for the same key names on each computer, with the
  // styles of PLAIN.
  page: async ({ page }, use) => {
    await page.addInitScript((css) => {
      for (const [name, value] of [
        ['platform', 'Linux x86_64'],
        ['userAgentData', undefined],
      ]) {
        Object.defineProperty(navigator, name, { get: () => value });
      }
      localStorage.setItem('phenix.builder.theme', 'dark');
      document.addEventListener('DOMContentLoaded', () => {
        const style = document.createElement('style');
        style.textContent = css;
        document.head.append(style);
      });
    }, PLAIN);
    await use(page);
  },

  // The server's answers with USER and SAVED_AT. change() also changes the
  // body of the answers to one request ("GET /builder/drafts").
  answers: async ({ page }, use) => {
    const changes = [];
    await page.route(
      (url) => /\/api\/v1\/(builder|configs)(\/|$)/.test(url.pathname),
      async (route) => {
        const request = route.request();
        const { pathname } = new URL(request.url());
        const key = `${request.method()} ${pathname.replace(/^.*\/api\/v1/, '')}`;
        const response = await route.fetch();
        let body = steady(await response.text());
        if (pathname.includes('/configs')) {
          body = body.replace(/"revision":\d+/g, `"revision":${REVISION}`);
        }
        for (const [wanted, change] of changes) {
          if (wanted === key) {
            body = JSON.stringify(change(JSON.parse(body)));
          }
        }
        await route.fulfill({ response, body });
      },
    );
    await use({ change: (key, change) => changes.push([key, change]) });
    await page.unrouteAll({ behavior: 'ignoreErrors' });
  },

  docs: async ({ page, request, tracker, answers }, use) => {
    const docs = new Docs({ page, request, tracker, answers });
    await docs.lab();
    await use(docs);
  },
});

test.use({
  viewport: { width: 1440, height: 900 },
  colorScheme: 'dark',
  locale: 'en-US',
  timezoneId: 'UTC',
  contextOptions: { reducedMotion: 'reduce' },
  userAgent:
    'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36',
});

const name = () => test.info().title;

// Makes the page ready to shoot: the pointer off the controls, the images
// drawn, and the frame in which a transition starts gone by.
async function ready(page) {
  await page.mouse.move(2, page.viewportSize().height - 2);
  await page.evaluate(async () => {
    await Promise.all(
      [...document.images].map((img) => {
        img.decoding = 'sync';

        return img.decode().catch(() => {});
      }),
    );
    for (let frames = 0; frames < 2; frames += 1) {
      await new Promise(requestAnimationFrame);
    }
  });
  await settled(page);
}

async function shootThis(locator) {
  await ready(locator.page());
  await shoot(locator, name());
}

async function shootPage(page) {
  await ready(page);
  await page.screenshot({
    path: image(name()),
    animations: 'disabled',
    caret: 'hide',
  });
}

// The parts of the page that every locator covers, with pad pixels around
// them.
async function shootParts(page, locators, pad) {
  await ready(page);
  await shootRegion(page, locators, name(), pad);
}

// Draws a yellow box around a part of the page, as the docs mark it. A label
// goes in a corner of the box: at gives its distances from the edges.
async function frame(locator, label = '', at = {}) {
  await settled(locator.page());
  await locator.evaluate(
    (el, { text, place }) => {
      const r = el.getBoundingClientRect();
      const box = document.createElement('div');
      Object.assign(box.style, {
        position: 'fixed',
        left: `${r.left - 2}px`,
        top: `${r.top - 2}px`,
        width: `${r.width + 4}px`,
        height: `${r.height + 4}px`,
        border: '3px solid #facc15',
        boxSizing: 'border-box',
        pointerEvents: 'none',
        zIndex: '10000',
      });
      if (text) {
        const tag = document.createElement('span');
        tag.textContent = text;
        Object.assign(tag.style, {
          position: 'absolute',
          padding: '1px 7px',
          borderRadius: '4px',
          background: '#facc15',
          color: '#111',
          fontSize: '20px',
          lineHeight: '28px',
          whiteSpace: 'nowrap',
          ...place,
        });
        box.append(tag);
      }
      document.body.append(box);
    },
    { text: label, place: at },
  );
}

// --- the drafts page --------------------------------------------------------

const ICONS = {
  historian: '#8b5cf6',
  plc: '#2f6fbf',
  pump: '#db2777',
  sensor: '#b45309',
  valve: '#15803d',
};

async function storeIcons({ page, request, tracker }) {
  for (const [icon, color] of Object.entries(ICONS)) {
    await seedIcon(request, tracker, {
      name: icon,
      data: await iconData(page, color),
    });
  }
}

// The layer set that has the layers of the Lakeside example. It is the
// default set of the server in the images.
async function storeLayerSet({ request, tracker, answers }) {
  const set = await seedLayerSet(request, tracker, {
    name: 'Lakeside plant zones',
    description: 'Purdue levels of the Lakeside plant, with node matchers.',
    layers: diagram('lakeside-treatment').layers,
  });
  answers.change('GET /builder/layersets', (body) => ({
    ...body,
    defaultId: set.id,
  }));

  return set;
}

// Publishes the Riverside Water diagram, and lists the pump station as the
// Builder file of a topology repository on the server.
async function publishDiagrams(docs) {
  const { request, answers } = docs;
  const draft = await docs.draft(diagram('riverside-water'), undefined, {
    sourceToken: 'Topology/riverside-water',
  });
  const published = await request.post(
    `${API}/builder/drafts/${draft.id}/publish`,
    {
      headers: { 'If-Match': draft.etag },
      data: {
        mode: 'topology',
        topology: { name: 'riverside-water', action: 'update' },
      },
    },
  );
  expect(published.ok(), await published.text()).toBeTruthy();
  answers.change('GET /builder/documents', (body) => ({
    ...body,
    documents: [
      ...body.documents,
      {
        source: 'file',
        target: 'pump-station',
        kind: 'Topology',
        config: 'Topology/pump-station',
        path: '/phenix/topologies/pump-station/pump-station.builder.json',
      },
    ],
  }));

  return draft;
}

// Opens a tab of the drafts page, on a server with the data that its images
// show. Returns the ids of the drafts by name.
async function openLanding(docs, tab = 'drafts') {
  const { page, answers } = docs;
  await publishDiagrams(docs);
  await storeLayerSet(docs);
  await storeIcons(docs);

  const listed = [
    ['Riverside Water expansion', USER, 'alice', SAVED_AT],
    ['Riverside Water', USER, USER, '2026-11-03T03:02:47Z'],
    ['Metro Campus', 'alice', 'alice', '2026-11-03T02:41:09Z'],
  ];
  const ids = {};
  for (const [title] of listed) {
    ids[title] = (await docs.draft(renamed('riverside-water', title))).id;
  }
  answers.change('GET /builder/drafts', (body) => ({
    ...body,
    drafts: listed.map(([title, createdBy, lastModifiedBy, updated]) => ({
      ...body.drafts.find(({ id }) => id === ids[title]),
      createdBy,
      lastModifiedBy,
      updated,
    })),
  }));

  await page.goto('/builder');
  await page.getByTestId(`drafts-tab-${tab}`).click();
  await expect(
    page.locator(`#panel-${tab} .builder-card`).first(),
  ).toBeVisible();

  return ids;
}

// A copy of an example diagram with a name of its own.
function renamed(example, title) {
  const document = diagram(example);
  document.metadata.name = title;

  return document;
}

test('builder/drafts-page', async ({ page, docs }) => {
  await openLanding(docs);
  await shootPage(page);
});

test('builder/drafts-selected', async ({ page, docs }) => {
  const ids = await openLanding(docs);
  await page
    .getByTestId(`card-select-${ids['Riverside Water expansion']}`)
    .check();
  await page.getByTestId(`card-select-${ids['Metro Campus']}`).check();
  await shootPage(page);
});

test('builder/drafts-create-buttons', async ({ page, docs }) => {
  await openLanding(docs);
  await shootParts(
    page,
    [page.getByTestId('drafts-blank'), page.getByTestId('drafts-upload')],
    6,
  );
});

for (const action of ['open', 'duplicate', 'delete']) {
  test(`builder/drafts-card-${action}`, async ({ page, docs }) => {
    const id = (await openLanding(docs))['Metro Campus'];
    await frame(page.getByTestId(`draft-${action}-${id}`));
    await shootParts(page, [page.getByTestId(`draft-card-${id}`)], 6);
  });
}

test('builder/published-diagrams', async ({ page, docs }) => {
  await openLanding(docs, 'published');
  await shootPage(page);
});

test('builder/drafts-layers-tab', async ({ page, docs }) => {
  await openLanding(docs, 'layers');
  await shootPage(page);
});

test('builder/icons-tab', async ({ page, docs }) => {
  await openLanding(docs, 'icons');
  await page.locator('#icons-tab-show').selectOption('server');
  await shootPage(page);
});

test('builder/node-templates-tab', async ({ page, docs }) => {
  await openLanding(docs, 'templates');
  await page
    .getByTestId('templates-show')
    .selectOption({ label: 'Riverside lab' });
  for (const icon of ['Workstation', 'Firewall']) {
    await page
      .locator('.builder-card', { hasText: icon })
      .getByRole('checkbox')
      .check();
  }
  await shootPage(page);
});

test('builder/templates-server', async ({ page, docs }) => {
  await openLanding(docs, 'templates');
  await page
    .getByTestId('templates-show')
    .selectOption({ label: 'Example Plant Templates' });
  await shootPage(page);
});

// The page as a role with every permission but the Builder's sees it.
test('builder/no-builder', async ({ page }) => {
  await page.addInitScript(() => {
    const role = {
      name: 'Global Viewer',
      policies: [
        {
          resources: [
            'experiments',
            'configs',
            'disks',
            'hosts',
            'users',
            'logs',
            'scorch',
          ],
          resourceNames: ['*'],
          verbs: ['list', 'get'],
        },
      ],
    };
    sessionStorage.setItem('phenix.user', 'analyst');
    sessionStorage.setItem('phenix.token', 'authorized');
    sessionStorage.setItem('phenix.role', JSON.stringify(role));
    sessionStorage.setItem('phenix.auth', 'true');
  });
  await page.goto('/builder');
  await expect(page.getByTestId('builder-no-access')).toBeVisible();
  await page.screenshot({
    path: image(name()),
    clip: { x: 0, y: 0, width: 1440, height: 132 },
  });
});

// --- the editor -------------------------------------------------------------

const FIT = { openZoom: 'fit' };

// Opens the Riverside Water example, fitted to the canvas.
async function openWater(docs, settings = FIT) {
  const draft = await docs.draft(diagram('riverside-water'), undefined, {
    sourceFile: 'riverside-water.builder.json',
  });
  await docs.open(draft, settings);

  return draft;
}

// Opens a diagram of the Riverside Water topology that the server stores.
async function openStored(docs, document) {
  const draft = await docs.draft(document, undefined, {
    sourceToken: 'Topology/riverside-water',
  });
  await docs.open(draft, FIT);

  return draft;
}

test('builder/overview-editor', async ({ page, docs }) => {
  await openWater(docs);
  await shootPage(page);
});

test('builder/overview-editor-areas', async ({ page, docs }) => {
  await openWater(docs);
  const palette = page.locator('.builder-layout__side--start');
  await frame(page.locator('.builder-header'), 'Header', {
    top: '4px',
    right: '464px',
  });
  await frame(page.getByRole('toolbar'), 'Toolbar', {
    bottom: '6px',
    left: '412px',
  });
  await frame(palette, await page.locator('#palette-title').innerText(), {
    bottom: '4px',
    left: '6px',
  });
  await frame(page.getByTestId('builder-canvas'), 'Canvas', {
    top: '10px',
    left: '20px',
  });
  await frame(page.locator('.builder-layout__side--end'), 'Inspector', {
    bottom: '4px',
    right: '34px',
  });
  await shootPage(page);
});

test('builder/editor-light', async ({ page, docs }) => {
  await page.addInitScript(() =>
    localStorage.setItem('phenix.builder.theme', 'light'),
  );
  await openWater(docs);
  await shootPage(page);
});

test('builder/editor-header', async ({ page, docs }) => {
  await openWater(docs);
  await shootParts(page, [page.locator('.builder-header')], 6);
});

test('builder/editor-toolbar', async ({ page, docs }) => {
  await openWater(docs);
  await shootParts(
    page,
    [docs.tool('undo'), docs.tool('publish'), docs.tool('history')],
    6,
  );
});

test('builder/layout-button', async ({ page, docs }) => {
  await openWater(docs);
  await shootParts(page, [docs.tool('layout')], 3);
});

test('builder/layout-menu', async ({ page, docs }) => {
  await openWater(docs);
  await docs.tool('layout').click();
  await shootThis(page.getByTestId('toolbar-layout-menu'));
});

test('builder/auto-group-menu', async ({ page, docs }) => {
  await openWater(docs);
  await docs.tool('auto-group').click();
  await shootParts(
    page,
    [
      docs.tool('group'),
      docs.tool('scenario'),
      page.getByTestId('toolbar-auto-group-menu'),
    ],
    4,
  );
});

test('builder/narrow-layout', async ({ page, docs }) => {
  await page.setViewportSize({ width: 820, height: 1100 });
  await openWater(docs);
  await shootPage(page);
});

test('builder/published-view', async ({ page, docs }) => {
  await publishDiagrams(docs);
  await page.addInitScript(
    (settings) =>
      localStorage.setItem('phenix.builder.settings', JSON.stringify(settings)),
    FIT,
  );
  await page.goto('/builder');
  await page.getByTestId('drafts-tab-published').click();
  await page
    .locator('#panel-published .builder-card')
    .first()
    .getByTestId(/^draft-open-/)
    .click();
  await expect(page.locator('.vue-flow__node').first()).toBeVisible();
  await shootPage(page);
});

test('builder/metro-default', async ({ page, docs }) => {
  await docs.config(example('metro-campus.topology.yaml'));
  await docs.open(
    await docs.imported('Topology/metro-campus', 'Metro Campus'),
    FIT,
  );
  await shootPage(page);
});

test('builder/metro-elk', async ({ page, docs }) => {
  await docs.config(example('metro-campus.topology.yaml'));
  await docs.open(
    await docs.imported('Topology/metro-campus', 'Metro Campus'),
    FIT,
  );
  await docs.pick('layout', 'elk');
  await docs.reopen();
  await shootPage(page);
});

test('builder/tutorial-arranged', async ({ page, docs }) => {
  await docs.open(await docs.imported('Topology/riverside-water'), FIT);
  await docs.pick('layout', 'elk');
  await docs.pick('auto-group', 'network');
  await docs.reopen();
  await shootPage(page);
});

// --- the canvas ---------------------------------------------------------------

const canvasOf = (page) => page.getByTestId('builder-canvas');

test('builder/canvas-coordinates', async ({ page, docs }) => {
  await openWater(docs, { ...FIT, showCoordinates: true });
  await docs.select('edge-rtr');
  await shootThis(canvasOf(page));
});

// The pump station beside drawings of its surroundings.
test('builder/drawings', async ({ page, docs }) => {
  const document = diagram('pump-station');
  const drawing = (kind, position, content, size) => ({
    id: randomUUID(),
    kind,
    position,
    ...(size && { size }),
    [kind]: content,
  });
  document.nodes.push(
    drawing(
      'shape',
      { x: 0, y: 576 },
      { shape: 'rectangle', label: 'Pump house' },
      { width: 208, height: 112 },
    ),
    drawing(
      'shape',
      { x: 416, y: 560 },
      { shape: 'circle', label: 'Reservoir' },
      { width: 176, height: 144 },
    ),
    drawing(
      'icon',
      { x: 704, y: 384 },
      { iconKey: 'cell-tower', label: 'Cell tower' },
      { width: 96, height: 96 },
    ),
    drawing(
      'line',
      { x: 224, y: 632 },
      {
        label: 'Raw water',
        startArrow: true,
        points: [
          { x: 0, y: 0 },
          { x: 176, y: 0 },
        ],
      },
    ),
    drawing(
      'line',
      { x: 512, y: 432 },
      {
        label: 'Uplink',
        endArrow: true,
        lineStyle: 'dashed',
        points: [
          { x: 0, y: 0 },
          { x: 176, y: 0 },
        ],
      },
    ),
  );
  await docs.open(await docs.draft(document), FIT);
  await shootThis(canvasOf(page));
});

// Three devices of one network, whose switch and connections are out of view.
test('builder/icon-sizes', async ({ page, docs }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  const sizes = ['small', 'medium', 'large'];
  const document = labDocument('Icon sizes', {
    hostnames: sizes.map((size) => `${size}-01`),
  });
  document.nodes.slice(0, 3).forEach((node, index) => {
    node.position = { x: 96 + index * 272, y: 96 };
    node.device.iconKey = 'server';
    node.device.iconSize = sizes[index];
    node.device.spec.general.description =
      'A long description that does not fit in the device';
  });
  await docs.open(await docs.draft(document), { showConnections: false });
  const nodes = page.locator('[data-node-kind="device"]');
  await shootParts(page, [nodes.first(), nodes.nth(2)], 36);
});

test('builder/lakeside-by-layer', async ({ page, docs }) => {
  await page.setViewportSize({ width: 1440, height: 2200 });
  await docs.open(await docs.draft(diagram('lakeside-treatment')), FIT);
  await docs.pick('layout', 'tiers');
  await docs.reopen();
  await shootThis(canvasOf(page));
});

// The Riverside Water topology as the tutorial imports and arranges it.
function tutorialDiagram() {
  const document = renamed('riverside-water', 'riverside-water');
  delete document.metadata.description;
  delete document.scenarios;
  document.nodes = document.nodes.filter(({ kind }) => kind !== 'note');

  return document;
}

test('builder/included-device', async ({ page, docs }) => {
  await openStored(docs, tutorialDiagram());
  await docs.goTo('dns-01');
  await shootPage(page);
});

// Adds the workstation of the tutorial, with the network interface filled in.
async function addWorkstation(docs) {
  await docs.palette
    .getByTestId(`palette-template-${docs.templates.Workstation}`)
    .click();
  await docs.field('hostname').fill('ws-03');
  await docs.field('description').fill('Engineering workstation');
}

async function addInterface(docs) {
  const interfaces = docs.section('spec.network.interfaces');
  await interfaces.locator('.array-list-add').click();
  const added = docs.section('spec.network.interfaces.0');
  await docs.field('address', added).fill('10.10.20.103');
  await docs.field('gateway', added).fill('10.10.20.1');
  await docs.field('vlan', added).fill('CORP');

  return added;
}

// Scrolls a part of the Inspector to its top. The page is at rest before it:
// a scroll in the middle of a change draws some pixels in another way.
async function scrollToTop(part) {
  await ready(part.page());
  await part.evaluate((el) => el.scrollIntoView({ block: 'start' }));
}

const applyEdits = (docs) =>
  docs.edit(() => docs.page.getByTestId('inspector-apply').press('Enter'));

test('builder/quickstart-ws03', async ({ docs }) => {
  await openStored(docs, tutorialDiagram());
  await addWorkstation(docs);
  const added = await addInterface(docs);
  await scrollToTop(added);
  await shootThis(docs.inspector);
});

test('builder/tutorial-ws03-connected', async ({ page, docs }) => {
  await openStored(docs, tutorialDiagram());
  await addWorkstation(docs);
  await addInterface(docs);
  await applyEdits(docs);
  // Below the other devices of CORP, as a user drags it.
  const position = page
    .getByTestId('inspector-position')
    .getByRole('spinbutton');
  await position.first().fill('1872');
  await position.last().fill('752');
  await docs.edit(() => page.getByTestId('inspector-move').click());
  await page.locator('.vue-flow__controls-fitview').click();
  await page.evaluate(() => document.activeElement?.blur());
  await scrollToTop(docs.section('spec.network.interfaces.0'));
  await shootPage(page);
});

// --- the Inspector and the palette ------------------------------------------

// Shoots a column of the page, from one of its parts to another, with pad
// pixels at its sides.
async function shootColumn(page, column, from, to, pad = 8) {
  await ready(page);
  const [side, top, bottom] = await Promise.all(
    [column, from, to].map((part) => part.boundingBox()),
  );
  await page.screenshot({
    path: image(name()),
    clip: {
      x: side.x - pad,
      y: top.y - 8,
      width: side.width + 2 * pad,
      height: bottom.y + bottom.height + 16 - top.y,
    },
    animations: 'disabled',
    caret: 'hide',
  });
}

const tall = (page, height) => page.setViewportSize({ width: 1440, height });

test('builder/inspector-device', async ({ page, docs }) => {
  await tall(page, 3000);
  await openWater(docs);
  await docs.select('edge-rtr');
  await shootColumn(
    page,
    docs.inspector,
    docs.inspector,
    docs.section('spec.hardware'),
  );
});

test('builder/inspector-diagram', async ({ page, docs }) => {
  await tall(page, 2000);
  await openWater(docs);
  await shootColumn(
    page,
    docs.inspector,
    docs.inspector,
    page.getByTestId('inspector-scenario-edit'),
  );
});

test('builder/inspector-labels', async ({ page, docs }) => {
  await tall(page, 1400);
  // Wide enough for the annotation's name.
  await page.addInitScript(() =>
    localStorage.setItem('phenix.builder.panes', '{"end":560}'),
  );
  await openWater(docs);
  await docs.select('web-01');
  await docs.section('spec#more-settings').locator('summary').click();
  await docs.section('#position').scrollIntoViewIfNeeded();
  await shootColumn(
    page,
    docs.inspector,
    docs.section('spec.labels'),
    docs.section('#position'),
  );
});

test('builder/inspector-network', async ({ page, docs }) => {
  await tall(page, 2000);
  await openWater(docs);
  await docs.goTo('CORP');
  await docs.field('alias').fill('120');
  await shootColumn(
    page,
    docs.inspector,
    docs.inspector,
    docs.section('#position'),
  );
});

test('builder/inspector-network-subnet', async ({ page, docs }) => {
  await tall(page, 2000);
  await openWater(docs);
  await docs.goTo('CORP');
  await docs.field('subnet').fill('10.10.20.0/24');
  const gateway = docs.field('gateway');
  await gateway.fill('10.10.20.1');
  await docs.edit(() => gateway.press('Enter'));
  await shootColumn(
    page,
    docs.inspector,
    docs.inspector.locator('[id="#/properties/subnet"]'),
    page.getByTestId('inspector-addresses'),
  );
});

test('builder/icon-menu', async ({ page, docs }) => {
  await openWater(docs);
  await docs.select('edge-rtr');
  await page.getByTestId('inspector-icon').click();
  await shootThis(page.getByTestId('inspector-icon-menu'));
});

// Copies templates of the library into a document, as the palette does.
async function copyTemplates(docs, document, titles) {
  const { templates } = await (
    await docs.request.get(`${API}/builder/templates`)
  ).json();
  document.templates = titles.map((title) => {
    const {
      id,
      name: label,
      description,
      device,
      version,
    } = templates.find((template) => template.name === title);

    return {
      id: randomUUID(),
      name: label,
      description,
      device,
      source: { kind: 'library', id, version },
    };
  });

  return document.templates;
}

test('builder/palette-templates', async ({ page, docs }) => {
  await tall(page, 1800);
  const document = diagram('riverside-water');
  const templates = await copyTemplates(docs, document, [
    'Workstation',
    'Server',
  ]);
  const own = {
    ...structuredClone(templates[0]),
    id: randomUUID(),
    name: 'Engineering workstation',
    description: 'CORP workstation with CAD tools',
  };
  own.device.iconKey = 'windows';
  delete own.source;
  templates.push(own);
  await docs.open(await docs.draft(document), FIT);
  await page.getByTestId(`palette-template-actions-${own.id}`).click();
  await shootColumn(
    page,
    docs.palette,
    docs.palette.locator('.builder-palette__header--templates'),
    page.getByTestId('palette-section-builtin'),
  );
});

// A diagram with copies of two templates that the library has changed since.
async function openOutdated(docs) {
  const document = diagram('riverside-water');
  const templates = await copyTemplates(docs, document, [
    'Workstation',
    'Server',
  ]);
  for (const { source } of templates) {
    await changeTemplate(docs.request, source.id, (template) => ({
      ...template,
      description: `${template.description}, 4 GB`,
    }));
  }
  await docs.open(await docs.draft(document), FIT);
}

test('builder/palette-template-update', async ({ page, docs }) => {
  await tall(page, 1800);
  await openOutdated(docs);
  await shootColumn(
    page,
    docs.palette,
    docs.palette.locator('.builder-palette__header--templates'),
    page.getByTestId('palette-templates-diagram'),
  );
});

test('builder/inspector-template-updates', async ({ page, docs }) => {
  await tall(page, 2000);
  await openOutdated(docs);
  const notice = page.getByTestId('inspector-template-links');
  await shootColumn(page, docs.inspector, notice, notice);
});

// --- the dialogs of the editor ------------------------------------------------

const dialogOf = (page) => page.locator('dialog[open]').last();

const shootDialog = (page) => shootThis(dialogOf(page));

// Takes the focus ring off the control that was used last.
const unfocus = (page) => page.evaluate(() => document.activeElement?.blur());

// The Riverside Water diagram with a copy of historian-01, whose interface
// has no network yet.
async function openExpansion(docs) {
  await openStored(
    docs,
    renamed('riverside-water', 'Riverside Water expansion'),
  );
  await docs.goTo('historian-01');
  await docs.edit(() => docs.page.keyboard.press('Control+d'));
}

test('builder/save-state-offline', async ({ page, docs }) => {
  await openWater(docs);
  await docs.select('ws-01');
  await docs.field('description').fill('Operations workstation');
  await page.route('**/snapshots', (route) => route.abort());
  await page.getByTestId('inspector-apply').press('Enter');
  await expect(page.getByTestId('builder-save-state')).toHaveClass(
    /builder-status--offline/,
  );
  await shootParts(page, [docs.tool('undo'), docs.tool('retry')], 6);
});

test('builder/two-tabs-warning', async ({ page, docs }) => {
  const draft = await openWater(docs);
  const other = await page.context().newPage();
  await other.goto(`/builder?draft=${draft.id}`);
  const notice = page.getByTestId('builder-tabs');
  await expect(notice).toBeVisible();
  await expect(other.getByTestId('builder-tabs')).toBeVisible();
  await shootParts(page, [notice], 1);
});

test('builder/merge-dialog', async ({ page, docs }) => {
  const draft = await openWater(docs);
  const theirs = diagram('riverside-water');
  const device = theirs.nodes.find(({ label }) => label === 'ws-01');
  device.label = 'ws-01-ops';
  device.device.hostname = 'ws-01-ops';
  Object.assign(device.device.spec.general, {
    hostname: 'ws-01-ops',
    description: 'Operations workstation',
  });
  const stored = await docs.request.post(
    `${API}/builder/drafts/${draft.id}/snapshots`,
    {
      headers: { 'If-Match': draft.etag },
      data: { summary: 'Updated device ws-01', document: theirs },
    },
  );
  expect(stored.ok(), await stored.text()).toBeTruthy();

  await docs.select('ws-01');
  await docs.field('hostname').fill('ws-01-eng');
  await docs.field('description').fill('Engineering workstation (CAD)');
  await page.getByTestId('inspector-apply').press('Enter');
  const merge = page.getByTestId('conflict-merge');
  await expect(merge).toBeEnabled();
  // A server without sign-in does not name the other editor.
  await page.evaluate(() => {
    const { $pinia } =
      document.querySelector('#app').__vue_app__.config.globalProperties;
    $pinia.state.value.builder.merge.from = 'alice';
  });
  await merge.click();
  await page.getByTestId('merge-clash-0-mine').check();
  await unfocus(page);
  await shootDialog(page);
});

for (const title of ['checks-dialog', 'tutorial-checks-warning']) {
  test(`builder/${title}`, async ({ page, docs }) => {
    await openExpansion(docs);
    await page.getByTestId('builder-checks').click();
    await shootDialog(page);
  });
}

test('builder/preflight-report', async ({ page, docs }) => {
  await tall(page, 1800);
  await openExpansion(docs);
  await page.getByTestId('builder-checks').click();
  const checks = page.getByTestId(/^preflight-check-/);
  for (const check of await checks.all()) {
    await check.check();
  }
  await page.getByTestId('preflight-run').click();
  await expect(page.getByTestId('preflight-result')).toHaveCount(
    await checks.count(),
  );
  await unfocus(page);
  await shootDialog(page);
});

for (const [title, filter] of [
  ['command-palette', 'layout:'],
  ['command-palette-search', '@10.10.20'],
]) {
  test(`builder/${title}`, async ({ page, docs }) => {
    await openWater(docs);
    await page.keyboard.press('Control+k');
    await page.getByTestId('command-palette-input').fill(filter);
    await expect(page.getByTestId('command-palette-count')).toHaveText(/\d/);
    await expect(page.getByTestId('command-palette-empty')).toHaveCount(0);
    await shootThis(page.getByTestId('commands-dialog'));
  });
}

test('builder/connect-dialog', async ({ page, docs }) => {
  const document = tutorialDiagram();
  await openStored(docs, document);
  await addWorkstation(docs);
  await applyEdits(docs);
  await page.getByTestId('inspector-connect').click();
  await page
    .locator('#connect-switch')
    .selectOption(
      document.nodes.find(
        ({ kind, label }) => kind === 'switch' && label === 'CORP',
      ).id,
    );
  await unfocus(page);
  await shootDialog(page);
});

test('builder/draft-history', async ({ page, docs }) => {
  const document = diagram('riverside-water');
  const draft = await docs.draft(document);
  let { etag } = draft;
  for (const summary of ['Added device', 'Updated device files-02']) {
    document.metadata.description += ` ${summary}.`;
    const stored = await docs.request.post(
      `${API}/builder/drafts/${draft.id}/snapshots`,
      { headers: { 'If-Match': etag }, data: { summary, document } },
    );
    expect(stored.ok(), await stored.text()).toBeTruthy();
    etag = stored.headers().etag;
  }
  const times = ['2026-11-03T03:02:47Z', '2026-11-03T03:09:21Z', SAVED_AT];
  docs.answers.change(`GET /builder/drafts/${draft.id}/snapshots`, (body) => ({
    ...body,
    snapshots: body.snapshots.map((snapshot, index) => ({
      ...snapshot,
      createdAt: times[index],
    })),
  }));
  await docs.open(draft, FIT);
  await docs.tool('history').click();
  await expect(page.getByTestId('history-row')).toHaveCount(times.length);
  await shootDialog(page);
});

test('builder/download-options', async ({ page, docs }) => {
  await openWater(docs);
  await docs.tool('download').click();
  await shootDialog(page);
});

test('builder/download-dialog', async ({ page, docs }) => {
  await openWater(docs);
  await docs.tool('download').click();
  await page.getByTestId('download-gexf').click();
  await expect(dialogOf(page)).toContainText('riverside-water.gexf');
  await shootDialog(page);
});

test('builder/download-topology-blockers', async ({ page, docs }) => {
  await openExpansion(docs);
  await docs.tool('download').click();
  await page.getByTestId('download-topology-yaml').click();
  await expect(dialogOf(page)).toContainText(
    'riverside-water-expansion.topology.yaml',
  );
  await shootDialog(page);
});

test('builder/layers-dialog', async ({ page, docs }) => {
  await tall(page, 2600);
  const { id, name: title, version } = await storeLayerSet(docs);
  const document = diagram('lakeside-treatment');
  document.layerSet = { name: title, source: { id, version } };
  await docs.open(await docs.draft(document), FIT);
  await page.getByTestId('inspector-layers-edit').click();
  await shootDialog(page);
});

test('builder/node-editor', async ({ page, docs }) => {
  await openWater(docs);
  await docs.select('plc-01');
  await page.getByTestId('inspector-node-editor').click();
  await shootDialog(page);
});

test('builder/node-editor-collapsed', async ({ page, docs }) => {
  await openWater(docs);
  await docs.select('edge-rtr');
  await page.getByTestId('inspector-node-editor').click();
  await page.getByTestId('node-editor-collapse-all').click();
  await shootDialog(page);
});

test('builder/node-editor-search', async ({ page, docs }) => {
  await openWater(docs);
  await docs.select('edge-rtr');
  await page.getByTestId('inspector-node-editor').click();
  await page.getByTestId('node-editor-search').fill('vlan');
  await shootDialog(page);
});

test('builder/template-editor', async ({ page, docs }) => {
  await openWater(docs);
  await docs.select('ws-01');
  await page.getByTestId('palette-new-template').click();
  await page.getByTestId('template-name').fill('Engineering workstation');
  await page
    .getByTestId('template-description')
    .fill('CORP workstation with CAD tools');
  await unfocus(page);
  await shootDialog(page);
});

test('builder/settings-dialog', async ({ page, docs }) => {
  await tall(page, 2600);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await openWater(docs, {});
  await page.getByTestId('editor-settings').click();
  await shootDialog(page);
});

test('builder/shortcuts-sheet', async ({ page, docs }) => {
  await openWater(docs);
  await page.getByTestId('editor-shortcuts').click();
  await shootDialog(page);
});

test('builder/shortcuts-customize', async ({ page, docs }) => {
  await openWater(docs);
  await page.getByTestId('editor-shortcuts').click();
  await page.getByTestId('shortcuts-customize').click();
  const row = page.getByTestId('shortcut-view.reset');
  const title = await row.locator('.builder-shortcuts__title').innerText();
  await page.getByTestId('shortcuts-filter').fill(title.toLowerCase());
  await row.getByTestId('shortcut-change').click();
  await page.getByTestId('shortcut-recorder-input').press('Alt+Shift+R');
  await shootDialog(page);
});

// --- scenarios ----------------------------------------------------------------

const scenario = (title, topology) => `apiVersion: phenix.sandia.gov/v2
kind: Scenario
metadata:
  name: ${title}
  annotations:
    topology: ${topology}
spec:
  apps: []
`;

// Opens the Scenarios dialog on a server with four scenarios.
async function openScenarios(docs) {
  await docs.config(example('metro-campus.topology.yaml'));
  await docs.config(scenario('corp-services', 'corp-services'));
  await docs.config(scenario('metro-campus', 'metro-campus'));
  await docs.config(scenario('riverside-ntp', 'riverside-water'));
  await openWater(docs);
  await docs.tool('scenario').click();
  await expect(docs.page.getByTestId(/^scenario-check-/)).toHaveCount(4);
}

test('builder/scenario-dialog', async ({ page, docs }) => {
  await openScenarios(docs);
  await page.getByTestId('scenario-check-riverside-ntp').check();
  await unfocus(page);
  await shootDialog(page);
});

test('builder/scenario-yaml-edit', async ({ page, docs }) => {
  await openScenarios(docs);
  await page.getByTestId('scenario-edit-riverside-ntp').click();
  await expect(page.getByTestId('scenario-editor-text')).toHaveValue(/apps/);
  await shootDialog(page);
});

test('builder/scenario-yaml-view', async ({ page, docs }) => {
  await openScenarios(docs);
  await page.getByTestId('scenario-view-riverside-water').click();
  await expect(page.getByTestId('scenario-editor-view')).toContainText('apps');
  await shootDialog(page);
});

// --- publishing -----------------------------------------------------------------

// The diagram at the end of the tutorial: with ws-03 and the scenario.
function finishedDiagram() {
  const document = tutorialDiagram();
  const like = document.nodes.find(({ label }) => label === 'ws-02');
  const link = document.edges.find((edge) => edge.sourceNodeId === like.id);
  const node = JSON.parse(
    JSON.stringify(like)
      .replaceAll('ws-02', 'ws-03')
      .replaceAll('10.10.20.102', '10.10.20.103'),
  );
  node.id = randomUUID();
  node.device.interfaces[0].id = randomUUID();
  document.nodes.push(node);
  document.edges.push({
    id: randomUUID(),
    sourceNodeId: node.id,
    sourceHandleId: node.device.interfaces[0].id,
    targetNodeId: link.targetNodeId,
    networkId: link.networkId,
  });
  document.scenarios = ['riverside-water'];

  return document;
}

// Opens the Publish dialog and waits until it says what publishing changes.
async function openPublish(docs, { experiment = '' } = {}) {
  const { page } = docs;
  await docs.tool('publish').click();
  if (experiment) {
    await page.getByTestId('publish-mode-experiment').check();
    await page.getByTestId('publish-experiment').fill(experiment);
    await page
      .getByTestId('publish-scenario-select')
      .selectOption('riverside-water');
  }
  const preview = page.getByTestId('publish-preview');
  await expect(preview).toContainText(experiment || 'riverside-water');
  await expect(preview).toHaveAttribute('aria-busy', 'false');
  await unfocus(page);
}

async function publish(docs) {
  const { page } = docs;
  await page.getByTestId('publish-submit').click();
  await page.getByTestId('confirm-accept').click();
  await expect(page.getByTestId('publish-result')).toBeVisible();
  await unfocus(page);
}

test('builder/publish-blocked', async ({ page, docs }) => {
  await openExpansion(docs);
  await docs.tool('publish').click();
  await expect(page.getByTestId('publish-preview-checks')).toBeVisible();
  await expect(page.getByTestId('publish-preview')).toHaveAttribute(
    'aria-busy',
    'false',
  );
  await shootDialog(page);
});

test('builder/publish-experiment', async ({ page, docs }) => {
  await tall(page, 1800);
  await openStored(docs, finishedDiagram());
  await openPublish(docs, { experiment: 'riverside-lab' });
  await shootDialog(page);
});

test('builder/publish-preview', async ({ page, docs }) => {
  await tall(page, 1800);
  await openStored(docs, renamed('riverside-water', 'riverside-water'));
  await openPublish(docs);
  const preview = page.getByTestId('publish-preview');
  await shootColumn(page, dialogOf(page), preview, preview, 0);
});

test('builder/quickstart-publish-confirm', async ({ page, docs }) => {
  await openStored(docs, finishedDiagram());
  await openPublish(docs);
  await page.getByTestId('publish-submit').click();
  await expect(page.getByTestId('builder-confirm')).toBeVisible();
  await shootDialog(page);
});

test('builder/publish-result', async ({ page, docs }) => {
  await openStored(docs, renamed('riverside-water', 'riverside-water'));
  await openPublish(docs);
  await publish(docs);
  await shootDialog(page);
});

test('builder/tutorial-publish-result', async ({ page, docs }) => {
  await docs.request.delete(`${API}/configs/Experiment/riverside-lab`);
  docs.tracker.config('Experiment', 'riverside-lab');
  await openStored(docs, finishedDiagram());
  await openPublish(docs, { experiment: 'riverside-lab' });
  await publish(docs);
  await shootDialog(page);
});

test('builder/tutorial-configs-tag', async ({ page, docs }) => {
  await docs.config(scenario('riverside-ntp', 'riverside-water'));
  await docs.experiment('riverside');
  await docs.experiment('riverside-lab');
  await publishDiagrams(docs);
  // The page says how long ago each config changed, and names its build.
  await page.clock.install({ time: '2026-11-03T03:20:00Z' });
  await page.route('**/version', (route) => route.abort());
  await openConfigs(page);
  const search = page.getByPlaceholder('Find a Config');
  await search.fill('riverside');
  await search.press('Escape');
  await unfocus(page);
  await expect(page.locator('tbody tr')).toHaveCount(5);
  await shootPage(page);
});

// --- import and upload ----------------------------------------------------------

test('builder/quickstart-import-dialog', async ({ docs }) => {
  const { page } = docs;
  await page.goto('/builder');
  await page.getByTestId('drafts-import').click();
  await page.getByTestId('import-name').selectOption('riverside-water');
  await expect(page.getByTestId('import-includes')).toBeVisible();
  await unfocus(page);
  await shootDialog(page);
});

test('builder/import-experiment-warnings', async ({ page, docs }) => {
  await docs.experiment('riverside');
  await page.goto('/builder');
  await page.getByTestId('drafts-import').click();
  await page.getByTestId('import-kind').selectOption('experiment');
  await page.getByTestId('import-name').selectOption('riverside');
  await page.getByTestId('import-submit').click();
  await expect(page.getByTestId('import-warnings')).toBeVisible();
  await shootDialog(page);
});

async function openUpload(page) {
  await page.goto('/builder');
  await page.getByTestId('drafts-upload').click();
}

test('builder/upload-dialog', async ({ page }) => {
  await openUpload(page);
  await page
    .getByTestId('upload-file')
    .setInputFiles(exampleFile('pump-station.builder.json'));
  await shootDialog(page);
});

test('builder/upload-legacy', async ({ page }) => {
  await openUpload(page);
  await page.locator('input[name="upload-source"][value="legacy"]').check();
  await page.getByTestId('upload-legacy-file').setInputFiles({
    name: 'sample.xml',
    mimeType: 'text/xml',
    buffer: readFileSync(
      path.resolve(__dirname, '../tests/fixtures/legacy-sample.xml'),
    ),
  });
  await unfocus(page);
  await shootDialog(page);
});

// The server cannot list its disk images without minimega. The answer is that
// of a server which has none of them (see builder_package.go).
test('builder/package-upload', async ({ page, docs }) => {
  docs.answers.change('POST /builder/package/resolve', (body) => ({
    ...body,
    dependencies: body.dependencies.map((dependency) =>
      dependency.kind === 'image'
        ? {
            ...dependency,
            status: 'missing',
            detail: dependency.detail.replace(
              /^[^.]*\./,
              'This server has no disk image of this name.',
            ),
          }
        : dependency,
    ),
  }));
  await openUpload(page);
  await page
    .getByTestId('upload-file')
    .setInputFiles(exampleFile('pump-station.package.yaml'));
  await page.getByTestId('upload-submit').click();
  await expect(page.getByTestId('upload-package')).toBeVisible();
  await shootDialog(page);
});

test('builder/template-import', async ({ page }) => {
  await page.goto('/builder');
  await page.getByTestId('drafts-tab-templates').click();
  await page.getByTestId('templates-import').click();
  await page
    .getByTestId('template-import-file')
    .setInputFiles(exampleFile('node-templates.yaml'));
  await expect(page.getByTestId('template-import-summary')).toBeVisible();
  await shootDialog(page);
});

// --- icons ----------------------------------------------------------------------

test('builder/icon-preview', async ({ page, docs }) => {
  await openLanding(docs, 'icons');
  await page.locator('#icons-tab-show').selectOption('server');
  await page.getByTestId('icon-preview-pump').click();
  await shootDialog(page);
});

async function openCustomIcons(docs, document) {
  const { page } = docs;
  await storeIcons(docs);
  await docs.open(await docs.draft(document), FIT);
  await docs.select('edge-rtr');
  await page.getByTestId('inspector-icon').click();
  await page.getByTestId('inspector-icon-item-custom-icon').click();
  await expect(page.getByTestId('icon-library-list')).toBeVisible();
}

test('builder/custom-icons-dialog', async ({ page, docs }) => {
  await openCustomIcons(docs, diagram('riverside-water'));
  await shootDialog(page);
});

test('builder/icons-selected', async ({ page, docs }) => {
  await tall(page, 1200);
  const document = diagram('riverside-water');
  document.icons = {
    gauge: { data: await iconData(page, '#0891b2') },
    tank: { data: await iconData(page, '#65a30d') },
  };
  await openCustomIcons(docs, document);
  for (const select of await page.getByTestId('icon-select').all()) {
    await select.check();
  }
  await unfocus(page);
  await shootDialog(page);
});
