// Which VM actions the running experiment page offers, for which VM states and
// roles, and how it colors a VM's state.
import fc from 'fast-check';
import { describe, expect, it } from 'vitest';

import {
  CAPTURE_ICON,
  POWER_ACTIONS,
  ROW_ACTIONS,
  rowActionNames,
  rowSwapOf,
  TOOL_ACTIONS,
  VM_ACTIONS,
  VM_ACTION_CONFIRMS,
  captureTargets,
  partitionVMsForAction,
  recordingActionNames,
  skippedVMsText,
  vmActionState,
  vmActionStates,
  vmButtonStates,
  vlanAlias,
  vmInterfaces,
  vmStateInfo,
  vmStateType,
} from '@/components/experiment/vmActions.js';
import { applyStopCaptureUpdate } from '@/utils/captures.js';
import {
  allowAll,
  allowOnly,
  denyAll,
  denyOnly,
} from './helpers/permissions.js';

const running = {
  name: 'vm1',
  state: 'RUNNING',
  running: true,
  snapshot: true,
  ccActive: true,
};
const paused = { ...running, state: 'PAUSED', running: false };
const quit = { ...running, state: 'QUIT', running: false };
const persistent = { ...running, snapshot: false };
const agentless = { ...running, ccActive: false };
const busy = { ...running, busy: true };
// a do-not-boot VM that minimega has not launched
const notBooted = { ...running, state: '', running: false, dnb: true };

const NOT_RUNNING = 'the VM is not running';
const ALREADY_RUNNING = 'the VM is already running';
const PAUSED = 'the VM is paused. Resume paused VMs first';
const NO_SNAPSHOTS = 'the VM does not have snapshots enabled';
const NO_AGENT = 'it needs an active miniccc agent in the VM';
const BUSY = 'the VM is busy with another action';
const NOT_LAUNCHED =
  'the VM is set to not boot, so minimega did not launch it. Redeploy the VM to launch it';

// Why each details-modal action is ruled out by VM state; a busy VM takes none.
// The capture rules are in 'capture all interfaces' and 'rowActionNames'.
const STATES = {
  running,
  paused,
  'shut down': quit,
  persistent,
  agentless,
  busy,
  'not booted': notBooted,
};
const RULES = {
  start: {
    running: ALREADY_RUNNING,
    persistent: ALREADY_RUNNING,
    agentless: ALREADY_RUNNING,
    'not booted': NOT_LAUNCHED,
  },
  pause: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    'not booted': NOT_RUNNING,
  },
  restart: {
    paused: PAUSED,
    'shut down': NOT_RUNNING,
    'not booted': NOT_RUNNING,
  },
  shutdown: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    'not booted': NOT_RUNNING,
  },
  kill: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    'not booted': NOT_RUNNING,
  },
  redeploy: {},
  resetDisk: { paused: PAUSED, persistent: NO_SNAPSHOTS },
  snapshot: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    persistent: NO_SNAPSHOTS,
    'not booted': NOT_RUNNING,
  },
  screenshot: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    'not booted': NOT_RUNNING,
  },
  commit: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    persistent: NO_SNAPSHOTS,
    'not booted': NOT_RUNNING,
  },
  memorySnapshot: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    'not booted': NOT_RUNNING,
  },
  portForward: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    agentless: NO_AGENT,
    'not booted': NOT_RUNNING,
  },
  cdrom: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    'not booted': NOT_RUNNING,
  },
  mount: {
    paused: NOT_RUNNING,
    'shut down': NOT_RUNNING,
    agentless: NO_AGENT,
    'not booted': NOT_RUNNING,
  },
};
const RULE_ROWS = Object.entries(RULES).flatMap(([action, blocked]) =>
  Object.keys(STATES).map((state) => {
    const reason = state === 'busy' ? BUSY : (blocked[state] ?? null);
    return { action, state, reason, outcome: reason ?? 'allowed' };
  }),
);

// how each action's tooltip starts when the action is ruled out
const RULED_OUT = {
  start: 'Cannot start',
  pause: 'Cannot pause',
  restart: 'Cannot restart',
  shutdown: 'Cannot shut down',
  kill: 'Cannot kill',
  redeploy: 'Cannot redeploy',
  resetDisk: 'Cannot reset disk',
  snapshot: 'Cannot snapshot',
  screenshot: 'Cannot save a screenshot',
  commit: 'Cannot create a backing image',
  memorySnapshot: 'Cannot create a memory snapshot',
  portForward: 'Cannot forward a port',
  cdrom: 'Cannot insert a CD-ROM',
  mount: 'Cannot mount disk',
};

// the actions the page takes on a selection of VMs
const SELECTION_ACTIONS = [
  'start',
  'pause',
  'restart',
  'shutdown',
  'kill',
  'redeploy',
  'resetDisk',
  'snapshot',
  'commit',
  'memorySnapshot',
];

