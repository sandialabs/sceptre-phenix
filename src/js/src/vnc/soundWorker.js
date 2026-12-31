// The Web Worker of one sound connection (see soundConnection.js). It takes
// one message, { url, port }, and posts what the connection reports. The page
// ends the connection by ending the worker (see useVncSound.js).

import { openSoundConnection } from './soundConnection.js';

self.addEventListener('message', ({ data: { url, port } }) =>
  openSoundConnection({
    url,
    port,
    report: (event) => self.postMessage(event),
  }),
);
