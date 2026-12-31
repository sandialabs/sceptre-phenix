import { roleAllowed } from '@/utils/rbac.js';

// what each action of a soh message is in an apps/soh message
const ACTIONS = { start: 'start', stop: 'success' };

// The State of Health run that a websocket message tells of, or null: the
// name of its experiment, the action and body of its apps/soh message, and
// whether the message is an apps/soh one, whose body can name the VMs of the
// run. A role that may trigger the run gets those, and its soh messages, which
// say only that a run starts or ends, do not count.
export function sohRunMessage(msg) {
  const { type, name, action } = msg?.resource ?? {};
  if (type === 'apps/soh') {
    return { name, action, body: msg.result, detailed: true };
  }
  if (type !== 'soh' || !Object.hasOwn(ACTIONS, action)) return null;
  if (roleAllowed('experiments/trigger', 'create', name)) return null;
  return { name, action: ACTIONS[action], body: undefined, detailed: false };
}
