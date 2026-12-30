// @vitest-environment happy-dom
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import Buefy from 'buefy';
import YAML from 'js-yaml';
import ConfigsEditor from '@/components/configs/ConfigsEditor.vue';
import axiosInstance from '@/utils/axios.js';
import { useErrorNotification } from '@/utils/errorNotif';
import { openNotification } from '@/utils/notify.js';

const role = {
  apiVersion: 'phenix.sandia.gov/v1',
  kind: 'Role',
  metadata: { name: 'viewer' },
  spec: { policies: [] },
};

vi.mock('@/utils/axios.js', () => ({
  default: {
    get: vi.fn(() => Promise.resolve({ data: structuredClone(role) })),
    put: vi.fn(() => Promise.resolve({ data: {} })),
    post: vi.fn(() => Promise.resolve({ data: {} })),
  },
}));
vi.mock('@/utils/errorNotif', () => ({ useErrorNotification: vi.fn() }));
vi.mock('@/utils/notify.js', () => ({ openNotification: vi.fn() }));

const phenixStore = vi.hoisted(() => ({ username: 'alice', role: null }));
vi.mock('@/store.js', () => ({ usePhenixStore: () => phenixStore }));

// A role with one policy: the verbs on the configs of the names.
function configsRole(verbs, names = ['*/*']) {
  return {
    policies: [{ resources: ['configs'], resourceNames: names, verbs }],
  };
}

// Mounts the editor with the real Buefy and without the Ace editor.
function mountEditor(props) {
  return mount(ConfigsEditor, {
    attachTo: document.body,
    props,
    global: { plugins: [Buefy], stubs: { AceEditor: true } },
  });
}

describe('ConfigsEditor heading', () => {
  test('editing a config focuses a heading that names it', async () => {
    const wrapper = mountEditor({
      mode: 'edit',
      editorConfig: structuredClone(role),
    });
    await flushPromises();

    const heading = wrapper.get('h1');
    expect(heading.text()).toBe('Edit Role/viewer');
    expect(heading.attributes('tabindex')).toBe('-1');
    expect(document.activeElement).toBe(heading.element);
  });

  test('a new config focuses the New config heading', async () => {
    const wrapper = mountEditor({ mode: 'create' });
    await flushPromises();

    const heading = wrapper.get('h1');
    expect(heading.text()).toBe('New config');
    expect(document.activeElement).toBe(heading.element);
  });

  test('the editor says how to leave it with the keyboard', async () => {
    const wrapper = mountEditor({ mode: 'create' });
    await flushPromises();

    expect(wrapper.get('p.help').text()).toContain(
      'Escape to leave it (twice in Vim mode)',
    );
  });
});

describe('ConfigsEditor save', () => {
  test('saving a renamed config reports the new name', async () => {
    const wrapper = mountEditor({
      mode: 'edit',
      editorConfig: structuredClone(role),
    });
    await flushPromises();
    vi.spyOn(wrapper.vm.$buefy.dialog, 'confirm').mockImplementation((opts) =>
      opts.onConfirm(),
    );

    wrapper.vm.config.str = wrapper.vm.config.str.replace(
      'name: viewer',
      'name: auditor',
    );
    wrapper.vm.saveConfig('yaml');
    await flushPromises();

    expect(axiosInstance.put).toHaveBeenCalledWith(
      'configs/Role/viewer',
      expect.any(String),
      expect.anything(),
    );
    expect(wrapper.emitted('is-done').at(-1)).toEqual([
      'config Role/viewer has been edited',
      'Role/auditor',
    ]);
  });
});

// The text of the notification that openNotification opened last.
function notificationText() {
  const { message } = openNotification.mock.calls.at(-1)[0];
  return mount({ render: () => message }).text();
}

// The editor's Validate button.
function validateButton(wrapper) {
  return wrapper.findAll('button').find((b) => b.text() === 'Validate');
}

