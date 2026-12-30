// A stand-in for WebShark's frame: a document with its packet list, drawn as
// QXIP/webshark's main view draws it, and a scroll model, as happy-dom has
// no layout.

const ROW_PX = 30;
const VIEW_PX = 300;

// Gives el a scroll box of rows ROW_PX high below a heading row, VIEW_PX of
// which show. userScroll moves it as a user does, firing a scroll event.
function scrollBox(el) {
  let top = 0;
  const height = () => (el.querySelectorAll('tbody tr').length + 1) * ROW_PX;
  const maxTop = () => Math.max(0, height() - VIEW_PX);
  Object.defineProperties(el, {
    scrollHeight: { get: height },
    clientHeight: { get: () => VIEW_PX },
    scrollTop: {
      get: () => top,
      set: (value) => {
        top = Math.min(Math.max(0, value), maxTop());
      },
    },
  });
  el.maxTop = maxTop;
  el.userScroll = (value) => {
    el.scrollTop = value;
    el.dispatchEvent(new Event('scroll'));
  };
  return el;
}

/**
 * A frame whose document holds a packet list of `rows` rows, or holds
 * nothing until `draw()` when `drawn` is false. `listClass` is the class of
 * the element that scrolls, `table-scroll` in WebShark.
 */
export function packetListFrame({
  rows = 0,
  drawn = true,
  listClass = 'table-scroll',
} = {}) {
  const doc = document.implementation.createHTMLDocument('WebShark');
  const view = doc.createElement('app-webshark');
  view.innerHTML =
    '<div class="packet-list-host"><input placeholder="Apply a display filter">' +
    '<app-custom-table><div class="table-host">' +
    `<div class="${listClass}"><table><thead><tr><th>Id</th></tr></thead>` +
    '<tbody></tbody></table></div></div></app-custom-table></div>';
  const list = scrollBox(view.querySelector(`.${listClass}`));
  const body = view.querySelector('tbody');

  const frame = {
    contentDocument: doc,
    list,
    heading: view.querySelector('th'),
    row: (i) => body.children[i].firstChild,
    addRows(n) {
      for (let i = 0; i < n; i++) {
        const tr = doc.createElement('tr');
        tr.innerHTML = `<td>${body.children.length + 1}</td>`;
        body.append(tr);
      }
    },
    draw() {
      doc.body.append(view);
    },
  };
  frame.addRows(rows);
  if (drawn) frame.draw();
  return frame;
}
