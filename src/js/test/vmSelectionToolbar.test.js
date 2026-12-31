// The running experiment's selection toolbar on its own: the actions it offers
// on the selected VMs, and what it asks the page for.
import { flushPromises } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { modules, rbac, resetMocks } = await vi.hoisted(
  () => import('./helpers/mocks.js'),
);
vi.mock('@/utils/rbac.js', modules.rbac);

import VmSelectionToolbar from '@/components/experiment/VmSelectionToolbar.vue';
import { denyOnly } from './helpers/permissions.js';
import {
  byLabel,
  mountComponent,
  textOf,
  tooltipButtons,
} from './helpers/mount.js';

beforeEach(() => resetMocks());

const render = (props = {}) =>
  mountComponent(VmSelectionToolbar, {
    props: { selected: ['web', 'db'], experiment: 'demo', ...props },
  });

const labels = (wrapper) =>
  wrapper.findAll('button[aria-label]').map((b) => b.attributes('aria-label'));

// the items of the Recording menu
const menuItems = (wrapper) => wrapper.findAll('[role="menuitem"]');

// the greyed buttons and menu items, each with its reason
const greyed = (wrapper) => [
  ...tooltipButtons(wrapper)
    .filter((button) => button.disabled)
    .map(({ label, tooltip }) => [label, tooltip]),
  ...menuItems(wrapper)
    .filter((item) => item.attributes('aria-disabled') === 'true')
    .map((item) => [
      item.attributes('aria-label'),
      textOf(item.findComponent({ name: 'BTooltip' }).vm.$refs.content),
    ]),
];

describe('the actions it offers', () => {
  it('offers the main actions, or the modify state actions in their place', async () => {
    expect(labels(await render())).toEqual([
      'Start selected VMs',
      'Pause selected VMs',
      'Create memory snapshots of selected VMs',
      'Create backing images for selected VMs',
      'Create snapshots of selected VMs',
      'Modify state of selected VMs',
      'Recording of selected VMs',
    ]);
    expect(labels(await render({ modifyOpen: true }))).toEqual([
      'Redeploy selected VMs',
      'Reset disk state of selected VMs',
      'Restart selected VMs',
      'Shut down selected VMs',
      'Kill selected VMs',
      'Close state actions',
    ]);
  });

  it.each([
    ['Start selected VMs', ['vms/start', 'update', 'demo/db'], false, 7],
    ['Record selected VMs', ['vms/recordings', 'create', 'demo/db'], false, 7],
    [
      'Stop recording of selected VMs',
      ['vms/recordings', 'delete', 'demo/db'],
      false,
      7,
    ],
    ['Kill selected VMs', ['vms', 'delete', 'demo/db'], true, 6],
  ])(
    'greys out %s for a role without its permission on one VM, and names it',
    async (label, perm, modifyOpen, count) => {
      rbac.allowed = denyOnly(perm);
      const wrapper = await render({ modifyOpen });
      expect(labels(wrapper)).toHaveLength(count);
      // the rest stay enabled, and the modify state button whatever the role
      expect(greyed(wrapper)).toEqual([
        [
          label,
          `Your role does not permit this action (${perm[0]} ${perm[1]})`,
        ],
      ]);
      await byLabel(wrapper, label).trigger('click');
      expect(wrapper.emitted('act')).toBeUndefined();
    },
  );
});

