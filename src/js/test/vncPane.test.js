// The sound button of a console pane: it does what it said when the user
// pressed it, also when the sound starts between the press and the click.
import { describe, expect, it, vi } from 'vitest';

const { FakeRfb } = await vi.hoisted(() => import('./helpers/fakeRfb.js'));
vi.mock('@/vnc/loadRfb.js', () => ({ loadRfb: async () => FakeRfb }));

import VncPane from '@/vnc/VncPane.vue';
import { mountComponent } from './helpers/mount.js';

const BLOCKED = { on: true, reason: null, blocked: true };
const PLAYS = { on: true, reason: null, blocked: false };
const OFF = { on: false, reason: null, blocked: false };
const NO_DEVICE = { on: false, reason: 'No sound device.', blocked: false };

// the button of a pane, and the events that the pane emitted for it
async function mountButton(sound) {
  const events = [];
  const wrapper = await mountComponent(VncPane, {
    props: {
      experiment: 'demo',
      vm: 'web',
      index: 0,
      status: { state: 'connected', message: '', retrySeconds: null },
      sound,
      onSound: () => events.push('toggle'),
      onSoundStart: () => events.push('start'),
    },
  });
  return {
    button: wrapper.find('.vnc-pane-sound'),
    become: (next) => wrapper.setProps({ sound: next }),
    events,
  };
}

describe('the sound button of a pane', () => {
  const PRESSES = ['pointerdown', 'keydown'];

  it.each(PRESSES)(
    'starts a sound that the browser holds back with a %s and its click',
    async (press) => {
      const { button, events } = await mountButton(BLOCKED);
      await button.trigger(press);
      expect(events).toEqual([]);
      await button.trigger('click');
      expect(events).toEqual(['start']);
    },
  );

  it.each(PRESSES)(
    'does not turn off the sound that starts between the %s and the click, but with the next one',
    async (press) => {
      const { button, become, events } = await mountButton(BLOCKED);
      await button.trigger(press);
      await become(PLAYS);
      await button.trigger('click');
      expect(events).toEqual(['start']);
      await button.trigger(press);
      await button.trigger('click');
      expect(events).toEqual(['start', 'toggle']);
    },
  );

  it('starts the sound with a click that no press came before', async () => {
    const { button, events } = await mountButton(BLOCKED);
    await button.trigger('click');
    expect(events).toEqual(['start']);
  });

  it.each([
    ['plays', PLAYS],
    ['is off', OFF],
  ])('toggles a sound that %s', async (_, sound) => {
    const { button, events } = await mountButton(sound);
    await button.trigger('pointerdown');
    await button.trigger('click');
    expect(events).toEqual(['toggle']);
  });

  it.each([
    ['its click', 'click', ['start', 'toggle']],
    ['the loss of the focus', 'blur', ['toggle']],
  ])('forgets a press after %s', async (_, end, expected) => {
    const { button, become, events } = await mountButton(BLOCKED);
    await button.trigger('pointerdown');
    await become(PLAYS);
    await button.trigger(end);
    await button.trigger('click');
    expect(events).toEqual(expected);
  });

  it('does nothing while it gives a reason, also after a press that said Start', async () => {
    const { button, become, events } = await mountButton(BLOCKED);
    await button.trigger('pointerdown');
    await become(NO_DEVICE);
    await button.trigger('click');
    await button.trigger('pointerdown');
    await button.trigger('click');
    expect(events).toEqual([]);
  });
});