// a VM in any mix of the states the rules read, on a few interfaces
const networkArb = fc.constantFrom(
  'dmz (1)',
  'MGMT (2)',
  'disconnected',
  'plain',
  '',
);
const vmArb = fc.record({
  name: fc.constantFrom('a', 'b', 'c', 'd'),
  state: fc.oneof(
    fc.constantFrom('RUNNING', 'paused', 'Paused', 'QUIT', 'BUILDING', ''),
    fc.string({ maxLength: 8 }),
  ),
  running: fc.boolean(),
  snapshot: fc.boolean(),
  ccActive: fc.boolean(),
  busy: fc.boolean(),
  cdRom: fc.constantFrom(undefined, '/iso/a.iso'),
  networks: fc.array(networkArb, { maxLength: 3 }),
  captures: fc.array(fc.record({ interface: fc.nat(3) }), { maxLength: 3 }),
});
const actionArb = fc.constantFrom(...Object.keys(VM_ACTIONS));

describe('the state rules', () => {
  it('cover every action of the details modal', () => {
    expect(Object.keys(RULES).sort()).toEqual(
      [...POWER_ACTIONS, ...TOOL_ACTIONS].sort(),
    );
  });

  // the button for one VM keeps a ruled out action visible with the reason,
  // and a selection skips the VM for it
  it.each(RULE_ROWS)(
    '$action on a $state VM: $outcome',
    ({ action, state, reason }) => {
      const vm = STATES[state];
      const button = vmActionState(action, vm, {
        can: allowAll,
        features: ['vm-mount'],
      });
      expect(button.permitted).toBe(true);
      expect(button.disabled).toBe(reason !== null);
      expect(button.reason).toBe(reason && `${RULED_OUT[action]}: ${reason}`);
      expect(partitionVMsForAction(action, vm.name, [vm]).skipped).toEqual(
        reason ? [{ reason, names: [vm.name] }] : [],
      );
    },
  );

  it('give every button a reason exactly when it is disabled', () => {
    fc.assert(
      fc.property(
        actionArb,
        vmArb,
        fc.boolean(),
        fc.func(fc.boolean()),
        fc.subarray(['vm-mount']),
        (name, vm, external, can, features) => {
          const opts = { can, features };
          const button = vmActionState(name, { ...vm, external }, opts);
          expect(button.disabled).toBe(button.reason !== null);
          if (!button.permitted) expect(button.disabled).toBe(true);
          if (external) {
            expect(button.permitted).toBe(false);
            expect(button.reason).toMatch(/: external nodes are not VMs$/);
          }
          if (button.denied) {
            expect(button.permitted).toBe(false);
            expect(button.reason).toMatch(
              /^Your role does not permit this action \(\S+ \S+\)$/,
            );
          } else if (button.reason) {
            expect(button.reason).toMatch(/^Cannot \S.*: \S/);
          }
          if (vm.busy && button.permitted) {
            expect(button.reason?.endsWith(`: ${BUSY}`)).toBe(true);
          }
          // a permitted action on an idle VM is enabled unless its rule says no
          if (button.permitted && !vm.busy) {
            expect(button.disabled).toBe(!!VM_ACTIONS[name].blocked(vm));
          }
        },
      ),
    );
  });

  // the table's checkboxes leave external nodes out of a selection
  it('skip a VM in a selection exactly when its button says why', () => {
    const shown = fc.uniqueArray(vmArb, { selector: (vm) => vm.name });
    const picked = fc.shuffledSubarray(['a', 'b', 'c', 'd', 'gone']);
    fc.assert(
      fc.property(actionArb, shown, picked, (name, vms, names) => {
        const { allowed, skipped } = partitionVMsForAction(name, names, vms);
        const flat = [...allowed, ...skipped.flatMap((group) => group.names)];
        expect(flat.toSorted()).toEqual(names.toSorted());
        expect(allowed).toEqual(names.filter((n) => allowed.includes(n)));

        const reasons = new Map(
          skipped.flatMap((g) => g.names.map((n) => [n, g.reason])),
        );
        for (const vmName of names) {
          const vm = vms.find((v) => v.name === vmName);
          const reason = reasons.get(vmName);
          if (!vm) {
            expect(reason).toBe('the VM is not in the table');
            continue;
          }
          const button = vmActionState(name, vm, {
            can: allowAll,
            features: ['vm-mount'],
          });
          expect(button.disabled).toBe(!!reason);
          if (reason) expect(button.reason.endsWith(`: ${reason}`)).toBe(true);
          const [shown] = vmButtonStates([name], vm, {
            can: allowAll,
            features: ['vm-mount'],
          });
          expect(shown.disabled).toBe(!!reason);
        }
      }),
    );
  });
});