describe('ConfigsEditor validate', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    phenixStore.role = configsRole(['create', 'get', 'update']);
  });
  afterEach(() => {
    phenixStore.role = null;
  });

  test.each(['create', 'edit'])(
    'the %s mode has a Validate button that does not submit a form',
    async (mode) => {
      const wrapper = mountEditor({
        mode,
        editorConfig: mode === 'edit' ? structuredClone(role) : undefined,
      });
      await flushPromises();

      const button = validateButton(wrapper);
      expect(button?.element.tagName).toBe('BUTTON');
      expect(button.attributes('type')).toBe('button');
      expect(button.attributes('disabled')).toBeUndefined();
    },
  );

  // The validation is a dry run of a create, which the server refuses
  // without configs create on the config.
  test.each([
    ['create', ['get', 'update'], ['*/*'], false],
    ['create', ['create'], ['Topology/*'], true],
    ['edit', ['get', 'update'], ['*/*'], false],
    ['edit', ['get', 'create'], ['Topology/*'], false],
    ['edit', ['get', 'create'], ['Role/viewer'], true],
  ])(
    'in %s mode, a role with configs %j on %j has a Validate button: %s',
    async (mode, verbs, names, shown) => {
      phenixStore.role = configsRole(verbs, names);
      const wrapper = mountEditor({
        mode,
        editorConfig: mode === 'edit' ? structuredClone(role) : undefined,
      });
      await flushPromises();

      expect(validateButton(wrapper) !== undefined).toBe(shown);
    },
  );

  test('a valid config shows its notes and warnings, and saves nothing', async () => {
    axiosInstance.post.mockResolvedValueOnce({
      data: {
        kind: 'Role',
        name: 'viewer',
        action: 'update',
        notes: ['would update role/viewer'],
        warnings: ['host missing in app ntp not in topology'],
      },
    });
    const wrapper = mountEditor({
      mode: 'edit',
      editorConfig: structuredClone(role),
    });
    await flushPromises();

    await validateButton(wrapper).trigger('click');
    await flushPromises();

    expect(axiosInstance.post).toHaveBeenCalledWith(
      'configs?dryRun=true',
      expect.any(String),
      { headers: { 'Content-Type': 'application/json' } },
    );
    expect(JSON.parse(axiosInstance.post.mock.calls[0][1])).toEqual(role);
    expect(axiosInstance.put).not.toHaveBeenCalled();
    expect(wrapper.emitted('is-done')).toBeUndefined();

    expect(openNotification).toHaveBeenCalledTimes(1);
    expect(openNotification.mock.calls[0][0]).toMatchObject({
      type: 'is-warning',
      indefinite: true,
      ariaCloseLabel: 'Dismiss',
    });
    const text = notificationText();
    expect(text).toContain('config Role/viewer is valid');
    expect(text).toContain('would update role/viewer');
    expect(text).toContain('1 warning:');
    expect(text).toContain('host missing in app ntp not in topology');
  });

  test('a valid config with nothing to note shows a success notice that closes itself', async () => {
    axiosInstance.post.mockResolvedValueOnce({
      data: {
        kind: 'Role',
        name: 'viewer',
        action: 'create',
        notes: [],
        warnings: [],
      },
    });
    const wrapper = mountEditor({ mode: 'create' });
    await flushPromises();

    await validateButton(wrapper).trigger('click');
    await flushPromises();

    expect(openNotification.mock.calls[0][0]).toMatchObject({
      type: 'is-success',
      indefinite: false,
    });
    expect(notificationText()).toBe('config TODO/TODO is valid');
  });

  test.each([
    [
      'fails validation',
      {
        cause: 'the raw error',
        metadata: { validation: 'metadata (line 4): bad name' },
      },
      'metadata (line 4): bad name',
    ],
    [
      'is refused for another reason',
      {
        message: 'unable to create new config',
        cause: 'topology "plant" cannot be used in an experiment',
        code: 'invalid_request',
      },
      'topology "plant" cannot be used in an experiment',
    ],
  ])('a config that %s opens the error dialog', async (_, data, shown) => {
    axiosInstance.post.mockRejectedValueOnce({
      response: { status: 400, data },
    });
    const wrapper = mountEditor({
      mode: 'edit',
      editorConfig: structuredClone(role),
    });
    await flushPromises();

    await validateButton(wrapper).trigger('click');
    await flushPromises();

    const errors = document.querySelector(
      'textarea[aria-label="Validation errors"]',
    );
    expect(errors?.value).toBe(shown);
    expect(document.querySelector('.modal-card-title')?.textContent).toBe(
      'Validation Error',
    );
    expect(openNotification).not.toHaveBeenCalled();
    expect(useErrorNotification).not.toHaveBeenCalled();
  });

  test('a check that the role may not make uses the error notification', async () => {
    const refusal = {
      response: { status: 403, data: { message: 'no', cause: 'forbidden' } },
    };
    axiosInstance.post.mockRejectedValueOnce(refusal);
    const wrapper = mountEditor({ mode: 'create' });
    await flushPromises();

    await validateButton(wrapper).trigger('click');
    await flushPromises();

    expect(useErrorNotification).toHaveBeenCalledWith(refusal);
    expect(openNotification).not.toHaveBeenCalled();
  });
});

// specs holds the embedded schema files the server serves at
// GET /schemas/{version}, keyed by version.
const specs = Object.fromEntries(
  ['v1', 'v2'].map((version) => [
    version,
    YAML.load(
      readFileSync(
        resolve(
          import.meta.dirname,
          `../../go/types/version/schemas/${version}.yaml`,
        ),
        'utf8',
      ),
    ),
  ]),
);

