// The status of a port forward, as GET forwards gives it: the word that
// names it, the icon beside the word, and the sentence that explains it.
// A forward without a status, from an older server, is active.
const STATUSES = {
  active: {
    label: 'Active',
    icon: 'check-circle',
    hint: 'The tunnel is open.',
  },
  waiting: {
    label: 'Waiting',
    icon: 'hourglass-half',
    hint: 'phēnix opens the tunnel when the VM and its miniccc agent run.',
  },
  retrying: {
    label: 'Retrying',
    icon: 'sync-alt',
    hint: 'phēnix could not open the tunnel and tries again.',
  },
};

/**
 * The label, icon and hint of the forward's status.
 *
 * @param {{ status?: string }} forward
 * @returns {{ label: string, icon: string, hint: string }}
 */
export function forwardStatus(forward) {
  return STATUSES[forward?.status] ?? STATUSES.active;
}
