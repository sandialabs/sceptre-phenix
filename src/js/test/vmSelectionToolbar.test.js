// The running experiment's selection toolbar on its own: the actions it offers
// on the selected VMs, and what it asks the page for.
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

describe('the actions it offers', () => {
  it('offers the main actions, or the modify state actions in their place', async () => {
    expect(labels(await render())).toEqual([
      'Start selected VMs',
      'Pause selected VMs',
      'Create memory snapshots of selected VMs',
      'Create backing images for selected VMs',
      'Create snapshots of selected VMs',
      'Modify state of selected VMs',
      'Record selected VMs',
      'Pause recording of selected VMs',
      'Resume recording of selected VMs',
      'Stop recording of selected VMs',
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
    ['Start selected VMs', ['vms/start', 'update', 'demo/db'], false, 10],
    ['Record selected VMs', ['vms/recordings', 'create', 'demo/db'], false, 10],
    [
      'Stop recording of selected VMs',
      ['vms/recordings', 'delete', 'demo/db'],
      false,
      10,
    ],
    ['Kill selected VMs', ['vms', 'delete', 'demo/db'], true, 6],
  ])(
    'greys out %s for a role without its permission on one VM, and names it',
    async (label, perm, modifyOpen, count) => {
      rbac.allowed = denyOnly(perm);
      const wrapper = await render({ modifyOpen });
      expect(labels(wrapper)).toHaveLength(count);
      const states = tooltipButtons(wrapper);
      const denied = states.find((t) => t.label === label);
      expect(denied).toMatchObject({
        disabled: true,
        tooltip: `Your role does not permit this action (${perm[0]} ${perm[1]})`,
      });
      // the rest stay enabled, and the modify state button whatever the role
      expect(states.filter((t) => t.disabled)).toHaveLength(1);
      await denied.control.trigger('click');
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

  // the greyed buttons and the tooltip of each
  const greyed = (wrapper) =>
    tooltipButtons(wrapper)
      .filter((button) => button.disabled)
      .map(({ label, tooltip }) => [label, tooltip]);

  it('say their text, as two of them have the same icon', async () => {
    const wrapper = await render();
    expect(
      wrapper
        .findAll('button')
        .filter((button) => textOf(button))
        .map((button) => [
          textOf(button),
          button.find('[data-icon]').attributes('data-icon'),
        ]),
    ).toEqual([
      ['Record', 'video'],
      ['Pause recording', 'circle-pause'],
      ['Resume recording', 'video'],
      ['Stop recording', 'video-slash'],
    ]);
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