describe('vmStateInfo', () => {
  it.each([
    ['RUNNING', 'is-success', 'Running'],
    ['PAUSED', 'is-warning', 'Paused'],
    ['QUIT', 'is-danger', 'Shut down'],
    ['ERROR', 'is-danger', 'Error'],
    ['BUILDING', 'is-info', 'Building'],
  ])('shows %s as %s', (state, type, label) => {
    expect(vmStateInfo({ state })).toMatchObject({ type, label });
  });

  it('shows a busy VM as busy whatever its state', () => {
    expect(vmStateInfo({ state: 'RUNNING', busy: true })).toMatchObject({
      type: 'is-warning',
      label: 'Busy',
    });
  });

  it('shows external, delayed, and not-booted VMs', () => {
    expect(vmStateInfo({ external: true, state: 'EXTERNAL' }).label).toBe(
      'External',
    );
    expect(vmStateInfo({ state: 'BUILDING', delayed_start: '5m' })).toEqual(
      expect.objectContaining({ type: 'is-info', label: 'Delayed start' }),
    );
    expect(vmStateInfo({ state: '', dnb: true })).toEqual(
      expect.objectContaining({ type: null, label: 'Not booted' }),
    );
  });

  it('shows an unknown state in gray', () => {
    expect(vmStateInfo({ state: 'WEIRD' })).toMatchObject({
      type: null,
      label: 'Weird',
    });
    expect(vmStateInfo({})).toMatchObject({ type: null, label: 'Unknown' });
  });

  it('reads a state in any case alike, busy before external before delayed', () => {
    const colors = ['is-success', 'is-warning', 'is-danger', 'is-info', null];
    fc.assert(
      fc.property(
        vmArb,
        fc.record({
          dnb: fc.boolean(),
          external: fc.boolean(),
          delayed_start: fc.constantFrom(undefined, '', '5m'),
        }),
        (target, extra) => {
          const vm = { ...target, ...extra };
          const info = vmStateInfo(vm);
          expect(vmStateInfo({ ...vm, state: vm.state.toLowerCase() })).toEqual(
            info,
          );
          expect(colors).toContain(info.type);
          expect(info.label).toEqual(expect.any(String));
          expect(info.label).not.toBe('');
          if (vm.busy) expect(info.label).toBe('Busy');
          else if (vm.external) expect(info.label).toBe('External');
          else if (vm.state.toUpperCase() === 'BUILDING') {
            expect(info.label).toBe(
              vm.delayed_start ? 'Delayed start' : 'Building',
            );
          }
        },
      ),
    );
  });

  it("gives the table's name tag the state's color, and none for gray", () => {
    expect(vmStateType({ state: 'PAUSED' })).toBe('is-warning');
    expect(vmStateType({ state: 'EXTERNAL', external: true })).toBeUndefined();
  });
});

describe('vmActionState', () => {
  it('labels start as resume for a paused VM', () => {
    expect(vmActionState('start', paused, { can: allowAll }).label).toBe(
      'Resume',
    );
    expect(vmActionState('start', quit, { can: allowAll }).label).toBe('Start');
  });

  it('offers to change the CD-ROM of a VM that has one', () => {
    const vm = { ...quit, cdRom: '/iso/a.iso' };
    expect(vmActionState('cdrom', vm, { can: allowAll })).toMatchObject({
      label: 'Change CD-ROM',
      reason: 'Cannot change the CD-ROM: the VM is not running',
    });
  });

  it("marks actions the role can't take as denied, naming the permission", () => {
    const states = vmActionStates(POWER_ACTIONS, running, { can: denyAll });
    expect(states.every((a) => !a.permitted && a.disabled && a.denied)).toBe(
      true,
    );
    expect(states.map((a) => a.reason)).toEqual([
      'Your role does not permit this action (vms/start update)',
      'Your role does not permit this action (vms/stop update)',
      'Your role does not permit this action (vms/restart update)',
      'Your role does not permit this action (vms/shutdown update)',
      'Your role does not permit this action (vms delete)',
    ]);
  });

  it('names the first permission the role lacks', () => {
    const can = allowOnly(['vms/cdrom', 'update']);
    expect(vmActionState('cdrom', running, { can }).reason).toBe(
      'Your role does not permit this action (vms/cdrom delete)',
    );
  });

  it('does not mark an action the server does not support as denied', () => {
    const state = vmActionState('mount', running, { can: denyAll });
    expect(state.denied).toBeUndefined();
    expect(state.reason).toBe(
      'Cannot mount disk: the server does not support it',
    );
  });

  it('checks each action against its own permission', () => {
    const can = allowOnly(
      ['vms/shutdown', 'update'],
      ['vms/snapshots', 'create'],
    );
    const states = vmActionStates(ROW_ACTIONS, running, { can });
    expect(states.map((a) => [a.name, a.permitted])).toEqual([
      ['shutdown', true],
      ['restart', false],
      ['portForward', false],
      ['snapshot', true],
      ['commit', false],
      ['captureAll', false],
      ['record', false],
    ]);
  });

  it('gives the screenshot the camera icon and the disk snapshot the clone icon', () => {
    const states = vmActionStates(['screenshot', 'snapshot'], running, {
      can: allowAll,
    });
    expect(states.map((a) => [a.name, a.label, a.icon])).toEqual([
      ['screenshot', 'Screenshot', 'camera'],
      ['snapshot', 'Snapshot', 'clone'],
    ]);
  });

  it.each([
    [allowOnly(['vms/screenshot', 'create']), true],
    [allowOnly(['vms/screenshot', 'get']), false],
  ])('needs vms/screenshot create to save a screenshot', (can, permitted) => {
    expect(vmActionState('screenshot', running, { can }).permitted).toBe(
      permitted,
    );
  });

  it('needs every permission an action lists', () => {
    const can = allowOnly(['vms/cdrom', 'update']);
    expect(vmActionState('cdrom', running, { can }).permitted).toBe(false);
    expect(
      vmActionState('cdrom', running, {
        can: allowOnly(['vms/cdrom', 'update'], ['vms/cdrom', 'delete']),
      }).permitted,
    ).toBe(true);
  });

  it('offers nothing for an external node', () => {
    const states = vmActionStates(
      ROW_ACTIONS,
      { external: true },
      { can: allowAll },
    );
    expect(states.every((a) => !a.permitted)).toBe(true);
  });

  it('offers mounting only when the server supports it', () => {
    expect(vmActionState('mount', running, { can: allowAll }).permitted).toBe(
      false,
    );
    expect(
      vmActionState('mount', running, { can: allowAll, features: ['vm-mount'] })
        .permitted,
    ).toBe(true);
  });

  it('rejects an unknown action', () => {
    expect(() => vmActionState('explode', running, { can: allowAll })).toThrow(
      /unknown VM action/,
    );
  });
});