describe('the recording actions', () => {
  const TOO_OLD = 'requires minimega 3.4.0 or later; the head node runs 3.3.0';
  const NO_PAUSE = 'requires minimega 3.6.0 or later; the head node runs 3.4.0';
  const RECORD = 'Record selected VMs';
  const PAUSE = 'Pause recording of selected VMs';
  const RESUME = 'Resume recording of selected VMs';

  it('are the items of one menu, each with its icon and its text', async () => {
    const wrapper = await render();
    const trigger = byLabel(wrapper, 'Recording of selected VMs');
    expect(textOf(trigger)).toBe('Recording');
    expect(
      trigger.findAll('[data-icon]').map((i) => i.attributes('data-icon')),
    ).toEqual(['video', 'caret-down']);
    // the button is the Tab stop, and not also Buefy's box around it
    expect(wrapper.find('.dropdown-trigger').attributes('tabindex')).toBe('-1');
    // named, and not modal: ARIA allows aria-modal only for a dialog
    expect(wrapper.find('.dropdown-content').attributes()).toMatchObject({
      role: 'menu',
      'aria-label': 'Recording of selected VMs',
    });
    expect(
      wrapper.find('.dropdown-content').attributes('aria-modal'),
    ).toBeUndefined();
    expect(
      menuItems(wrapper).map((item) => [
        textOf(item.find('.tooltip-trigger')),
        item.find('[data-icon]').attributes('data-icon'),
        item.attributes('aria-label'),
      ]),
    ).toEqual([
      ['Record', 'video', RECORD],
      ['Pause recording', 'circle-pause', PAUSE],
      ['Resume recording', 'video', RESUME],
      ['Stop recording', 'video-slash', 'Stop recording of selected VMs'],
    ]);
  });

  it('gives way to the modify state actions, and comes back with its name', async () => {
    const wrapper = await render();
    await wrapper.setProps({ modifyOpen: true });
    expect(menuItems(wrapper)).toEqual([]);
    await wrapper.setProps({ modifyOpen: false });
    expect(menuItems(wrapper)).toHaveLength(4);
    // named, and not modal: ARIA allows aria-modal only for a dialog
    expect(wrapper.find('.dropdown-content').attributes()).toMatchObject({
      role: 'menu',
      'aria-label': 'Recording of selected VMs',
    });
    expect(
      wrapper.find('.dropdown-content').attributes('aria-modal'),
    ).toBeUndefined();
  });

  it.each([
    ['Enter', 'keydown.enter'],
    ['Space', 'keydown.space'],
  ])('takes an item with the %s key', async (_, event) => {
    const wrapper = await render();
    await byLabel(wrapper, PAUSE).trigger(event);
    expect(wrapper.emitted('act')).toEqual([['pauseRecording']]);
  });

  it('takes no greyed item with a key', async () => {
    const recordingSupport = { available: false, reason: TOO_OLD };
    const wrapper = await render({ recordingSupport });
    for (const event of ['keydown.enter', 'keydown.space']) {
      await byLabel(wrapper, RECORD).trigger(event);
    }
    expect(wrapper.emitted('act')).toBeUndefined();
  });

  it('shows the reason of a greyed item while the item has the focus', async () => {
    const recordingSupport = { available: false, reason: TOO_OLD };
    const wrapper = await render({ recordingSupport });
    const STOP = 'Stop recording of selected VMs';
    // open, and so in front of the page: the tooltip is on the page body
    const shown = (label) =>
      byLabel(wrapper, label).findComponent({ name: 'BTooltip' }).vm.isActive;
    expect(shown(RECORD)).toBe(false);
    await byLabel(wrapper, RECORD).trigger('focus');
    expect(shown(RECORD)).toBe(true);

    // an item that can be taken has no reason to show
    await byLabel(wrapper, RECORD).trigger('blur');
    await byLabel(wrapper, STOP).trigger('focus');
    expect([shown(RECORD), shown(STOP)]).toEqual([false, false]);
  });

  it('does not hold the scroll of the page while the menu is open', async () => {
    const wrapper = await render();
    wrapper.findComponent({ name: 'BDropdown' }).vm.isActive = true;
    await flushPromises();
    expect(wrapper.find('.dropdown').classes()).toContain('is-active');
    // Buefy keeps this class when the toolbar goes away with the menu open
    expect(document.documentElement.className).not.toContain('is-clipped');
  });

  it('tells a screen reader why an item is greyed out', async () => {
    const recordingSupport = { available: false, reason: TOO_OLD };
    const wrapper = await render({ recordingSupport });
    expect(byLabel(wrapper, RECORD).attributes('aria-description')).toBe(
      `Cannot record: ${TOO_OLD}`,
    );
    expect(
      byLabel(wrapper, 'Stop recording of selected VMs').attributes(
        'aria-description',
      ),
    ).toBeUndefined();
  });

  it.each([
    ['is not known', null, []],
    ['is complete', { available: true, pause: true }, []],
    [
      'has no pause',
      { available: true, pause: false, pauseReason: NO_PAUSE },
      [
        [PAUSE, `Cannot pause recording: ${NO_PAUSE}`],
        [RESUME, `Cannot resume recording: ${NO_PAUSE}`],
      ],
    ],
    [
      'is missing',
      {
        available: false,
        reason: TOO_OLD,
        pause: false,
        pauseReason: NO_PAUSE,
      },
      [
        [RECORD, `Cannot record: ${TOO_OLD}`],
        [PAUSE, `Cannot pause recording: ${TOO_OLD}`],
        [RESUME, `Cannot resume recording: ${TOO_OLD}`],
      ],
    ],
  ])(
    'are greyed out with the reason when the support of minimega %s',
    async (_, recordingSupport, expected) => {
      const wrapper = await render({ recordingSupport });
      expect(greyed(wrapper)).toEqual(expected);
      for (const [label] of expected) {
        await byLabel(wrapper, label).trigger('click');
      }
      expect(wrapper.emitted('act')).toBeUndefined();
    },
  );

  it('say the missing permission before the missing support', async () => {
    rbac.allowed = denyOnly(['vms/recordings', 'create', 'demo/db']);
    const recordingSupport = { available: false, reason: TOO_OLD };
    expect(greyed(await render({ recordingSupport }))[0]).toEqual([
      RECORD,
      'Your role does not permit this action (vms/recordings create)',
    ]);
  });
});

describe('what it asks the page for', () => {
  it.each([
    ['Start selected VMs', false, 'start'],
    ['Create backing images for selected VMs', false, 'commit'],
    ['Record selected VMs', false, 'record'],
    ['Pause recording of selected VMs', false, 'pauseRecording'],
    ['Resume recording of selected VMs', false, 'resumeRecording'],
    ['Stop recording of selected VMs', false, 'stopRecording'],
    ['Reset disk state of selected VMs', true, 'resetDisk'],
    ['Kill selected VMs', true, 'kill'],
  ])('takes "%s" as the %s action', async (label, modifyOpen, action) => {
    const wrapper = await render({ modifyOpen });
    await byLabel(wrapper, label).trigger('click');
    expect(wrapper.emitted('act')).toEqual([[action]]);
  });

  it('opens and closes the modify state actions', async () => {
    const wrapper = await render();
    await byLabel(wrapper, 'Modify state of selected VMs').trigger('click');
    await wrapper.setProps({ modifyOpen: true });
    await byLabel(wrapper, 'Close state actions').trigger('click');
    expect(wrapper.emitted('update:modifyOpen')).toEqual([[true], [false]]);
    expect(wrapper.emitted('act')).toBeUndefined();
  });
});
