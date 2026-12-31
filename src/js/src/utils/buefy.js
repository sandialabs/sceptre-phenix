import {
  Autocomplete,
  BDialog,
  BDropdown,
  BModal,
  BTable,
  BTableColumn,
  BTooltip,
  Breadcrumb,
  Button,
  Checkbox,
  Collapse,
  ConfigProgrammatic,
  Dialog,
  Dropdown,
  Field,
  Icon,
  Input,
  Loading,
  Modal,
  Navbar,
  Notification,
  Numberinput,
  Progress,
  Radio,
  Select,
  Switch,
  Table,
  Tabs,
  Tag,
  Toast,
  Tooltip,
  Upload,
} from 'buefy';
import { setNotificationApp } from '@/utils/notify.js';
import { returnFocus } from '@/utils/returnFocus.js';
import { TOAST_DURATION } from '@/utils/toast.js';

// Register only the Buefy components the UI uses: app.use(Buefy) pulls every
// component into the entry chunk. Add a plugin here before using a new b-* tag
// (test/buefy.test.js checks this); heavy components used by one view
// (colorpicker, datetimepicker, slider) are registered locally in that view so
// they load with its chunk.
const buefyPlugins = [
  Autocomplete,
  Breadcrumb,
  Button,
  Checkbox,
  Collapse,
  Dialog,
  Dropdown,
  Field,
  Icon,
  Input,
  Loading,
  Modal,
  Navbar,
  Notification,
  Numberinput,
  Progress,
  Radio,
  Select,
  Switch,
  Table,
  Tabs,
  Tag,
  Toast,
  Tooltip,
  Upload,
];

const buefyOpenTooltip = BTooltip.methods.open;

// A click on a tooltip with a delay opens it on hover and on focus. Buefy
// keeps only the last timer, and leaving clears only that one: the first
// timer opened the tooltip after the pointer left, and it stayed open.
function openTooltip() {
  clearTimeout(this.timer);
  return buefyOpenTooltip.call(this);
}

// Escape closes each open tooltip, opened by hover or by focus (WCAG 1.4.13).
// Buefy does so only for an autoClose array with 'escape', so one listener on
// the window does it while a tooltip is open, or while the keyup of the
// Escape that closed one is still to come.
const openTooltips = new Set();
let escapeKeyupDue = false;
let listening = false;

const isEscape = (event) =>
  (event.key === 'Escape' || event.key === 'Esc') && !event.isComposing;

// shown, and neither always shown nor kept open on Escape by its autoClose
function dismissible(tip) {
  const { active, always, autoClose } = tip;
  if (!active || always) return false;
  return Array.isArray(autoClose) ? autoClose.includes('escape') : autoClose;
}

// a key typed into a VM console, a terminal or the config editor, which has a
// Vim mode, belongs to it
const TAKES_ESCAPE = '.vnc-console, .xterm, .ace_editor';
const takesEscape = (event) =>
  event.target instanceof Element && !!event.target.closest(TAKES_ESCAPE);

// The Escape that closes a tooltip goes no further, so that it does not also
// close the modal, dialog or menu around it: the next Escape does that. Its
// keyup stops too, as Buefy closes a modal on keyup. An Escape typed into a
// console, a terminal or an editor closes the tooltips and still reaches it.
function onTooltipKeydown(event) {
  const held = event.repeat && escapeKeyupDue;
  escapeKeyupDue = false;
  const tips = isEscape(event) ? [...openTooltips].filter(dismissible) : [];
  for (const tip of tips) {
    clearTimeout(tip.timer);
    tip.timer = undefined;
    tip.isActive = false;
  }
  if ((tips.length > 0 || held) && !takesEscape(event)) {
    // preventDefault also keeps a native <dialog> open
    event.preventDefault();
    event.stopPropagation();
    escapeKeyupDue = true;
  }
  listenForEscape();
}

function onTooltipKeyup(event) {
  if (!escapeKeyupDue || !isEscape(event)) return;
  escapeKeyupDue = false;
  event.stopPropagation();
  listenForEscape();
}

function listenForEscape() {
  const needed = openTooltips.size > 0 || escapeKeyupDue;
  if (needed === listening) return;
  listening = needed;
  const method = needed ? 'addEventListener' : 'removeEventListener';
  window[method]('keydown', onTooltipKeydown, true);
  window[method]('keyup', onTooltipKeyup, true);
}

