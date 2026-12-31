// Follow for the WebShark page: keeps WebShark's packet list scrolled to its
// newest packet while a live capture grows. The list is inside WebShark's
// same-origin frame, so this reaches into the frame's document, and does
// nothing (and throws nothing) when that document is not reachable or has
// no packet list, as after a WebShark update.

/**
 * The element that scrolls WebShark's packet list: the custom table's
 * `.table-scroll` in the main view's `.packet-list-host`, as in QXIP/webshark
 * 25f2233e0c0d96dd73b568345cf598a8119b3cdd (docker/Dockerfile's
 * WEBSHARK_REF). Check it again when that commit changes.
 */
const PACKET_LIST_SELECTOR = '.packet-list-host .table-scroll';

/** How long after the frame loads the packet list may take to show. */
const PACKET_LIST_WAIT_MS = 60_000;

// px from the bottom that still counts as the bottom
const BOTTOM_SLACK = 8;

// fn's value, or fallback when reaching into the frame throws
function safely(fn, fallback = null) {
  try {
    return fn();
  } catch {
    return fallback;
  }
}

const atBottom = (el, slack = BOTTOM_SLACK) =>
  el.scrollHeight - el.scrollTop - el.clientHeight <= slack;

/**
 * Starts following the packet list in a WebShark frame that has loaded.
 *
 * WebShark is a single-page app that adds rows to its list without loading
 * the frame again, so a MutationObserver on the frame's body tells when the
 * list changed; it also finds the list again when WebShark draws a new one.
 *
 * `onChange` gets `{ found, paused }` whenever either changes: `found` is
 * `null` while the list may still show, then whether it did; `paused` is
 * whether the user stopped following by scrolling up or clicking a packet.
 * Scrolling back to the bottom resumes.
 *
 * @param {HTMLIFrameElement} frame
 * @param {{ enabled: boolean, onChange: (s: { found: boolean|null,
 *   paused: boolean }) => void, wait?: number }} options
 * @returns {{ setEnabled: (on: boolean) => void, resume: () => void,
 *   stop: () => void }}
 */
export function followPacketList(
  frame,
  { enabled, onChange, wait = PACKET_LIST_WAIT_MS },
) {
  let on = enabled;
  let found = null;
  let paused = false;
  let list = null;
  let lastTop = 0;
  let observer = null;
  let timer = null;
  let stopped = false;

  const tell = () => safely(() => onChange({ found, paused }));

  const setFound = (value) => {
    if (found === value) return;
    found = value;
    tell();
  };

  const setPaused = (value) => {
    if (paused === value) return;
    paused = value;
    tell();
  };

  const following = () => on && !paused;

  const toBottom = () =>
    safely(() => {
      if (!list || atBottom(list, 0)) return;
      list.scrollTop = list.scrollHeight;
      lastTop = list.scrollTop;
    });

  const onScroll = () =>
    safely(() => {
      const top = list.scrollTop;
      if (top < lastTop && !atBottom(list)) setPaused(true);
      else if (paused && atBottom(list)) setPaused(false);
      lastTop = top;
    });

  // a click on a packet's row selects it
  const onClick = (event) =>
    safely(() => {
      const row = event.target?.closest?.('tr');
      if (row && !row.closest('thead')) setPaused(true);
    });

  const bind = (el) => {
    if (list === el) return;
    safely(() => list?.removeEventListener('scroll', onScroll));
    safely(() => list?.removeEventListener('click', onClick, true));
    list = el;
    if (!el) return;
    safely(() => {
      el.addEventListener('scroll', onScroll, { passive: true });
      el.addEventListener('click', onClick, true);
      lastTop = el.scrollTop;
    });
  };

  // after WebShark changed its page: finds the list, then scrolls it down
  // when following, or else keeps it where the user left it, as WebShark
  // itself scrolls a list that is near its bottom down
  const changed = () => {
    if (stopped) return;
    const doc = safely(() => frame.contentDocument);
    const el = safely(() => doc?.querySelector(PACKET_LIST_SELECTOR) ?? null);
    bind(el);
    if (!el) return;
    clearTimeout(timer);
    setFound(true);
    if (following()) {
      toBottom();
      return;
    }
    safely(() => {
      if (el.scrollTop > lastTop && atBottom(el, 1)) el.scrollTop = lastTop;
    });
  };

  const doc = safely(() => frame.contentDocument);
  const body = safely(() => doc?.body ?? null);
  const Observer =
    safely(() => doc?.defaultView?.MutationObserver) ??
    globalThis.MutationObserver;
  if (body && Observer) {
    observer = safely(() => {
      const o = new Observer(changed);
      o.observe(body, { childList: true, subtree: true });
      return o;
    });
  }
  if (observer) {
    timer = setTimeout(() => {
      if (!list) setFound(false);
    }, wait);
    changed();
  } else {
    setFound(false);
  }

  return {
    setEnabled(value) {
      on = !!value;
      if (on) toBottom();
    },
    // follows again, from the bottom
    resume() {
      on = true;
      setPaused(false);
      toBottom();
    },
    stop() {
      stopped = true;
      clearTimeout(timer);
      safely(() => observer?.disconnect());
      bind(null);
    },
  };
}
