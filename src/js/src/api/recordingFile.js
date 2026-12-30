// The files of a recording, read in blocks for the recording player.

// Bytes in one request. A block arrives in seconds, so a paused recording holds
// no open connection that a proxy can end, and memory holds two blocks at most.
const BLOCK_BYTES = 4 * 1024 * 1024;

function noAnswer(err) {
  if (err.name === 'AbortError') throw err;
  throw new Error('the server does not answer');
}

async function getBlock({ url, token, signal }, offset, etag) {
  const headers = { Range: `bytes=${offset}-${offset + BLOCK_BYTES - 1}` };
  if (token) headers['X-phenix-auth-token'] = `bearer ${token}`;
  if (etag) headers['If-Range'] = etag;
  const response = await fetch(url, { headers, signal }).catch(noAnswer);
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    throw Object.assign(
      new Error(body?.message || `the server answered ${response.status}`),
      { status: response.status },
    );
  }
  if (offset > 0 && response.status !== 206)
    throw new Error('the file changed on the server');
  const bytes = new Uint8Array(await response.arrayBuffer().catch(noAnswer));
  const total = /\/(\d+)$/.exec(response.headers.get('Content-Range') ?? '');
  const length = total ? Number(total[1]) : offset + bytes.length;
  if (!bytes.length && offset < length)
    throw new Error('the server sent no data');
  return { bytes, length, etag: response.headers.get('ETag') };
}

/**
 * GET of a file in blocks, each with the size of the file. The next request
 * starts when a block is yielded. It uses `fetch` and takes the token from the
 * caller, because axios and the store do not belong in a worker.
 *
 * An answer of the server that is not a file gives an `Error` with its
 * `status`. An `AbortError` goes through as it is.
 *
 * @param {{ url: string, token?: string, signal?: AbortSignal }} file
 * @returns {AsyncGenerator<{ bytes: Uint8Array, length: number }>}
 */
export async function* readRecordingFile(file) {
  let offset = 0;
  let next = getBlock(file, 0);
  while (next) {
    const { bytes, length, etag } = await next;
    offset += bytes.length;
    next = offset < length ? getBlock(file, offset, etag) : null;
    // its error comes out when the caller asks for the block
    next?.catch(() => {});
    yield { bytes, length };
  }
}
