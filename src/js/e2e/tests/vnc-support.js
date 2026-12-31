// A stand-in for a running experiment with VNC, without minimega, for the
// VNC specs and the docs screenshots. page.route answers the experiment, its
// VM rows and their VNC sessions. page.routeWebSocket answers the VM list on
// the app websocket, and it is a small RFB 3.8 server behind each VNC
// websocket: security None, a 640x480 screen and one Raw rectangle. Each
// connection keeps the messages that its console sends, so a test sees the
// keys and the pointer events that reach the VM. startSoundServer answers the
// sound websockets, which a worker opens: page.routeWebSocket gets only the
// websockets of the page itself.
const { createHash } = require('node:crypto');
const http = require('node:http');
const https = require('node:https');
const { pipeline } = require('node:stream');

const sound = require('../../test/helpers/vncSoundFixture.json');

const EXP = 'e2e-vnc';
const WIDTH = 640;
const HEIGHT = 480;

// RFB client message types (RFC 6143, 7.5) and their fixed lengths
const SET_PIXEL_FORMAT = 0;
const SET_ENCODINGS = 2;
const UPDATE_REQUEST = 3;
const KEY_EVENT = 4;
const CUT_TEXT = 6;
const FIXED_LENGTH = { 0: 20, 3: 10, 4: 8, 5: 6 };

// the color that the fake server draws for each VM, as RGB
const COLORS = {
  web: [200, 40, 40],
  db: [40, 120, 200],
  plc: [160, 120, 20],
  historian: [40, 160, 80],
};

const vmRow = (name, state = 'RUNNING') => ({
  name,
  state,
  running: state === 'RUNNING',
  busy: false,
  host: 'compute-1',
  snapshot: true,
  cpus: 1,
  ram: 2048,
  disk: '/phenix/images/e2e.qc2',
  networks: ['EXP (100)'],
  ipv4: ['10.0.0.1'],
  taps: ['e2e_tap'],
  captures: [],
  uptime: 3600,
  tags: {},
});

// web and db run, plc is paused (a paused VM keeps its screen), and
// historian is shut down
const VMS = [
  vmRow('web'),
  vmRow('db'),
  vmRow('plc', 'PAUSED'),
  vmRow('historian', 'QUIT'),
];

// the VMs with a sound device
const SOUND_VMS = ['web', 'db'];

const banner = (experiment, vm) => ({
  lines: [`EXP: ${experiment} - VM: ${vm}`],
  backgroundColor: 'white',
  textColor: 'black',
});

const session = (experiment, vm) => ({
  experiment,
  vm,
  websocket: `experiments/${experiment}/vms/${vm}/vnc/ws`,
  banners: { top: banner(experiment, vm), bottom: banner(experiment, vm) },
  display: { vga: 'std', remoteResize: false },
  clipboard: { mode: 'pasteAsKeys' },
  sound: {
    device: SOUND_VMS.includes(vm) ? 'hda' : '',
    reason: SOUND_VMS.includes(vm) ? '' : 'noDevice',
    websocket: `experiments/${experiment}/vms/${vm}/audio/ws`,
  },
});

// the screen of each VM: one color, so a test can check what a canvas drew
const solidColor = (vm) => COLORS[vm];

// A FramebufferUpdate with one Raw rectangle at 0,0, in the pixel format that
// noVNC asks for: 4 bytes for each pixel, red first. paint(x, y) gives the
// RGB of each pixel.
function rawUpdate(width, height, paint) {
  const head = Buffer.alloc(16);
  head.writeUInt16BE(1, 2);
  head.writeUInt16BE(width, 8);
  head.writeUInt16BE(height, 10);
  head.writeInt32BE(0, 12);
  const pixels = Buffer.alloc(width * height * 4);
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      Buffer.from(paint(x, y)).copy(pixels, (y * width + x) * 4);
    }
  }
  return Buffer.concat([head, pixels]);
}

function serverInit(name) {
  const text = Buffer.from(name);
  const init = Buffer.alloc(24 + text.length);
  init.writeUInt16BE(WIDTH, 0);
  init.writeUInt16BE(HEIGHT, 2);
  // 32 bpp, depth 24, little endian, true color, max 255, shifts 16 8 0
  Buffer.from([32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0]).copy(init, 4);
  init.writeUInt32BE(text.length, 20);
  text.copy(init, 24);
  return init;
}