// serveSchemas answers the editor's schema requests as the server does: the
// whole spec of a version, or one kind's schema from that version's file.
function serveSchemas(url) {
  const [, first, second] = url.split('/');
  const spec = specs[second ?? first];
  const data = second ? spec?.components.schemas[first] : spec;
  if (!data) {
    return Promise.reject(new Error(`no schema for ${url}`));
  }
  return Promise.resolve({ data });
}

// Runs the component's options against a plain object, without a mount.
function newConfigsEditor() {
  const vm = ConfigsEditor.data();
  for (const [name, method] of Object.entries(ConfigsEditor.methods)) {
    vm[name] = method.bind(vm);
  }
  return vm;
}

async function updateTemplate(vm, config) {
  await vm.updateConfigTemplate(config);
}

describe('ConfigsEditor config templates', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    axiosInstance.get.mockImplementation(serveSchemas);
  });

  // Put back the mock's first answer, the role, for the other tests.
  afterEach(() => axiosInstance.get.mockReset());

  test.each([
    ['Experiment', 'v1'],
    ['Topology', 'v1'],
    ['Image', 'v1'],
    ['User', 'v1'],
    ['Role', 'v1'],
    ['Scenario', 'v2'],
  ])(
    'samples a %s from the schemas of its own version, %s',
    async (kind, version) => {
      const vm = newConfigsEditor();
      const config = {
        apiVersion: `phenix.sandia.gov/${version}`,
        kind,
        metadata: { name: 'TODO' },
        spec: {},
      };

      await updateTemplate(vm, config);

      expect(useErrorNotification).not.toHaveBeenCalled();
      expect(axiosInstance.get.mock.calls.map(([url]) => url)).toEqual([
        `schemas/${version}`,
        `schemas/${kind}/${version}`,
      ]);
      expect(Object.keys(config.spec)).not.toHaveLength(0);
      expect(vm.config.str).toContain(`kind: ${kind}`);
      expect(vm.editor.isLoading).toBe(false);
      expect(vm.pastConfigKind).toBe(kind);
    },
  );

  test('resolves an experiment scenario from the v1 schemas', async () => {
    const vm = newConfigsEditor();
    const config = {
      apiVersion: 'phenix.sandia.gov/v1',
      kind: 'Experiment',
      metadata: { name: 'TODO' },
      spec: {},
    };

    await updateTemplate(vm, config);

    expect(config.spec.scenario.apps[0].name).toBe('example-app');
    expect(config.spec.topology.nodes).toHaveLength(1);
  });

  test('reports a version without schemas and stops loading', async () => {
    const vm = newConfigsEditor();
    const config = {
      apiVersion: 'phenix.sandia.gov/v9',
      kind: 'Topology',
      metadata: { name: 'TODO' },
      spec: {},
    };

    await updateTemplate(vm, config);

    // the full schema and the kind's schema are asked for together
    expect(axiosInstance.get).toHaveBeenCalledTimes(2);
    expect(useErrorNotification).toHaveBeenCalledTimes(1);
    expect(vm.editor.isLoading).toBe(false);
  });
});

describe('ConfigsEditor Vim mode', () => {
  afterEach(() => {
    phenixStore.username = 'alice';
  });

  const vimSwitch = (wrapper) =>
    wrapper
      .findAll('.field')
      .find((field) => field.find('label').text() === 'Vim Mode')
      .find('input[type="checkbox"]');

  // opens the editor, turns Vim mode on, and closes it again
  async function turnVimOn() {
    const wrapper = mountEditor({ mode: 'create' });
    await flushPromises();
    await vimSwitch(wrapper).setValue(true);
    expect(vimSwitch(wrapper).element.checked).toBe(true);
    wrapper.unmount();
  }

  test('stays on for the user who turned it on', async () => {
    await turnVimOn();
    const again = mountEditor({ mode: 'create' });
    await flushPromises();
    expect(vimSwitch(again).element.checked).toBe(true);
  });

  test('stays off for another user of the browser', async () => {
    await turnVimOn();
    phenixStore.username = 'bob';
    const other = mountEditor({ mode: 'create' });
    await flushPromises();
    expect(vimSwitch(other).element.checked).toBe(false);
  });

  test('takes the setting that older versions kept for every user once', async () => {
    localStorage.setItem('null.vimMode', 'true');
    const first = mountEditor({ mode: 'create' });
    await flushPromises();
    expect(vimSwitch(first).element.checked).toBe(true);
    await vimSwitch(first).setValue(false);
    first.unmount();

    const again = mountEditor({ mode: 'create' });
    await flushPromises();
    expect(vimSwitch(again).element.checked).toBe(false);
  });
});