describe('vmInterfaces', () => {
  it('pairs each network with its VLAN, IP, tap, and capture', () => {
    const vm = {
      networks: ['SW1 (149)', 'mgmt (151)', 'disconnected'],
      ipv4: ['10.0.0.5', '', '10.2.0.1'],
      taps: ['mega_tap1', 'mega_tap2'],
      captures: [{ vm: 'vm1', interface: 1, filepath: 'x.pcap' }],
    };
    expect(vmInterfaces(vm)).toEqual([
      {
        index: 0,
        network: 'sw1',
        vlan: '149',
        disconnected: false,
        ip: '10.0.0.5',
        tap: 'mega_tap1',
        capturing: false,
      },
      {
        index: 1,
        network: 'mgmt',
        vlan: '151',
        disconnected: false,
        ip: null,
        tap: 'mega_tap2',
        capturing: true,
      },
      {
        index: 2,
        network: 'disconnected',
        vlan: null,
        disconnected: true,
        ip: '10.2.0.1',
        tap: null,
        capturing: false,
      },
    ]);
  });

  it("reads back each network's alias and VLAN, in order", () => {
    const alias = fc.string({ maxLength: 8 }).filter((a) => a.trimEnd() === a);
    const iface = fc.oneof(
      fc.record({ alias, vlan: fc.nat(4094) }),
      fc.record({
        alias: fc.oneof(
          fc.constantFrom('disconnected', 'Disconnected', ''),
          alias.filter((a) => !/\(\d+\)$/.test(a)),
        ),
      }),
    );
    fc.assert(
      fc.property(fc.array(iface, { maxLength: 4 }), (ifaces) => {
        const networks = ifaces.map(({ alias, vlan }) =>
          vlan === undefined ? alias : `${alias} (${vlan})`,
        );
        expect(vmInterfaces({ networks })).toEqual(
          ifaces.map(({ alias, vlan }, index) =>
            expect.objectContaining({
              index,
              network: (vlan === undefined
                ? alias || 'unknown'
                : alias
              ).toLowerCase(),
              vlan: vlan === undefined ? null : String(vlan),
              disconnected:
                vlan === undefined && alias.toLowerCase() === 'disconnected',
            }),
          ),
        );
      }),
    );
  });

  it('handles a VM without networks or captures', () => {
    expect(vmInterfaces({})).toEqual([]);
    expect(vmInterfaces({ networks: ['a (1)'], captures: null })).toHaveLength(
      1,
    );
  });
});

describe('vlanAlias', () => {
  it.each([
    ['DMZ (149)', 'DMZ'],
    ['a b (1)', 'a b'],
    ['disconnected', null],
    ['no vlan', null],
    ['', null],
    [undefined, null],
  ])('reads the alias of %o as %o', (network, alias) => {
    expect(vlanAlias(network)).toBe(alias);
  });

  it('reads back any alias as it is written', () => {
    const alias = fc.string({ maxLength: 8 }).filter((a) => a.trimEnd() === a);
    fc.assert(
      fc.property(alias, fc.nat(4094), (name, vlan) => {
        expect(vlanAlias(`${name} (${vlan})`)).toBe(name);
      }),
      { numRuns: 100 },
    );
  });
});

describe('capture all interfaces', () => {
  const vm = {
    ...running,
    networks: ['DMZ (149)', 'disconnected', 'MGMT (151)'],
    captures: [{ vm: 'vm1', interface: 2 }],
  };

  it('targets the connected interfaces without a capture', () => {
    expect(captureTargets(vm)).toEqual([0]);
    expect(captureTargets({ ...vm, captures: [] })).toEqual([0, 2]);
    // a fresher capture list from the server wins over the VM's own
    expect(captureTargets(vm, [])).toEqual([0, 2]);
    expect(captureTargets(vm, [{ interface: 0 }, { interface: 2 }])).toEqual(
      [],
    );
  });

  it('targets the connected interfaces, in order, until each is captured', () => {
    fc.assert(
      fc.property(vmArb, fc.nat(3), (target, n) => {
        const vm = { ...target, running: true, busy: false };
        const ifaces = vmInterfaces(vm);
        const connected = ifaces
          .filter((i) => !i.disconnected)
          .map((i) => i.index);
        const targets = captureTargets(vm);
        expect(captureTargets(vm, [])).toEqual(connected);
        expect(targets.every((i) => !ifaces[i].capturing)).toBe(true);
        expect(connected.filter((i) => targets.includes(i))).toEqual(targets);
        // stopping interface n's capture makes it a target if it is connected
        const stopped = applyStopCaptureUpdate(vm.captures, { interface: n });
        expect(captureTargets(vm, stopped)).toEqual(
          connected.filter((i) => i === n || targets.includes(i)),
        );
        expect(
          vmActionState('captureAll', vm, { can: allowAll }).disabled,
        ).toBe(!targets.length);
      }),
    );
  });

  it('uses the capture icon and needs permission to create captures', () => {
    const state = vmActionState('captureAll', vm, { can: allowAll });
    expect(state).toMatchObject({
      icon: CAPTURE_ICON,
      permitted: true,
      disabled: false,
    });
    expect(
      vmActionState('captureAll', vm, {
        can: allowOnly(['vms/captures', 'list']),
      }).permitted,
    ).toBe(false);
    expect(
      vmActionState('captureAll', vm, {
        can: allowOnly(['vms/captures', 'create']),
      }).permitted,
    ).toBe(true);
  });

  it.each([
    ['not running', { ...vm, running: false }, /not running/],
    ['without interfaces', { ...vm, networks: [] }, /no interfaces/],
    [
      'with every interface disconnected',
      { ...vm, networks: ['disconnected'], captures: [] },
      /disconnected/,
    ],
    [
      'already capturing everything',
      { ...vm, captures: [{ interface: 0 }, { interface: 2 }] },
      /already captures/,
    ],
  ])('is disabled for a VM %s, saying why', (_, target, reason) => {
    const state = vmActionState('captureAll', target, { can: allowAll });
    expect(state.permitted).toBe(true);
    expect(state.disabled).toBe(true);
    expect(state.reason).toMatch(/^Cannot capture all interfaces: /);
    expect(state.reason).toMatch(reason);
  });
});