const escapeClosesTooltip = {
  watch: {
    isActive: {
      flush: 'sync',
      handler(active) {
        if (active) openTooltips.add(this);
        else openTooltips.delete(this);
        listenForEscape();
      },
    },
  },
  beforeUnmount() {
    openTooltips.delete(this);
    listenForEscape();
  },
};

export function installBuefy(app) {
  setNotificationApp(app);
  ConfigProgrammatic.setOptions({
    defaultIconComponent: 'font-awesome-icon',
    defaultIconPack: 'fas',
    defaultProgrammaticPromise: true,
    defaultToastDuration: TOAST_DURATION,
    // queued, a new toast empties the notice area, lasting notices included
    defaultNoticeQueue: false,
  });
  // Buefy has no config default for the modal close button's name, so the X
  // button is unnamed unless every modal passes close-button-aria-label. Set
  // the prop default before the first render; b-modal and $buefy.modal share
  // this component.
  BModal.props.closeButtonAriaLabel = { type: String, default: 'Close' };
  // $buefy.dialog renders aria-modal="false" with no role, which ARIA forbids
  BDialog.props.ariaRole = { type: String, default: 'alertdialog' };
  BDialog.props.ariaModal = { type: Boolean, default: true };
  for (const component of [BModal, BDialog, BDropdown]) {
    component.mixins = [...(component.mixins ?? []), returnFocus];
  }
  // $buefy.dialog extends BModal, so it gets this too
  BModal.mixins = [...BModal.mixins, nameFromTitle];
  BModal.props.ariaRole = { type: String, default: 'dialog' };
  BModal.props.ariaModal = { type: Boolean, default: true };
  // phenix is desktop only: a zoomed page keeps its tables and their header
  // sorts rather than Buefy's mobile cards, whose sort controls are unnamed
  BTable.props.mobileCards = { type: Boolean, default: false };
  BTableColumn.props.thAttrs = { type: Function, default: sortableHeading };
  // a tooltip shows on keyboard focus as on hover (WCAG 1.4.13)
  BTooltip.props.triggers = { type: Array, default: () => ['hover', 'focus'] };
  BTooltip.methods.open = openTooltip;
  if (!BTooltip.mixins?.includes(escapeClosesTooltip)) {
    BTooltip.mixins = [...(BTooltip.mixins ?? []), escapeClosesTooltip];
  }
  buefyPlugins.forEach((plugin) => app.use(plugin));
}

let labelCount = 0;

// Names an open modal or dialog that has no accessible name (WCAG 4.1.2) with
// its .modal-card-title, or an untitled dialog with its message.
function labelFromTitle(root) {
  if (!(root instanceof HTMLElement)) return;
  const el = root.matches('.modal') ? root : root.querySelector('.modal');
  if (!el || el.hasAttribute('aria-label')) return;
  const named = el.getAttribute('aria-labelledby');
  if (named && named.split(/\s+/).every((id) => document.getElementById(id))) {
    return;
  }
  const label =
    el.querySelector('.modal-card-title') ??
    (el.matches('.dialog')
      ? el.querySelector('.modal-card-body .media-content > p')
      : null);
  if (!label) return;
  if (!label.id) {
    labelCount += 1;
    label.id = `modal-label-${labelCount}`;
  }
  el.setAttribute('aria-labelledby', label.id);
}

// names the modal each time it opens, as its content can change in between
const nameFromTitle = {
  mounted() {
    if (this.isActive) this.$nextTick(() => labelFromTitle(this.$el));
  },
  watch: {
    isActive(active) {
      if (active) this.$nextTick(() => labelFromTitle(this.$el));
    },
  },
};

// A sortable heading's attributes: Tab reaches it, Enter or Space sorts by it
// as a click does, and aria-sort says how the table is sorted.
function sortableHeading(column) {
  if (!column.sortable) return {};
  const table = column.$table;
  const sorted = table && table.currentSortColumn === column;
  return {
    tabindex: 0,
    'aria-sort': sorted ? (table.isAsc ? 'ascending' : 'descending') : 'none',
    onKeydown(event) {
      if (event.key !== 'Enter' && event.key !== ' ') return;
      event.preventDefault();
      event.currentTarget.click();
    },
  };
}