// The length of the client message at the start of `buf`, or 0 when it has
// not all arrived. An unknown type gives -1.
function messageLength(buf) {
  const type = buf[0];
  if (type in FIXED_LENGTH) return FIXED_LENGTH[type];
  if (type === SET_ENCODINGS) {
    return buf.length < 4 ? 0 : 4 + 4 * buf.readUInt16BE(2);
  }
  if (type === CUT_TEXT) {
    return buf.length < 8 ? 0 : 8 + Math.abs(buf.readInt32BE(4));
  }
  return -1;
}

const packets = sound.messages.map((text) => Buffer.from(text, 'base64'));

// the opcodes of the websocket frames that the sound server sends (RFC 6455,
// 5.2), and the text it adds to the key of a handshake (1.3)
const TEXT = 1;
const BINARY = 2;
const CLOSE = 8;
const HANDSHAKE = '258EAFA5-E914-47DA-95CA-C5AB0DC85B11';

// One message of a server, of less than 64 KiB: a single frame with no mask.
function frame(opcode, payload) {
  const head = Buffer.alloc(payload.length < 126 ? 2 : 4);
  head[0] = 0x80 | opcode;
  head[1] = Math.min(payload.length, 126);
  if (head.length > 2) head.writeUInt16BE(payload.length, 2);
  return Buffer.concat([head, payload]);
}

// Answers the websocket handshake on a socket.
function acceptWebSocket(req, socket) {
  const accept = createHash('sha1')
    .update(req.headers['sec-websocket-key'] + HANDSHAKE)
    .digest('base64');
  socket.write(
    [
      'HTTP/1.1 101 Switching Protocols',
      'Upgrade: websocket',
      'Connection: Upgrade',
      `Sec-WebSocket-Accept: ${accept}`,
      '\r\n',
    ].join('\r\n'),
  );
}

// Plays the fixture in a loop on a sound websocket until the page closes it.
// Returns the connection, which counts the packets.
function sendSound(socket, vm) {
  const conn = { vm, sent: 0, closed: false };
  socket.write(frame(TEXT, Buffer.from(sound.settings)));
  const timer = setInterval(() => {
    const message = Buffer.from(packets[conn.sent % packets.length]);
    // the packet's time in microseconds: a decoder expects it to never go back
    message.writeBigUInt64BE(BigInt(Date.now()) * 1000n);
    socket.write(frame(BINARY, message));
    conn.sent += 1;
  }, 10);
  const stop = () => {
    if (conn.closed) return;
    conn.closed = true;
    clearInterval(timer);
    socket.end(frame(CLOSE, Buffer.alloc(0)));
  };
  // A close frame is all that the page can send. A worker that ends can also
  // close the connection without one.
  for (const event of ['data', 'end', 'error', 'close']) socket.on(event, stop);
  return conn;
}

// Starts a server that answers the sound websocket of each VM, and passes each
// HTTP request on to the phenix server at `baseURL`. A page that opens at its
// `url` has its other websockets routed by standInExperiment. It adds each
// sound connection to `sounds` (see sendSound).
async function startSoundServer(baseURL, sounds) {
  const target = new URL(baseURL);
  const { request } = target.protocol === 'https:' ? https : http;
  const upgraded = new Set();

  const server = http.createServer((req, res) => {
    const passed = request(
      new URL(req.url, target),
      { method: req.method, headers: { ...req.headers, host: target.host } },
      (answer) => {
        // the page left before the answer came
        if (res.destroyed) return answer.destroy();
        res.writeHead(answer.statusCode, answer.headers);
        pipeline(answer, res, () => {});
      },
    );
    passed.on('error', () => res.destroy());
    res.on('close', () => passed.destroy());
    req.pipe(passed);
  });
  server.on('upgrade', (req, socket) => {
    const vm = /\/vms\/([^/?]+)\/audio\/ws(\?|$)/.exec(req.url);
    if (!vm) return socket.destroy();
    upgraded.add(socket);
    acceptWebSocket(req, socket);
    sounds.push(sendSound(socket, decodeURIComponent(vm[1])));
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));

  return {
    url: `http://127.0.0.1:${server.address().port}`,
    close: () =>
      new Promise((resolve) => {
        server.close(resolve);
        server.closeAllConnections();
        for (const socket of upgraded) socket.destroy();
      }),
  };
}