describe('capture interface 0', () => {
  const vm = {
    ...running,
    networks: ['DMZ (1)', 'MGMT (2)'],
    captures: [],
  };

  it('is offered for a running VM with interface 0 connected', () => {
    expect(vmActionState('captureIface', vm, { can: allowAll })).toMatchObject({
      label: 'Capture interface 0',
      icon: CAPTURE_ICON,
      disabled: false,
    });
  });

  it.each([
    ['not running', { ...vm, running: false }, NOT_RUNNING],
    [
      'without interfaces',
      { ...vm, networks: [] },
      'the VM has no interface 0',
    ],
    [
      'with interface 0 disconnected',
      { ...vm, networks: ['disconnected', 'MGMT (2)'] },
      'interface 0 of the VM is disconnected',
    ],
  ])('is greyed out for a VM %s', (_, target, reason) => {
    expect(
      vmActionState('captureIface', target, { can: allowAll }).reason,
    ).toBe(`Cannot capture interface 0: ${reason}`);
  });

  it('needs vms/captures create', () => {
    expect(
      vmActionState('captureIface', vm, {
        can: allowOnly(['vms/captures', 'delete']),
      }).reason,
    ).toBe('Your role does not permit this action (vms/captures create)');
  });
});

describe('the recording actions', () => {
  // a recordingSummary of these types, with these ones paused
  const summary = (types, paused = []) => ({
    types,
    paused: types.length > 0 && types.length === paused.length,
    anyPaused: paused.length > 0,
  });
  const none = summary([]);
  const screen = summary(['screen']);
  const keyboard = summary(['keyboard']);
  const both = summary(['screen', 'keyboard']);
  const onePaused = summary(['screen', 'keyboard'], ['screen']);
  const allPaused = summary(['screen', 'keyboard'], ['screen', 'keyboard']);

  const TOO_OLD = 'requires minimega 3.4.0 or later; the head node runs 3.3.0';
  const NO_PAUSE = 'requires minimega 3.6.0 or later; the head node runs 3.4.0';
  const UNSUPPORTED = 'minimega does not support it';
  const supported = { available: true, pause: true };
  const noPause = { available: true, pause: false, pauseReason: NO_PAUSE };
  const tooOld = {
    available: false,
    reason: TOO_OLD,
    pause: false,
    pauseReason: NO_PAUSE,
  };
  const unexplained = { available: false, pause: false };
  const pauseUnexplained = { available: true, pause: false };

  const NOT_RECORDED = 'the VM is not being recorded';
  const RECORDED = 'the VM is already being recorded';
  const NOT_PAUSED = 'the VM does not have a paused recording';
  const REPLAYING = 'the VM is already replaying a recording';

  const off = { running: false };

  // how the tooltip of each action starts when the action is ruled out
  const CANNOT = {
    record: 'Cannot record',
    pauseRecording: 'Cannot pause recording',
    resumeRecording: 'Cannot resume recording',
    stopRecording: 'Cannot stop recording',
    recordScreen: 'Cannot record screen',
    recordKeyboard: 'Cannot record keyboard and mouse',
    stopScreenRecording: 'Cannot stop screen recording',
    stopKeyboardRecording: 'Cannot stop keyboard recording',
    replay: 'Cannot replay a recording',
  };

  // [action, the VM's fields, why the action is ruled out or null]
  it.each([
    ['record', {}, null],
    ['record', { recording: null, recordingSupport: null }, null],
    ['record', { recording: none, recordingSupport: supported }, null],
    ['record', { recordingSupport: noPause }, null],
    ['record', { ...off, recordingSupport: tooOld }, NOT_RUNNING],
    ['record', { recordingSupport: tooOld, recording: screen }, TOO_OLD],
    ['record', { recordingSupport: unexplained }, UNSUPPORTED],
    ['record', { recording: screen }, RECORDED],
    ['record', { recording: allPaused }, RECORDED],

    ['pauseRecording', {}, null],
    ['pauseRecording', { recording: null, recordingSupport: null }, null],
    ['pauseRecording', { recording: both, recordingSupport: supported }, null],
    [
      'pauseRecording',
      { recording: none, recordingSupport: noPause },
      NOT_RECORDED,
    ],
    ['pauseRecording', { recording: both, recordingSupport: tooOld }, TOO_OLD],
    [
      'pauseRecording',
      { recording: both, recordingSupport: noPause },
      NO_PAUSE,
    ],
    ['pauseRecording', { recordingSupport: pauseUnexplained }, UNSUPPORTED],

    ['resumeRecording', {}, null],
    ['resumeRecording', { recording: null, recordingSupport: null }, null],
    [
      'resumeRecording',
      { recording: onePaused, recordingSupport: supported },
      null,
    ],
    [
      'resumeRecording',
      { recording: both, recordingSupport: noPause },
      NOT_PAUSED,
    ],
    ['resumeRecording', { recording: none }, NOT_PAUSED],
    [
      'resumeRecording',
      { recording: allPaused, recordingSupport: tooOld },
      TOO_OLD,
    ],
    [
      'resumeRecording',
      { recording: allPaused, recordingSupport: noPause },
      NO_PAUSE,
    ],

    ['stopRecording', {}, null],
    ['stopRecording', { recording: null, recordingSupport: null }, null],
    ['stopRecording', { recording: none }, NOT_RECORDED],
    ['stopRecording', { recording: keyboard }, null],
    ['stopRecording', { ...off, recording: allPaused }, null],

    ['recordScreen', {}, null],
    ['recordScreen', { recording: null, recordingSupport: null }, null],
    ['recordScreen', { ...off, recordingSupport: tooOld }, NOT_RUNNING],
    ['recordScreen', { recordingSupport: tooOld, recording: screen }, TOO_OLD],
    ['recordScreen', { recording: screen }, RECORDED],
    ['recordScreen', { recording: keyboard }, null],

    ['recordKeyboard', {}, null],
    ['recordKeyboard', { recording: null, recordingSupport: null }, null],
    ['recordKeyboard', { ...off, recordingSupport: tooOld }, NOT_RUNNING],
    [
      'recordKeyboard',
      { recordingSupport: tooOld, recording: keyboard },
      TOO_OLD,
    ],
    ['recordKeyboard', { recording: keyboard }, RECORDED],
    ['recordKeyboard', { recording: screen }, null],

    ['stopScreenRecording', {}, null],
    ['stopScreenRecording', { recording: null }, null],
    ['stopScreenRecording', { recording: none }, NOT_RECORDED],
    ['stopScreenRecording', { recording: keyboard }, NOT_RECORDED],
    ['stopScreenRecording', { recording: screen }, null],

    ['stopKeyboardRecording', {}, null],
    ['stopKeyboardRecording', { recording: null }, null],
    ['stopKeyboardRecording', { recording: none }, NOT_RECORDED],
    ['stopKeyboardRecording', { recording: screen }, NOT_RECORDED],
    ['stopKeyboardRecording', { recording: keyboard }, null],

    ['replay', {}, null],
    ['replay', { recordingSupport: supported, replaying: false }, null],
    ['replay', { ...off, recordingSupport: tooOld }, NOT_RUNNING],
    ['replay', { recordingSupport: tooOld, replaying: true }, TOO_OLD],
    ['replay', { replaying: true }, REPLAYING],

    ['recordings', {}, null],
    ['recordings', { ...off, recordingSupport: tooOld }, null],
  ])('%s on a VM with %j: %s', (action, fields, reason) => {
    const vm = { ...running, ...fields };
    const state = vmActionState(action, vm, { can: allowAll });
    expect(state.reason).toBe(reason && `${CANNOT[action]}: ${reason}`);
    expect(state.disabled).toBe(reason !== null);
  });

  // [action, each permission that it needs]
  it.each([
    ['record', ['vms/recordings', 'create']],
    ['pauseRecording', ['vms/recordings', 'update']],
    ['resumeRecording', ['vms/recordings', 'update']],
    ['stopRecording', ['vms/recordings', 'delete']],
    ['recordScreen', ['vms/recordings', 'create']],
    ['recordKeyboard', ['vms/recordings', 'create']],
    ['stopScreenRecording', ['vms/recordings', 'delete']],
    ['stopKeyboardRecording', ['vms/recordings', 'delete']],
    [
      'replay',
      ['vms/playback', 'create'],
      ['experiments/files', 'get'],
      ['experiments/files', 'list'],
      ['vms', 'list'],
    ],
    ['recordings', ['experiments', 'get'], ['experiments/files', 'list']],
  ])('%s needs %j', (action, ...permissions) => {
    expect(
      vmActionState(action, running, { can: allowOnly(...permissions) }),
    ).toMatchObject({ permitted: true, reason: null });
    for (const permission of permissions) {
      expect(
        vmActionState(action, running, { can: denyOnly(permission) }),
      ).toMatchObject({
        denied: true,
        reason: `Your role does not permit this action (${permission.join(' ')})`,
      });
    }
  });

  it.each([
    ['is not known', undefined, ['record']],
    ['is known to be nothing', none, ['record']],
    ['runs', both, ['pauseRecording', 'stopRecording']],
    ['is paused', allPaused, ['resumeRecording', 'stopRecording']],
    [
      'has one type of two paused',
      onePaused,
      ['pauseRecording', 'stopRecording'],
    ],
  ])('shows the buttons of a VM whose recording %s', (_, recording, names) => {
    expect(recordingActionNames({ ...running, recording })).toEqual(names);
  });

  // without the phrase "the VM is", the reason alone would not say which VMs
  it.each([
    [
      'pauseRecording',
      ['a', 'b'],
      noPause,
      `Skipped the VMs a and b: ${NO_PAUSE}.`,
    ],
    ['record', ['a'], tooOld, `Skipped the a VM: ${TOO_OLD}.`],
  ])(
    'say which VMs a selection skips when minimega cannot %s %j',
    (action, names, recordingSupport, text) => {
      const vms = names.map((name) => ({ ...running, name, recordingSupport }));
      const { allowed, skipped } = partitionVMsForAction(
        action,
        [...names, 'gone'],
        vms,
      );
      expect(allowed).toEqual([]);
      expect(skippedVMsText(skipped)).toBe(
        `${text} The gone VM is not in the table.`,
      );
    },
  );

  it('shows Record before the VM row is loaded', () => {
    expect(recordingActionNames(undefined)).toEqual(['record']);
  });

  it('take no icon of a power action, a capture, or a filled circle', () => {
    const taken = new Set([
      ...[
        ...POWER_ACTIONS,
        'captureAll',
        'captureIface',
        'captureInterface',
        'stopCaptures',
      ].map((name) => VM_ACTIONS[name].icon),
      'circle-dot',
      'circle',
    ]);
    const names = Object.keys(VM_ACTIONS).filter(
      (name) =>
        name === 'recordings' ||
        VM_ACTIONS[name].rbac.some(([resource]) =>
          ['vms/recordings', 'vms/playback'].includes(resource),
        ),
    );
    expect(names).toHaveLength(10);
    expect(names.filter((name) => taken.has(VM_ACTIONS[name].icon))).toEqual(
      [],
    );
  });
});

