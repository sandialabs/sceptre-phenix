// @vitest-environment happy-dom
// The modal shell of the dialogs (BuilderDialog.vue): the browser's own close
// request, and Tab without a control to go to. Its focus order needs layout,
// so e2e checks it.

import { expect, test } from 'vitest';
import { mount } from '@vue/test-utils';

import BuilderDialog from '@/components/builder/BuilderDialog.vue';

const open = (props = {}) =>
  mount(BuilderDialog, {
    attachTo: document.body,
    props: { title: 'Lab', ...props },
  });

function send(wrapper, event) {
  wrapper.get('dialog').element.dispatchEvent(event);

  return event;
}

test('a close request of the browser asks the owner, which closes the dialog', () => {
  const wrapper = open();
  const request = send(wrapper, new Event('cancel', { cancelable: true }));

  expect(request.defaultPrevented).toBe(true);
  expect(wrapper.emitted('close')).toHaveLength(1);
  expect(wrapper.get('dialog').element.open).toBe(true);
});

test('Tab does not leave a dialog that holds nothing to focus', () => {
  const wrapper = open({ hideHeader: true });
  const tab = send(
    wrapper,
    new KeyboardEvent('keydown', { key: 'Tab', cancelable: true }),
  );

  expect(tab.defaultPrevented).toBe(true);
  expect(document.activeElement).toBe(wrapper.get('dialog').element);
  expect(wrapper.emitted('close')).toBeUndefined();
});