// The fake RFB servers of one test. Each connection keeps the types of the
// messages it got, in order, and the keysyms of its key presses.
// screen(vm, x, y) gives the RGB of each pixel of the screen of a VM.
function rfbServers(screen) {
  const connections = [];

  function accept(ws, vm) {
    const conn = { vm, types: [], keysyms: [], pushed: 0, sendUpdate: null };
    connections.push(conn);
    let buf = Buffer.alloc(0);
    let stage = 'version';
    conn.sendUpdate = () => {
      conn.pushed = conn.types.length;
      ws.send(rawUpdate(1, 1, (x, y) => screen(vm, x, y)));
    };

    ws.send(Buffer.from('RFB 003.008\n'));
    ws.onMessage((message) => {
      buf = Buffer.concat([buf, Buffer.from(message)]);
      for (;;) {
        if (stage === 'version') {
          if (buf.length < 12) return;
          buf = buf.subarray(12);
          ws.send(Buffer.from([1, 1]));
          stage = 'security';
        } else if (stage === 'security') {
          if (buf.length < 1) return;
          buf = buf.subarray(1);
          ws.send(Buffer.alloc(4));
          stage = 'init';
        } else if (stage === 'init') {
          if (buf.length < 1) return;
          buf = buf.subarray(1);
          ws.send(serverInit(vm));
          stage = 'normal';
        } else {
          if (!buf.length) return;
          const length = messageLength(buf);
          if (length < 0) {
            conn.types.push(buf[0]);
            buf = Buffer.alloc(0);
            return;
          }
          if (!length || buf.length < length) return;
          const type = buf[0];
          if (type === KEY_EVENT && buf[1])
            conn.keysyms.push(buf.readUInt32BE(4));
          const first = type === UPDATE_REQUEST && !conn.types.includes(type);
          conn.types.push(type);
          buf = buf.subarray(length);
          if (first) {
            ws.send(rawUpdate(WIDTH, HEIGHT, (x, y) => screen(vm, x, y)));
          }
        }
      }
    });
  }

  return {
    connections,
    accept,
    of: (vm) => connections.filter((conn) => conn.vm === vm),
    keysymsOf: (vm) =>
      connections.flatMap((c) => (c.vm === vm ? c.keysyms : [])),
  };
}

// Stands in for the server of a running experiment with the VMS: its page,
// its VMs and their VNC sessions over REST, the VM list over the app
// websocket, and an RFB server behind each VNC websocket. Returns the RFB
// servers.
async function standInExperiment(
  page,
  { experiment = EXP, screen = solidColor } = {},
) {
  const servers = rfbServers(screen);

  await page.route(
    (url) => url.pathname.startsWith(`/api/v1/experiments/${experiment}`),
    (route) => {
      const path = new URL(route.request().url()).pathname;
      const vm = /\/vms\/([^/]+)(\/vnc)?$/.exec(path);
      if (vm) {
        const row = VMS.find((v) => v.name === vm[1]);
        if (!row) return route.fulfill({ status: 404, json: {} });
        return route.fulfill({
          json: vm[2] ? session(experiment, row.name) : row,
        });
      }
      if (path === `/api/v1/experiments/${experiment}`) {
        return route.fulfill({
          json: {
            name: experiment,
            running: true,
            vm_count: VMS.length,
            vlans: [],
            scenario: '',
            topology: 'e2e',
            start_time: new Date().toISOString(),
          },
        });
      }
      return route.fulfill({ json: {} });
    },
  );

  await page.routeWebSocket(/\/api\/v1\/ws(\?.*)?$/, (ws) => {
    ws.onMessage((message) => {
      let msg;
      try {
        msg = JSON.parse(message);
      } catch {
        return;
      }
      const { type, action } = msg.resource ?? {};
      if (type === 'experiment/vms' && action === 'list') {
        ws.send(
          JSON.stringify({
            resource: { type, name: experiment, action },
            seq: 1,
            result: {
              vms: VMS,
              total: VMS.length,
              running: 2,
              labels: [],
              hosts: ['compute-1'],
            },
          }),
        );
      }
    });
  });

  await routeVncSockets(page, servers);
  return servers;
}