describe('labels and annotations', () => {
  it.each(['labels', 'annotations'])('%s needs vms patch', (name) => {
    expect(vmActionState(name, running, { can: allowAll }).disabled).toBe(
      false,
    );
    expect(
      vmActionState(name, running, { can: allowOnly(['vms', 'get']) }).reason,
    ).toBe('Your role does not permit this action (vms patch)');
  });
});

describe('rowActionNames', () => {
  it('swaps shut down for start while the VM is not running', () => {
    expect(rowActionNames({ running: true })).toContain('shutdown');
    const names = rowActionNames({ running: false, state: 'QUIT' });
    expect(names).toContain('start');
    expect(names).not.toContain('shutdown');
    expect(names.indexOf('start')).toBe(ROW_ACTIONS.indexOf('shutdown'));
  });

  it('swaps capture all for stop all while the VM is capturing', () => {
    expect(rowActionNames({ captures: [] })).toContain('captureAll');
    const names = rowActionNames({ captures: [{ interface: 0 }] });
    expect(names).toContain('stopCaptures');
    expect(names).not.toContain('captureAll');
  });

  it.each([
    ['nothing', { types: [] }, ['record']],
    [
      'the screen',
      { types: ['screen'], paused: false },
      ['pauseRecording', 'stopRecording'],
    ],
    [
      'a paused recording',
      { types: ['screen'], paused: true },
      ['resumeRecording', 'stopRecording'],
    ],
  ])('ends with the buttons of a VM that records %s', (_, recording, names) => {
    expect(rowActionNames({ running: true, recording })).toEqual([
      ...ROW_ACTIONS.filter((name) => name !== 'record'),
      ...names,
    ]);
  });

  it.each([
    ['shutdown', 'start'],
    ['captureAll', 'stopCaptures'],
    ['record', 'stopRecording'],
    ['pauseRecording', 'resumeRecording'],
  ])('swaps %s with %s, both ways', (name, other) => {
    expect(rowSwapOf(name)).toBe(other);
    expect(rowSwapOf(other)).toBe(name);
  });

  it('swaps no button that stays', () => {
    expect(rowSwapOf('restart')).toBeUndefined();
  });

  it('offers stop all only to roles that may stop captures', () => {
    const vm = {
      running: true,
      networks: ['DMZ (1)'],
      captures: [{ interface: 0 }],
    };
    const state = (can) => vmActionState('stopCaptures', vm, { can });
    expect(state(() => true)).toMatchObject({
      disabled: false,
      type: 'is-danger',
    });
    expect(state((_, verb) => verb !== 'delete')).toMatchObject({
      permitted: false,
    });
  });
});

describe('vmButtonStates', () => {
  it('greys out restart unless the VM is running', () => {
    const vm = fc.record({
      name: fc.constant('vm1'),
      running: fc.boolean(),
      state: fc.constantFrom('RUNNING', 'PAUSED', 'QUIT', 'BUILDING', ''),
      busy: fc.boolean(),
      snapshot: fc.boolean(),
      captures: fc.constantFrom([], [{ interface: 0 }]),
    });
    fc.assert(
      fc.property(vm, (target) => {
        const states = vmButtonStates(rowActionNames(target), target, {
          can: allowAll,
        });
        const names = states.map((a) => a.name);
        expect(names.includes('start')).toBe(!target.running);
        expect(names.includes('shutdown')).toBe(target.running);
        expect(states).toHaveLength(ROW_ACTIONS.length);
        const restart = states.find((a) => a.name === 'restart');
        const rule = vmActionState('restart', target, { can: allowAll });
        expect(restart.disabled).toBe(!target.running || rule.disabled);
        expect(restart).toEqual(
          rule.reason === 'Cannot restart: the VM is not running'
            ? { ...rule, reason: `${rule.reason}. Start it instead` }
            : rule,
        );
        for (const state of states.filter((a) => a.name !== 'restart')) {
          expect(state).toEqual(
            vmActionState(state.name, target, { can: allowAll }),
          );
        }
      }),
      {
        // shut down, paused, and busy VMs
        examples: [
          [{ ...quit, busy: false, captures: [] }],
          [{ ...paused, busy: false, captures: [] }],
          [{ ...quit, busy: true, captures: [] }],
        ],
      },
    );
  });
});