// Sends each VNC websocket to the RFB servers. The other websockets that the
// page opens to an experiment, such as its netflow stream, stay open and quiet.
async function routeVncSockets(page, servers) {
  const vncSocket = /\/vms\/([^/?]+)\/vnc\/ws(\?|$)/;
  await page.routeWebSocket(/\/api\/v1\/experiments\//, (ws) => {
    const vm = vncSocket.exec(ws.url());
    if (vm) servers.accept(ws, decodeURIComponent(vm[1]));
  });

  // noVNC reads the WebSocket methods and properties only from the object
  // and its direct prototype; the routed WebSocket has them further up
  await page.addInitScript(() => {
    const Routed = window.WebSocket;
    class Flat extends Routed {}
    for (const name of ['send', 'close']) {
      Object.defineProperty(Flat.prototype, name, {
        value(...args) {
          return Routed.prototype[name].apply(this, args);
        },
      });
    }
    const props = ['binaryType', 'onerror', 'onmessage', 'onopen'];
    for (const name of [...props, 'onclose', 'protocol', 'readyState']) {
      let proto = Routed.prototype;
      let descriptor;
      while (
        proto &&
        !(descriptor = Object.getOwnPropertyDescriptor(proto, name))
      ) {
        proto = Object.getPrototypeOf(proto);
      }
      if (descriptor) Object.defineProperty(Flat.prototype, name, descriptor);
    }
    window.WebSocket = Flat;
  });
}

// Stands in for the rule of a browser that no sound plays in a page before its
// first click or key press. The real rule does not hold here: Playwright gives
// each routed websocket message to the page as a user action. From that click on
// an AudioContext tells that it runs, also in a Firefox with no audio device,
// such as in the CI image, which never starts one.
async function standInAutoplayRule(page) {
  await page.addInitScript(() => {
    const { prototype } = window.AudioContext;
    const { resume } = prototype;
    const running = new WeakSet();
    let acted = false;
    for (const type of ['pointerdown', 'pointerup', 'touchend', 'keydown']) {
      window.addEventListener(
        type,
        ({ pointerType }) => {
          // a finger or a pen acts when it lifts, not when it goes down
          if (type !== 'pointerdown' || pointerType === 'mouse') acted = true;
        },
        true,
      );
    }
    Object.defineProperty(prototype, 'state', {
      get() {
        return running.has(this) ? 'running' : 'suspended';
      },
    });
    prototype.resume = async function () {
      if (!acted) return new Promise(() => {});
      resume.call(this).catch(() => {});
      // in a later task, as in a browser: a button sees its press before that
      await new Promise((resolve) => setTimeout(resolve));
      running.add(this);
      this.dispatchEvent(new Event('statechange'));
    };
  });
}

// Stands in for the VNC sessions of the named VMs of an experiment, and for
// an RFB server behind each of their VNC websockets. Other requests go on.
// screen(vm, x, y) gives the RGB of each pixel. Returns the RFB servers.
async function standInConsoles(page, { experiment, vms, screen = solidColor }) {
  const servers = rfbServers(screen);
  const vncPath = new RegExp(
    `^/api/v1/experiments/${experiment}/vms/([^/]+)/vnc$`,
  );
  await page.route(
    (url) => vncPath.test(url.pathname),
    (route) => {
      const path = new URL(route.request().url()).pathname;
      const vm = decodeURIComponent(vncPath.exec(path)[1]);
      if (!vms.includes(vm)) return route.fallback();
      return route.fulfill({ json: session(experiment, vm) });
    },
  );
  await routeVncSockets(page, servers);
  return servers;
}

module.exports = {
  EXP,
  WIDTH,
  HEIGHT,
  COLORS,
  VMS,
  SET_PIXEL_FORMAT,
  SET_ENCODINGS,
  UPDATE_REQUEST,
  startSoundServer,
  standInExperiment,
  standInAutoplayRule,
  standInConsoles,
};