describe('actions on a selection', () => {
  const vms = [
    { ...running, name: 'web' },
    { ...quit, name: 'off' },
    { ...persistent, name: 'persistent' },
    { ...running, name: 'db' },
    { ...quit, name: 'down' },
  ];

  it("splits the VMs by the action's rule, grouping the skipped ones by reason", () => {
    expect(
      partitionVMsForAction(
        'snapshot',
        ['web', 'off', 'persistent', 'db', 'down'],
        vms,
      ),
    ).toEqual({
      allowed: ['web', 'db'],
      skipped: [
        { reason: NOT_RUNNING, names: ['off', 'down'] },
        { reason: NO_SNAPSHOTS, names: ['persistent'] },
      ],
    });
  });

  it("skips a VM the table doesn't show, whatever the action", () => {
    for (const action of SELECTION_ACTIONS) {
      expect(partitionVMsForAction(action, ['gone'], vms)).toEqual({
        allowed: [],
        skipped: [{ reason: 'the VM is not in the table', names: ['gone'] }],
      });
    }
  });

  it('says which VMs were skipped and why, for one VM or several', () => {
    expect(
      skippedVMsText([
        { reason: NOT_RUNNING, names: ['off', 'down'] },
        { reason: NO_SNAPSHOTS, names: ['persistent'] },
        { reason: NO_SNAPSHOTS, names: ['c', 'd'] },
      ]),
    ).toBe(
      'The VMs off and down are not running. ' +
        'The persistent VM does not have snapshots enabled. ' +
        'The VMs c and d do not have snapshots enabled.',
    );
  });

  it('names the skipped VMs for every reason a selection can be skipped for', () => {
    const reasons = RULE_ROWS.filter(
      (row) => SELECTION_ACTIONS.includes(row.action) && row.reason,
    ).map((row) => row.reason);
    for (const reason of new Set([...reasons, 'the VM is not in the table'])) {
      expect(skippedVMsText([{ reason, names: ['a', 'b'] }])).toMatch(
        /^The VMs a and b (are|do) .*\.$/,
      );
    }
  });
});

describe('the confirm dialogs of the VM actions', () => {
  it('ask before start, pause, restart, shut down, kill, reset disk and snapshot', () => {
    expect(Object.keys(VM_ACTION_CONFIRMS).sort()).toEqual(
      [
        'start',
        'pause',
        'restart',
        'shutdown',
        'kill',
        'resetDisk',
        'snapshot',
      ].sort(),
    );
  });

  it.each([
    ['start', 'Start the web VM', 'Start 3 VMs', 'is-success'],
    ['pause', 'Pause the web VM', 'Pause 3 VMs', 'is-success'],
    [
      'resetDisk',
      'Reset the Disk of the web VM',
      'Reset the Disks of 3 VMs',
      'is-success',
    ],
    ['restart', 'Restart the web VM', 'Restart 3 VMs', 'is-success'],
    ['shutdown', 'Shut Down the web VM', 'Shut Down 3 VMs', 'is-danger'],
    ['kill', 'Kill the web VM', 'Kill 3 VMs', 'is-danger'],
    [
      'snapshot',
      'Create a Snapshot of the web VM',
      'Create Snapshots of 3 VMs',
      'is-success',
    ],
  ])(
    '%s names one VM, or counts many, and says what it does',
    (name, one, many, type) => {
      const single = VM_ACTION_CONFIRMS[name](['web']);
      expect(single).toMatchObject({ title: one, type });
      expect(single.message).toMatch(/the web VM\. [A-Z].*\.$/);
      const several = VM_ACTION_CONFIRMS[name](['a', 'b', 'c']);
      expect(several.title).toBe(many);
      expect(several.message).toContain('the VMs a, b, and c.');
    },
  );

  it('escapes the VM names in the message, which is HTML', () => {
    fc.assert(
      fc.property(
        fc.constantFrom(...Object.keys(VM_ACTION_CONFIRMS)),
        fc.string({ minLength: 1 }),
        (name, vm) => {
          const { message } = VM_ACTION_CONFIRMS[name]([vm]);
          expect(message).not.toMatch(/[<>"]/);
        },
      ),
      { numRuns: 100 },
    );
  });
});
