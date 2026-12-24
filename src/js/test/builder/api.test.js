import { describe, expect, test, vi } from 'vitest';

import {
  classifyError,
  CLEANUP_PATH,
  configPath,
  createBuilderApi,
  cursorPath,
  DISKS_PATH,
  documentPath,
  DOCUMENTS_PATH,
  DRAFTS_PATH,
  draftPath,
  errorMessage,
  experimentError,
  experimentPath,
  EXPORT_TOPOLOGY_PATH,
  fileHandle,
  fileTopology,
  GENERATE_PATH,
  LEGACY_PATH,
  MAX_REQUEST_BYTES,
  MAX_SOURCE_FILE_BYTES,
  publishIntent,
  publishPath,
  preconditionETag,
  readEnvelope,
  readIssues,
  readPublishResult,
  readETag,
  SCHEMA_PATH,
  serverCode,
  serverReason,
  serverRefusal,
  serverSentence,
  snapshotPath,
  sourceFileName,
  SOURCES_PATH,
  TooLargeError,
  topologyDocumentPath,
  watchSession,
} from '@/builder/api.js';
import { MAX_DOCUMENT_BYTES } from '@/builder/limits.js';

import { sampleDocument } from './fixtures.js';

// The app store that a refused session logs out (see watchSession).
const phenix = vi.hoisted(() => ({ auth: true, logout: null }));
vi.mock('@/store.js', () => ({ usePhenixStore: () => phenix }));

function fakeHttp(responses = {}) {
  const calls = [];
  const handler =
    (method) =>
    (url, ...rest) => {
      calls.push({ method, url, body: rest[0], config: rest[1] ?? rest[0] });

      const response = responses[`${method} ${url}`] ?? responses[url];

      if (response instanceof Error) {
        return Promise.reject(response);
      }

      return Promise.resolve(response ?? { data: {}, headers: {} });
    };

  return {
    calls,
    get: handler('get'),
    post: handler('post'),
    patch: handler('patch'),
    put: handler('put'),
    delete: handler('delete'),
  };
}

function httpError(status) {
  return Object.assign(new Error(`status ${status}`), {
    response: { status, data: {} },
  });
}

describe('routes', () => {
  test('match the documented backend contract', () => {
    expect(DRAFTS_PATH).toBe('builder/drafts');
    expect(SOURCES_PATH).toBe('builder/sources');
    expect(GENERATE_PATH).toBe('builder/generate');
    expect(LEGACY_PATH).toBe('builder/legacy');
    expect(EXPORT_TOPOLOGY_PATH).toBe('builder/export/topology');
    expect(DOCUMENTS_PATH).toBe('builder/documents');
    expect(CLEANUP_PATH).toBe('builder/cleanup');
    expect(SCHEMA_PATH).toBe('schemas/builder/v1');
    expect(draftPath('d1')).toBe('builder/drafts/d1');
    expect(snapshotPath('d1')).toBe('builder/drafts/d1/snapshots');
    expect(snapshotPath('d1', 's2')).toBe('builder/drafts/d1/snapshots/s2');
    expect(cursorPath('d1')).toBe('builder/drafts/d1/cursor');
    expect(publishPath('d1')).toBe('builder/drafts/d1/publish');
    expect(documentPath('doc 1')).toBe('builder/documents/doc%201');
    expect(topologyDocumentPath('core')).toBe(
      'builder/topologies/core/document',
    );
  });

  test('ids are URL encoded', () => {
    expect(draftPath('a/b c')).toBe('builder/drafts/a%2Fb%20c');
    expect(snapshotPath('d 1', 's/2')).toBe(
      'builder/drafts/d%201/snapshots/s%2F2',
    );
    expect(topologyDocumentPath('lab@site 1')).toBe(
      'builder/topologies/lab%40site%201/document',
    );
  });

  // A topology read from its Builder file has no document id: its row is
  // named by a handle no id can be.
  test('a file handle names its topology, and a document id names none', () => {
    expect(fileHandle('core')).toBe('file/core');
    expect(fileTopology('file/core')).toBe('core');
    expect(fileTopology(fileHandle('a.b-c_d@e'))).toBe('a.b-c_d@e');
    expect(fileTopology('f'.repeat(64))).toBe('');
    expect(fileTopology('')).toBe('');
    expect(fileTopology(undefined)).toBe('');
  });
});

describe('error classification', () => {
  test('names each state the UI must show', () => {
    expect(classifyError(httpError(409))).toBe('conflict');
    expect(classifyError(httpError(412))).toBe('conflict');
    expect(classifyError(httpError(428))).toBe('conflict');
    expect(classifyError(httpError(403))).toBe('forbidden');
    // An ended session is not a refusal of this user.
    expect(classifyError(httpError(401))).toBe('unauthenticated');
    expect(errorMessage('unauthenticated', httpError(401))).toBe(
      'Your session has ended. Log in again.',
    );
    expect(classifyError(httpError(404))).toBe('missing');
    expect(classifyError(httpError(413))).toBe('too-large');
    expect(classifyError(httpError(400))).toBe('invalid');
    expect(classifyError(httpError(422))).toBe('invalid');
    expect(classifyError(httpError(500))).toBe('error');
    expect(classifyError(new Error('network'))).toBe('offline');
  });

  // The Builder then logs out, as other pages do.
  test('says when the server refuses the session, and fails as the client does', async () => {
    const ended = vi.fn();
    const http = watchSession(
      fakeHttp({
        'post builder/drafts': httpError(401),
        'get builder/sources': httpError(403),
      }),
      ended,
    );
    const api = createBuilderApi(http);

    await expect(api.createDraft({ document: {} })).rejects.toMatchObject({
      response: { status: 401 },
    });
    expect(ended).toHaveBeenCalledOnce();
    await expect(api.getSources()).rejects.toMatchObject({
      response: { status: 403 },
    });
    await expect(api.listDrafts()).resolves.toMatchObject({ all: [] });
    expect(ended).toHaveBeenCalledOnce();
  });

  // Requests that fail together log out once, as the first logout ends auth.
  test('a refused session logs out once', async () => {
    phenix.auth = true;
    phenix.logout = vi.fn(() => {
      phenix.auth = false;
    });
    const api = createBuilderApi(
      watchSession(fakeHttp({ 'post builder/drafts': httpError(401) })),
    );

    await Promise.all([
      expect(api.createDraft({ document: {} })).rejects.toMatchObject({
        response: { status: 401 },
      }),
      expect(api.createDraft({ document: {} })).rejects.toMatchObject({
        response: { status: 401 },
      }),
    ]);
    expect(phenix.logout).toHaveBeenCalledOnce();
  });

  test('messages explain what happened', () => {
    expect(errorMessage('conflict')).toMatch(/changed on the server/i);
    // Nothing here knows whether work was kept locally, so it never says so.
    expect(errorMessage('offline')).not.toMatch(/kept in this browser/i);
    expect(errorMessage('offline')).toMatch(/could not reach the server/i);
    // The server's reason is shown as a sentence.
    expect(
      errorMessage('forbidden', {
        response: { data: { error: 'no write access' } },
      }),
    ).toBe('No write access.');
    // A proxy's 413 gives no reason.
    expect(errorMessage('too-large', httpError(413))).toBe(
      'This diagram is too large to save.',
    );
    // Without a reason from the server, a 403 means the role lacks the
    // Builder.
    expect(errorMessage('forbidden', httpError(403))).toBe(
      'Your role does not include Builder.',
    );
  });

  test('a generic server message gives way to the cause, without paths or ids', () => {
    const rejected = (data) => ({ response: { status: 422, data } });

    expect(
      serverReason(
        rejected({
          message:
            'unable to save Builder draft e11aa62f-3289-4051-a661-bc2fa63429ba',
          cause:
            'builder: invalid request: document: is not a valid builder document: invalid Builder document: nodes[1].device.hostname: duplicate hostname "node-2" (also nodes[0])',
        }),
      ),
    ).toBe('Duplicate hostname "node-2".');
    expect(
      serverReason(
        rejected({ cause: 'hostname a is bad. hostname b is bad. c is bad' }),
      ),
    ).toBe('Hostname a is bad (and 2 more problems).');
    // A message that says what is wrong is used, as a sentence.
    expect(
      serverReason(
        rejected({
          message: 'cannot open Scenario configs',
          cause: 'unsupported config kind for a Builder document: "Scenario"',
        }),
      ),
    ).toBe('Cannot open Scenario configs.');
    expect(
      serverReason(
        rejected({ message: 'the config file is not valid JSON or YAML' }),
      ),
    ).toBe('The config file is not valid JSON or YAML.');
    // Without a cause, the message is used, but never an id.
    expect(
      serverReason(
        rejected({
          message:
            'unable to save Builder draft e11aa62f-3289-4051-a661-bc2fa63429ba',
        }),
      ),
    ).toBe('Unable to save Builder draft.');
    expect(
      serverReason(
        rejected({
          message: 'draft e11aa62f-3289-4051-a661-bc2fa63429ba not found',
        }),
      ),
    ).toBe('Draft not found.');
    // An id inside a longer path takes nothing before it along.
    expect(
      serverReason(
        rejected({
          message:
            'file /phenix/topologies/e11aa62f-3289-4051-a661-bc2fa63429ba/lab.json is missing',
        }),
      ),
    ).toBe('File /phenix/topologies//lab.json is missing.');
    expect(serverReason(new Error('network'))).toBe('');
    expect(errorMessage('invalid', rejected({}))).toMatch(/invalid/i);
  });

  // A 422 publish refusal names the interfaces to fix, in the message or the
  // cause. A Builder file refusal keeps the path it names whole.
  test('a sentence written to be shown is shown word for word', () => {
    const refused = (status, message) =>
      Object.assign(new Error('refused'), {
        response: { status, data: { message, cause: '' } },
      });
    const path =
      '/phenix/topologies/0f8fad5b-d9cb-469f-a165-70867728950e/lab.builder.json';
    const missing = refused(
      404,
      `Builder file ${path} does not exist on this server.`,
    );

    expect(serverSentence(missing)).toBe(
      `Builder file ${path} does not exist on this server.`,
    );
    expect(serverReason(missing)).not.toContain('0f8fad5b');
    expect(
      serverSentence(
        refused(404, 'Builder document of topology core not found'),
      ),
    ).toBe('Builder document of topology core not found.');
    expect(serverSentence(refused(500, ''))).toBe('');
    expect(serverSentence(new Error('offline'))).toBe('');
    expect(
      serverSentence({ response: { status: 502, data: '<html>Bad gateway' } }),
    ).toBe('');
  });

  test('a refused publish says what to fix', () => {
    const rejected = (data) => ({ response: { status: 422, data } });
    const vlan =
      'interface "eth1" of device "server" has no VLAN: connect it to a network, or enter a VLAN for it';

    expect(
      errorMessage(
        'invalid',
        rejected({
          message: `cannot publish topology lab: ${vlan}`,
          cause: `validating topology projection: ${vlan}`,
        }),
      ),
    ).toBe(`Cannot publish topology lab: ${vlan}.`);
    expect(
      serverReason(
        rejected({
          message: 'Builder document cannot be published as topology lab',
          cause: `validating topology projection: ${vlan}. interface #2 of device "client" has no VLAN: connect it to a network, or enter a VLAN for it`,
        }),
      ),
    ).toBe(`I${vlan.slice(1)} (and 1 more problem).`);
    // A schema error repeats itself for each kind of node it could be.
    const schema =
      'Error at "/nodes/1/network/interfaces/0": Error at "/mtu": value must be an integer';

    expect(
      serverReason(
        rejected({
          message: 'Builder document cannot be published as topology lab',
          cause: `validating topology projection: config validation failed: ${schema} | ${schema} | Error at "/nodes/1/external": property "external" is missing`,
        }),
      ),
    ).toBe(`${schema} (and 1 more problem).`);
    expect(
      serverReason(
        rejected({
          message: 'Builder document cannot be projected',
          cause:
            'invalid Builder document: nodes[1].device.hostname: duplicate hostname "node-2" (also nodes[0])',
        }),
      ),
    ).toBe('Duplicate hostname "node-2".');
  });
});

describe('envelopes', () => {
  test('etags are read from header bags and Maps', () => {
    expect(readETag({ headers: { etag: '"3"' } })).toBe('"3"');
    expect(readETag({ headers: new Map([['etag', '"4"']]) })).toBe('"4"');
    expect(readETag({})).toBeNull();
  });

  test('a refused precondition gives the draft’s current etag, for the request to be sent again', () => {
    const refused = (headers, status = 412) => ({
      response: { status, headers },
    });

    expect(preconditionETag(refused({ etag: '"7"' }))).toBe('"7"');
    expect(preconditionETag(refused({ ETag: ' "8" ' }))).toBe('"8"');
    expect(preconditionETag(refused(new Map([['etag', '"9"']])))).toBe('"9"');
    // No header, or no tag in it: the caller reads the draft instead.
    expect(preconditionETag(refused({}))).toBeNull();
    expect(preconditionETag(refused(undefined))).toBeNull();
    expect(preconditionETag(refused({ etag: '' }))).toBeNull();
    expect(preconditionETag(refused({ etag: '*' }))).toBeNull();
    // A tag a compressing proxy rewrote is not the draft's.
    expect(preconditionETag(refused({ etag: 'W/"7"' }))).toBeNull();
    expect(preconditionETag(refused({ etag: '"7-gzip"' }))).toBeNull();
    // Only a refused precondition carries it.
    expect(preconditionETag(refused({ etag: '"7"' }, 409))).toBeNull();
    expect(preconditionETag(new Error('Network Error'))).toBeNull();
    expect(preconditionETag(null)).toBeNull();
  });

  // A compressing proxy rewrites the header, which the server's If-Match
  // then refuses. The body keeps the server's own tag.
  test('etags are read from the body before a header a proxy rewrote', () => {
    const draft = { id: 'd1', createdBy: 'alice', etag: '"3"' };

    expect(readETag({ data: draft, headers: { etag: 'W/"3"' } })).toBe('"3"');
    expect(
      readEnvelope({ data: draft, headers: { etag: '"3-gzip"' } }).etag,
    ).toBe('"3"');
    // A publish result carries it in its draft.
    expect(
      readETag({
        data: { status: 'succeeded', draft: { ...draft, etag: '"5"' } },
        headers: new Map([['etag', 'W/"5"']]),
      }),
    ).toBe('"5"');
    // A body without one falls back to the header.
    expect(readETag({ data: { snapshot: {} }, headers: { etag: '"6"' } })).toBe(
      '"6"',
    );
  });

  test('an envelope carries metadata, document, history and cursor', () => {
    const envelope = readEnvelope({
      data: {
        draft: { id: 'd1', createdBy: 'alice', cursor: 2 },
        document: { metadata: { id: 'doc' } },
        history: [{ id: 's1' }],
      },
      headers: { etag: '"7"' },
    });

    expect(envelope.draft.createdBy).toBe('alice');
    expect(envelope.document.metadata.id).toBe('doc');
    expect(envelope.history).toEqual([{ id: 's1' }]);
    expect(envelope.cursor).toBe(2);
    expect(envelope.etag).toBe('"7"');

    // A save answers with the draft alone: its history is unknown, not
    // empty.
    const saved = readEnvelope({
      data: { id: 'd1', createdBy: 'alice', cursor: 1, snapshotId: 's2' },
      headers: { etag: '"8"' },
    });

    expect(saved.history).toBeNull();
    expect(saved.draft.snapshotId).toBe('s2');

    // Nor does an answer with no body hold a document or a tag.
    expect(readEnvelope({ data: '', headers: {} })).toEqual({
      draft: {},
      document: null,
      history: null,
      cursor: 0,
      etag: null,
    });
  });
});

describe('client', () => {
  // The server's list route sends the snapshots and the cursor only.
  test('the snapshots of a draft are read from the list route', async () => {
    const snapshots = [{ id: 's1' }, { id: 's2' }];
    const api = createBuilderApi(
      fakeHttp({
        'get builder/drafts/d1/snapshots': {
          data: { snapshots, cursor: 1 },
          headers: {},
        },
        'get builder/drafts/d2/snapshots': {
          data: { history: snapshots },
          headers: {},
        },
      }),
    );

    expect(await api.listSnapshots('d1')).toEqual(snapshots);
    expect(await api.listSnapshots('d2')).toEqual([]);
  });

  test('a snapshot is appended with If-Match, never a whole draft PUT', async () => {
    const { doc } = sampleDocument();
    const http = fakeHttp({
      'post builder/drafts/d1/snapshots': {
        data: { draft: { id: 'd1' }, document: doc },
        headers: { etag: '"2"' },
      },
    });
    const api = createBuilderApi(http);

    const envelope = await api.appendSnapshot(
      'd1',
      { document: doc, summary: 'Added a device' },
      '"1"',
    );

    expect(http.calls).toHaveLength(1);
    expect(http.calls[0].method).toBe('post');
    expect(http.calls[0].body.document).toEqual(doc);
    expect(http.calls[0].body.summary).toBe('Added a device');
    expect(http.calls[0].config.headers['If-Match']).toBe('"1"');
    expect(envelope.etag).toBe('"2"');
    expect(http.calls.some((call) => call.method === 'put')).toBe(false);
  });

  test('a draft is created with its request, and read from the answer', async () => {
    const { doc } = sampleDocument();
    const http = fakeHttp({
      [`post ${DRAFTS_PATH}`]: {
        data: { draft: { id: 'd1', etag: '"1"' } },
        headers: {},
      },
    });
    const request = { title: 'Lab', sourceToken: '', document: doc };

    await expect(
      createBuilderApi(http).createDraft(request),
    ).resolves.toMatchObject({ draft: { id: 'd1' }, etag: '"1"' });
    expect(http.calls[0].body).toEqual(request);
  });

  // The server refuses an oversized body before reading it, which Firefox
  // reports as offline, so the client refuses such an upload first.
  test('an upload the server would refuse for its size is not sent', async () => {
    const http = fakeHttp();
    const api = createBuilderApi(http);
    const big = { name: 'big', notes: 'x'.repeat(MAX_DOCUMENT_BYTES) };
    // Two bytes per character as UTF-8: over the limit in bytes only.
    const wide = { name: 'wide', notes: 'é'.repeat(MAX_DOCUMENT_BYTES / 2) };

    for (const request of [
      () => api.appendSnapshot('d1', { document: big }, '"1"'),
      () => api.createDraft({ title: 'wide', document: wide }),
      () => api.generate({ content: 'y'.repeat(MAX_DOCUMENT_BYTES + 1) }),
      () => api.convertLegacy({ content: '<'.repeat(MAX_DOCUMENT_BYTES + 1) }),
      () => api.exportTopology(big, 'big'),
    ]) {
      const error = await request().catch((failure) => failure);

      expect(error).toBeInstanceOf(TooLargeError);
      expect(classifyError(error)).toBe('too-large');
    }

    expect(http.calls).toEqual([]);
    expect(
      errorMessage(
        'too-large',
        await api
          .appendSnapshot('d1', { document: big }, '"1"')
          .catch((failure) => failure),
      ),
    ).toBe('This diagram is larger than the 5 MiB limit.');
    expect(
      errorMessage(
        'too-large',
        await api
          .generate({ content: 'y'.repeat(MAX_DOCUMENT_BYTES + 1) })
          .catch((failure) => failure),
      ),
    ).toBe('The config file is larger than the 5 MiB limit.');
    expect(
      errorMessage(
        'too-large',
        await api
          .convertLegacy({
            content: '<'.repeat(MAX_DOCUMENT_BYTES + 1),
            name: 'plant',
          })
          .catch((failure) => failure),
      ),
    ).toBe('The legacy diagram is larger than the 5 MiB limit.');
    expect(MAX_REQUEST_BYTES).toBe(MAX_DOCUMENT_BYTES + 1024 * 1024);

    // Just under the limit, it is sent.
    const fits = { notes: 'x'.repeat(MAX_DOCUMENT_BYTES - 64) };
    await api.appendSnapshot('d1', { document: fits }, '"1"');
    expect(http.calls).toHaveLength(1);

    // The rest of the request has a limit of its own.
    const summary = 's'.repeat(1024);
    await api.appendSnapshot('d1', { document: fits, summary }, '"1"');
    expect(http.calls).toHaveLength(2);
    await expect(
      api.appendSnapshot(
        'd1',
        { document: fits, summary: 's'.repeat(MAX_REQUEST_BYTES) },
        '"1"',
      ),
    ).rejects.toThrow('This request is larger than the 6 MiB limit.');
    expect(http.calls).toHaveLength(2);
  });

  // The body of an answer can be empty or of another shape, as from a proxy
  // or another version of the server.
  test.each([
    ['listDrafts', [], { all: [], published: [], damaged: [] }],
    [
      'cleanUpStorage',
      [],
      { drafts: [], documents: 0, content: 0, incomplete: false },
    ],
    [
      'getSources',
      [],
      { images: [], topologies: [], scenarios: [], experiments: [] },
    ],
    [
      'generate',
      [{ content: '{}' }],
      { document: {}, warnings: [], source: null },
    ],
    [
      'convertLegacy',
      [{ content: '<a/>', name: '' }],
      { document: undefined, warnings: [], source: null },
    ],
    ['resolvePackage', [{}], {}],
    ['getTopologyDocument', ['core'], { topologyDiffers: false }],
    ['getDocument', ['p1'], {}],
    ['createTemplates', [{ templates: [] }], { created: [], collection: null }],
    [
      'listLayerSets',
      [],
      { layerSets: [], defaultId: null, defaultEtag: null, damaged: 0 },
    ],
    ['setDefaultLayerSet', [''], { defaultId: null, defaultEtag: null }],
  ])(
    '%s reads an answer with no body as empty',
    async (method, args, empty) => {
      const answer = async () => ({ data: null, headers: {} });
      const api = createBuilderApi({ get: answer, post: answer, put: answer });

      await expect(api[method](...args)).resolves.toEqual(empty);
    },
  );

  test('an answer without a topology or a package is refused', async () => {
    const answers = (data) =>
      createBuilderApi({ post: async () => ({ data }) });

    for (const data of [null, { package: 'text' }]) {
      await expect(answers(data).exportTopology({})).rejects.toThrow(
        'The server sent an unexpected topology.',
      );
      await expect(answers(data).buildPackage({}, [])).rejects.toThrow(
        'The server sent an unexpected package.',
      );
    }

    // Without its name, the topology keeps the one asked for, and warnings
    // of another shape are no warnings.
    await expect(
      answers({ yaml: 'spec: {}' }).exportTopology({}, 'core'),
    ).resolves.toMatchObject({ name: 'core', yaml: 'spec: {}' });
    await expect(
      answers({ package: { document: {} }, warnings: 'none' }).buildPackage(
        {},
        [],
      ),
    ).resolves.toEqual({ package: { document: {} }, warnings: [] });
  });

  test('a snapshot, a published diagram and the schema are read from their routes', async () => {
    const { doc } = sampleDocument();
    const schema = { $defs: {} };
    const api = createBuilderApi(
      fakeHttp({
        'get builder/drafts/d1/snapshots/s1': {
          data: { document: doc },
          headers: {},
        },
        [`get ${documentPath('p1')}`]: { data: { document: doc } },
        // The document alone, as the route of a stored document sends it.
        [`get ${documentPath('p2')}`]: { data: doc },
        [`get ${SCHEMA_PATH}`]: { data: schema },
      }),
    );

    expect((await api.getSnapshot('d1', 's1')).document).toEqual(doc);
    await expect(api.getDocument('p1')).resolves.toEqual(doc);
    await expect(api.getDocument('p2')).resolves.toEqual(doc);
    await expect(api.getSchema()).resolves.toEqual(schema);
  });

  test('a package is resolved whole, unless it is too large to send', async () => {
    const http = fakeHttp({
      'post builder/package/resolve': { data: { dependencies: [] } },
    });
    const api = createBuilderApi(http);
    const pkg = { document: { metadata: { name: 'core' } } };

    await expect(api.resolvePackage(pkg)).resolves.toEqual({
      dependencies: [],
    });
    expect(http.calls[0].body).toEqual(pkg);
    await expect(
      api.resolvePackage({ notes: 'x'.repeat(MAX_DOCUMENT_BYTES) }),
    ).rejects.toThrow('This package is larger than the 5 MiB limit.');
    expect(http.calls).toHaveLength(1);
  });

  test('a preflight names the experiment only when there is one', async () => {
    const http = fakeHttp({
      'post builder/drafts/d1/preflight': { data: { checks: [] } },
    });
    const api = createBuilderApi(http);

    await api.preflight('d1', { checks: ['network'], experiment: 'lab' });
    await api.preflight('d1', { checks: ['network'] });

    expect(http.calls.map((call) => call.body)).toEqual([
      { checks: ['network'], experiment: 'lab' },
      { checks: ['network'] },
    ]);
  });

  test('the cursor moves with PATCH and If-Match', async () => {
    const http = fakeHttp();
    const api = createBuilderApi(http);

    await api.moveCursor('d1', { index: 4 }, '"9"');

    expect(http.calls[0]).toMatchObject({
      method: 'patch',
      url: 'builder/drafts/d1/cursor',
      body: { index: 4 },
    });
    expect(http.calls[0].config.headers['If-Match']).toBe('"9"');
  });

  test('deleting a draft sends If-Match', async () => {
    const http = fakeHttp();
    const api = createBuilderApi(http);

    await api.deleteDraft('d1', '"3"');

    expect(http.calls[0].method).toBe('delete');
    expect(http.calls[0].body.headers['If-Match']).toBe('"3"');
  });

  test('deleting a published diagram deletes its document path, with its tag', async () => {
    const http = fakeHttp();

    expect(await createBuilderApi(http).deleteDocument('doc 1', '"ab"')).toBe(
      true,
    );
    expect(http.calls).toEqual([
      expect.objectContaining({
        method: 'delete',
        url: 'builder/documents/doc%201',
      }),
    ]);
    expect(http.calls[0].body.headers['If-Match']).toBe('"ab"');
  });

  // The answer is the draft, as a save's is: its ETag is read from the body.
  test('deleting a snapshot sends If-Match and reads the draft it answers with', async () => {
    const http = fakeHttp({
      'delete builder/drafts/d1/snapshots/s%202': {
        data: { id: 'd1', cursor: 1, snapshots: 2, etag: '"8"' },
        headers: { etag: 'W/"8"' },
      },
    });
    const envelope = await createBuilderApi(http).deleteSnapshot(
      'd1',
      's 2',
      '"7"',
    );

    expect(http.calls[0].method).toBe('delete');
    expect(http.calls[0].body.headers['If-Match']).toBe('"7"');
    expect(envelope).toMatchObject({
      draft: { id: 'd1', snapshots: 2 },
      history: null,
      cursor: 1,
      etag: '"8"',
    });
  });

  test('publishing sends only the intent, never the document', async () => {
    const http = fakeHttp({
      'post builder/drafts/d1/publish': {
        data: { stages: [{ name: 'topology', status: 'created' }] },
        headers: { etag: '"5"' },
      },
    });
    const api = createBuilderApi(http);
    const { doc } = sampleDocument();
    const result = await api.publish(
      'd1',
      {
        mode: 'topology',
        topology: { name: 'core', action: 'create' },
        document: doc,
      },
      '"4"',
    );

    expect(http.calls[0].config.headers['If-Match']).toBe('"4"');
    expect(http.calls[0].body).toEqual({
      mode: 'topology',
      topology: { name: 'core', action: 'create' },
    });
    expect(http.calls[0].body.document).toBeUndefined();
    expect(result.etag).toBe('"5"');
    expect(result.result.ok).toBe(true);
  });

  test('a non-success partial response remains inspectable', async () => {
    const error = Object.assign(new Error('partial publication'), {
      response: {
        status: 500,
        data: {
          status: 'partial',
          stages: [
            { name: 'document', status: 'created' },
            { name: 'topology', status: 'failed' },
          ],
        },
        headers: { etag: '"4"' },
      },
    });
    const http = fakeHttp({
      'post builder/drafts/d1/publish': error,
    });

    const response = await createBuilderApi(http).publish(
      'd1',
      {
        mode: 'topology',
        topology: { name: 'core', action: 'create' },
      },
      '"4"',
    );

    expect(response.result.partial).toBe(true);
    expect(response.result.failed).toHaveLength(1);
    expect(response.etag).toBe('"4"');

    // Any other failure is not a result.
    const refused = httpError(409);

    await expect(
      createBuilderApi(
        fakeHttp({ 'post builder/drafts/d1/publish': refused }),
      ).publish(
        'd1',
        { mode: 'topology', topology: { name: 'core', action: 'create' } },
        '"4"',
      ),
    ).rejects.toBe(refused);
  });

  test('a publish intent keeps the experiment and its scenario, by name alone', () => {
    expect(
      publishIntent({
        mode: 'topology-experiment',
        topology: { name: ' core ', action: 'update' },
        scenario: {
          name: ' sc ',
          action: 'update',
          expectedDigest: `sha256:${'a'.repeat(64)}`,
        },
        experiment: { name: 'exp', action: 'create' },
      }),
    ).toEqual({
      mode: 'topology-experiment',
      topology: { name: 'core', action: 'update' },
      scenario: { name: 'sc' },
      experiment: { name: 'exp', action: 'create' },
    });

    // No scenario is no scenario key: the experiment then has none.
    expect(
      publishIntent({
        mode: 'topology-experiment',
        topology: { name: 'core', action: 'create' },
        scenario: { name: '' },
        experiment: { name: 'exp', action: 'create' },
      }),
    ).not.toHaveProperty('scenario');
  });

  test('a publish intent refuses missing or unusable targets', () => {
    expect(() => publishIntent({ mode: 'topology' })).toThrow(/topology name/i);
    expect(() =>
      publishIntent({ topology: { name: 'core', action: 'delete' } }),
    ).toThrow(/topology name/i);
    expect(() =>
      publishIntent({
        mode: 'topology-experiment',
        topology: { name: 'core', action: 'create' },
      }),
    ).toThrow(/experiment name/i);
    // A topology alone names no scenario: the server refuses one there.
    expect(
      publishIntent({
        mode: 'topology',
        topology: { name: 'core', action: 'create' },
        scenario: { name: 'sc' },
      }).scenario,
    ).toBeUndefined();
  });

  test('a partial publish is reported as partial, not as success', () => {
    const failure = {
      code: 'publish.stage.failed',
      severity: 'error',
      message: 'experiment publication failed',
    };
    const result = readPublishResult({
      data: {
        stages: [
          { name: 'topology', status: 'created' },
          { name: 'experiment', status: 'failed', error: 'name taken' },
        ],
        warnings: [
          {
            code: 'publish.broadcast.failed',
            severity: 'warning',
            message: 'check the image',
          },
        ],
        errors: [failure],
      },
    });

    expect(result.status).toBe('partial');
    expect(result.partial).toBe(true);
    expect(result.ok).toBe(false);
    expect(result.failed).toHaveLength(1);
    expect(result.failed[0].message).toBe('name taken');
    expect(result.warnings).toEqual(['check the image']);
    expect(result.warningIssues).toEqual([
      {
        code: 'publish.broadcast.failed',
        severity: 'warning',
        message: 'check the image',
      },
    ]);
    expect(result.errors).toEqual(['experiment publication failed']);
    expect(result.errorIssues).toEqual([failure]);
    expect(result.retry).toBe(false);
  });

  test('stages without a name or a status are read by what they hold', () => {
    const result = readPublishResult({
      data: {
        stages: [
          { stage: 'topology', ref: 'Topology/core' },
          { error: 'name taken' },
        ],
      },
    });

    expect(result.stages).toEqual([
      { name: 'topology', status: 'ok', message: '', config: 'Topology/core' },
      { name: 'stage', status: 'failed', message: 'name taken', config: null },
    ]);
    expect(result.status).toBe('partial');
    expect(
      readPublishResult({ data: { stages: [{ error: 'name taken' }] } }).status,
    ).toBe('failed');
  });

  // The summary says it, so the list of warnings does not repeat it.
  test('a partial publish the server says can be finished is read as such, without the advice in its warnings', () => {
    const result = readPublishResult({
      data: {
        status: 'partial',
        stages: [
          { name: 'topology', status: 'created' },
          { name: 'experiment', status: 'failed' },
        ],
        warnings: [
          {
            code: 'publish.retry.available',
            severity: 'warning',
            message:
              'Publish again with the same choices to finish. The server skips the stages that are already done.',
          },
          {
            code: 'publish.broadcast.failed',
            severity: 'warning',
            message: 'check the image',
          },
        ],
      },
    });

    expect(result.partial).toBe(true);
    expect(result.retry).toBe(true);
    expect(result.warnings).toEqual(['check the image']);
    expect(result.warningIssues.map((issue) => issue.code)).toEqual([
      'publish.broadcast.failed',
    ]);
  });

  // A plain message is an issue of no code, and an entry with no message none.
  test('issues are read with their codes and severities', () => {
    expect(
      readIssues(
        [
          'plain words',
          { code: 'node.hostname.duplicate', message: 'twice', nodeId: 'n1' },
          { code: 'publish.broadcast.failed', severity: 'odd', message: 'x' },
          { code: 'no.message.here' },
          '',
          7,
        ],
        'warning',
      ),
    ).toEqual([
      { code: '', severity: 'warning', message: 'plain words' },
      {
        code: 'node.hostname.duplicate',
        severity: 'warning',
        message: 'twice',
        nodeId: 'n1',
      },
      { code: 'publish.broadcast.failed', severity: 'warning', message: 'x' },
    ]);
    expect(readIssues(undefined)).toEqual([]);
  });

  test('a refusal is read with its code, its reason and its scenario', () => {
    const refused = (data) => ({ response: { status: 422, data } });

    expect(
      serverRefusal(
        refused({
          code: 'publish.scenario.missing',
          message: 'scenario ntp does not exist',
          cause: '',
          metadata: { scenario: 'ntp' },
        }),
      ),
    ).toEqual({
      code: 'publish.scenario.missing',
      reason: 'Scenario ntp does not exist.',
      scenario: 'ntp',
    });
    expect(serverCode(refused({ message: 'x' }))).toBe('');
    expect(serverRefusal(undefined)).toEqual({
      code: '',
      reason: '',
      scenario: '',
    });
  });

  test('a publish with no stage results is a success', () => {
    const result = readPublishResult({ data: { topology: { name: 'core' } } });

    expect(result.status).toBe('succeeded');
    expect(result.ok).toBe(true);
    expect(result.topology).toEqual({ name: 'core' });
    expect(readPublishResult({ data: '' })).toMatchObject({
      ok: true,
      topology: null,
    });
  });

  // A dry run of the cleanup only asks. The cleanup itself has no query.
  test('cleans up storage, or only asks what a cleanup removes', async () => {
    const http = fakeHttp({
      'post builder/cleanup?dryRun=true': {
        data: {
          dryRun: true,
          drafts: ['a', 7, 'b'],
          documents: 2,
          content: -1,
        },
        headers: {},
      },
      'post builder/cleanup': {
        data: { dryRun: false, drafts: null, documents: 'x', content: 3 },
        headers: { warning: '199 phenix "clean up storage succeeded"' },
      },
    });
    const api = createBuilderApi(http);

    await expect(api.cleanUpStorage({ dryRun: true })).resolves.toEqual({
      drafts: ['a', 'b'],
      documents: 2,
      content: 0,
      incomplete: false,
    });
    // A Warning says that a part of the cleanup failed, whether the headers
    // are an object or have a get method.
    await expect(api.cleanUpStorage()).resolves.toEqual({
      drafts: [],
      documents: 0,
      content: 3,
      incomplete: true,
    });
    await expect(
      createBuilderApi({
        post: async () => ({ headers: new Headers({ Warning: '199 x "y"' }) }),
      }).cleanUpStorage(),
    ).resolves.toMatchObject({ incomplete: true });
    expect(http.calls.map(({ method, url }) => `${method} ${url}`)).toEqual([
      'post builder/cleanup?dryRun=true',
      'post builder/cleanup',
    ]);
  });

  // Every user's drafts are one list.
  test('drafts are listed together, and the damaged are marked', async () => {
    const mine = { id: 'a', createdBy: 'alice' };
    const theirs = { id: 'b', createdBy: 'bob' };
    const http = fakeHttp({
      'get builder/drafts': {
        data: { drafts: [mine, theirs] },
        headers: {},
      },
    });

    await expect(createBuilderApi(http).listDrafts()).resolves.toEqual({
      all: [mine, theirs],
      published: [],
      damaged: [],
    });

    const damaged = { id: 'c', createdBy: 'alice', etag: '"7"' };
    const withDamaged = fakeHttp({
      'get builder/drafts': {
        data: { drafts: [], published: [{ id: 'p1' }], damaged: [damaged] },
        headers: {},
      },
    });

    await expect(createBuilderApi(withDamaged).listDrafts()).resolves.toEqual({
      all: [],
      published: [{ id: 'p1' }],
      damaged: [{ ...damaged, damaged: true }],
    });
  });

  test('a topology read from its Builder file is listed under a handle', async () => {
    const stored = {
      source: 'store',
      id: 'a'.repeat(64),
      digest: `sha256:${'b'.repeat(64)}`,
      size: 512,
      target: 'core',
      kind: 'Topology',
      config: 'Topology/core',
      draftId: 'd1',
      createdAt: '2026-10-01T15:04:05Z',
      createdBy: 'alice',
    };
    const file = {
      source: 'file',
      target: 'plant',
      kind: 'Topology',
      config: 'Topology/plant',
      path: '/phenix/topologies/plant/plant.builder.json',
    };
    const http = fakeHttp({
      [DOCUMENTS_PATH]: { data: { documents: [stored, file] } },
    });
    const documents = await createBuilderApi(http).listDocuments();

    // A stored row is as the server sent it. A file row gains only its id.
    expect(documents).toEqual([stored, { ...file, id: 'file/plant' }]);
    expect(fileTopology(documents[1].id)).toBe('plant');

    await expect(
      createBuilderApi(
        fakeHttp({ [DOCUMENTS_PATH]: { data: {} } }),
      ).listDocuments(),
    ).resolves.toEqual([]);
  });

  test('the document a topology references is read by its name', async () => {
    const { doc } = sampleDocument();
    const row = {
      source: 'file',
      target: 'plant',
      kind: 'Topology',
      config: 'Topology/plant',
      path: '/phenix/topologies/plant/plant.builder.yaml',
      digest: `sha256:${'c'.repeat(64)}`,
      size: 2048,
      document: doc,
    };
    const http = fakeHttp({
      'builder/topologies/plant/document': {
        data: { ...row, topologyDiffers: true },
      },
      'builder/topologies/core/document': {
        data: { ...row, source: 'store', id: 'p1', target: 'core', path: '' },
      },
    });
    const api = createBuilderApi(http);

    await expect(api.getTopologyDocument('plant')).resolves.toEqual({
      ...row,
      id: 'file/plant',
      topologyDiffers: true,
    });
    expect(http.calls[0]).toMatchObject({
      method: 'get',
      url: 'builder/topologies/plant/document',
    });

    // A stored document keeps its id, and a row that does not say the
    // topology differs does not differ.
    const stored = await api.getTopologyDocument('core');

    expect(stored.id).toBe('p1');
    expect(stored.topologyDiffers).toBe(false);
  });

  test('a draft records the name of the uploaded file only when the server would', () => {
    expect(sourceFileName('plant.builder.json')).toBe('plant.builder.json');
    expect(sourceFileName('Übung 1 (final).yaml')).toBe('Übung 1 (final).yaml');
    expect(sourceFileName('a'.repeat(MAX_SOURCE_FILE_BYTES))).toBe(
      'a'.repeat(MAX_SOURCE_FILE_BYTES),
    );
    // What ValidateSourceFile refuses is left out, not sent.
    expect(sourceFileName('a'.repeat(MAX_SOURCE_FILE_BYTES + 1))).toBe('');
    // Bytes, not characters: 86 three-byte characters are 258 bytes.
    expect(sourceFileName('€'.repeat(86))).toBe('');
    expect(sourceFileName('dir/plant.json')).toBe('');
    expect(sourceFileName('dir\\plant.json')).toBe('');
    expect(sourceFileName('.')).toBe('');
    expect(sourceFileName('..')).toBe('');
    expect(sourceFileName('plant\n.json')).toBe('');
    expect(sourceFileName('plant\u007f.json')).toBe('');
    expect(sourceFileName('')).toBe('');
    expect(sourceFileName(undefined)).toBe('');
    // A name that only starts with dots is a file name.
    expect(sourceFileName('...json')).toBe('...json');
  });

  test('generate returns the document and its warnings', async () => {
    const http = fakeHttp({
      'post builder/generate': {
        data: { document: { id: 'x' }, warnings: ['dropped a field'] },
        headers: {},
      },
    });

    await expect(
      createBuilderApi(http).generate({ kind: 'topology', name: 'core' }),
    ).resolves.toEqual({
      document: { id: 'x' },
      warnings: ['dropped a field'],
      source: null,
    });
    expect(http.calls[0].body).toEqual({ source: 'topology/core' });
  });

  test('generate sends uploaded config content without a source token', async () => {
    const http = fakeHttp({
      'post builder/generate': {
        data: {
          document: { id: 'x' },
          warnings: [],
          source: { stored: false },
        },
        headers: {},
      },
    });
    const content = 'apiVersion: phenix.sandia.gov/v1\nkind: Topology\n';

    await createBuilderApi(http).generate({ content });

    expect(http.calls[0].body).toEqual({ content });
  });

  test('generate sends each import choice only when it is made', async () => {
    const http = fakeHttp({
      'post builder/generate': {
        data: { document: { id: 'x' }, warnings: [] },
        headers: {},
      },
    });
    const api = createBuilderApi(http);
    const stored = { kind: 'Topology', name: 'site' };
    const sent = () => http.calls.at(-1).body;

    // A choice that was not offered, or not made, is left out.
    await api.generate({ ...stored, copy: false, newName: '', includes: '' });
    expect(sent()).toEqual({ source: 'Topology/site' });

    await api.generate({ ...stored, includes: 'keep' });
    expect(sent()).toEqual({ source: 'Topology/site', includes: 'keep' });

    await api.generate({ ...stored, copy: true, newName: 'site-copy' });
    expect(sent()).toEqual({
      source: 'Topology/site',
      copy: true,
      name: 'site-copy',
    });

    await api.generate({
      ...stored,
      includes: 'combine',
      newName: 'site-combined',
    });
    expect(sent()).toEqual({
      source: 'Topology/site',
      includes: 'combine',
      name: 'site-combined',
    });

    // A config file takes the same choices, and names no stored source.
    await api.generate({
      content: 'kind: Topology',
      includes: 'combine',
      newName: 'file-combined',
    });
    expect(sent()).toEqual({
      content: 'kind: Topology',
      includes: 'combine',
      name: 'file-combined',
    });
  });

  test('convertLegacy posts the file text and the name to builder/legacy', async () => {
    const content = '<mxGraphModel><root/></mxGraphModel>';
    const http = fakeHttp({
      'post builder/legacy': {
        data: {
          document: { id: 'x' },
          warnings: ['The diagram has no nodes.'],
        },
        headers: {},
      },
    });

    // A diagram alone comes back without a source.
    await expect(
      createBuilderApi(http).convertLegacy({ content, name: 'plant' }),
    ).resolves.toEqual({
      document: { id: 'x' },
      warnings: ['The diagram has no nodes.'],
      source: null,
    });
    expect(http.calls).toHaveLength(1);
    expect(http.calls[0].method).toBe('post');
    expect(http.calls[0].url).toBe('builder/legacy');
    expect(http.calls[0].body).toEqual({ content, name: 'plant' });
  });

  test('convertLegacy leaves out an empty name and reads the source of a Topology config', async () => {
    const source = {
      kind: 'Topology',
      name: 'plant',
      fullName: 'Topology/plant',
      stored: false,
      builder: 'builder-xml',
    };
    const http = fakeHttp({
      'post builder/legacy': {
        data: { document: { id: 'x' }, warnings: [], source },
        headers: {},
      },
    });
    const content = 'kind: Topology\n';

    await expect(
      createBuilderApi(http).convertLegacy({ content }),
    ).resolves.toEqual({ document: { id: 'x' }, warnings: [], source });
    // The request is strict: it carries the two fields the route reads.
    expect(http.calls[0].body).toEqual({ content });

    await createBuilderApi(http).convertLegacy({ content, name: '' });
    expect(http.calls[1].body).toEqual({ content });
  });

  test('exportTopology sends the document and reads the YAML and what blocks publishing', async () => {
    const { doc } = sampleDocument();
    const yaml = 'apiVersion: phenix.sandia.gov/v1\nkind: Topology\n';
    const warning = {
      code: 'interface.name.unmatched',
      severity: 'warning',
      message: 'dropped a connection',
      path: 'nodes[1].device.interfaces[0].name',
      nodeId: 'n1',
    };
    const blocker = {
      code: 'interface.vlan.missing',
      severity: 'error',
      message: 'interface "eth0" of device "alpha" has no VLAN',
    };
    const http = fakeHttp({
      'post builder/export/topology': {
        data: {
          name: 'Sample',
          yaml,
          warnings: [warning],
          publishBlockers: [blocker],
        },
        headers: {},
      },
    });
    const api = createBuilderApi(http);

    await expect(api.exportTopology(doc, 'Sample')).resolves.toEqual({
      name: 'Sample',
      yaml,
      warnings: ['dropped a connection'],
      publishBlockers: ['interface "eth0" of device "alpha" has no VLAN'],
      warningIssues: [warning],
      publishBlockerIssues: [blocker],
    });
    expect(http.calls[0].body).toEqual({ document: doc, name: 'Sample' });

    // Without a name, the server names it.
    await api.exportTopology(doc, '');
    expect(http.calls[1].body).toEqual({ document: doc });

    const odd = createBuilderApi(
      fakeHttp({
        'post builder/export/topology': { data: {}, headers: {} },
      }),
    );

    await expect(odd.exportTopology(doc)).rejects.toThrow(
      'The server sent an unexpected topology.',
    );
  });

  test('sources always report every catalog', async () => {
    const http = fakeHttp({
      'get builder/sources': { data: { topologies: ['a'] }, headers: {} },
    });

    await expect(createBuilderApi(http).getSources()).resolves.toEqual({
      images: [],
      topologies: ['a'],
      scenarios: [],
      experiments: [],
    });
  });

  test('disk images are listed by file name, from GET disks', async () => {
    const http = fakeHttp({
      'get disks': {
        data: {
          disks: [
            { kind: 'VM', name: 'ubuntu.qc2', fullPath: '/p/ubuntu.qc2' },
            { kind: 'Container', name: 'box_rootfs.tgz' },
            { kind: 'ISO', name: 'ubuntu.qc2' },
            { kind: 'Unknown', name: '' },
          ],
        },
        headers: {},
      },
    });

    await expect(createBuilderApi(http).listDisks()).resolves.toEqual([
      'ubuntu.qc2',
      'box_rootfs.tgz',
    ]);
    expect(http.calls).toEqual([
      expect.objectContaining({ method: 'get', url: DISKS_PATH }),
    ]);
    expect(DISKS_PATH).toBe('disks');
  });

  test('a stored scenario is read from its config, as JSON', async () => {
    const spec = { apps: [{ name: 'ntp' }] };
    const http = fakeHttp({
      'get configs/Scenario/ntp%20scn': { data: { spec }, headers: {} },
      'get configs/Scenario/other': { data: 'nope', headers: {} },
    });

    await expect(createBuilderApi(http).getScenario('ntp scn')).resolves.toBe(
      spec,
    );
    expect(http.calls[0].config).toEqual({
      headers: { Accept: 'application/json' },
    });
    expect(configPath('Scenario', 'a/b')).toBe('configs/Scenario/a%2Fb');
    await expect(createBuilderApi(http).getScenario('other')).rejects.toThrow(
      /unexpected scenario/,
    );
  });

  test('a stored config is read whole, its annotations with it', async () => {
    const config = {
      apiVersion: 'phenix.sandia.gov/v2',
      kind: 'Scenario',
      metadata: { name: 'ntp scn', annotations: { topology: 'plant' } },
      spec: { apps: [] },
    };
    const http = fakeHttp({
      'get configs/Scenario/ntp%20scn': { data: config, headers: {} },
      'get configs/Scenario/other': { data: { spec: {} }, headers: {} },
    });
    const api = createBuilderApi(http);

    await expect(api.getConfig('Scenario', 'ntp scn')).resolves.toBe(config);
    expect(http.calls[0].config).toEqual({
      headers: { Accept: 'application/json' },
    });
    await expect(api.getConfig('Scenario', 'other')).rejects.toThrow(
      'The server sent an unexpected Scenario config.',
    );
  });

  // As the Configs page stores a config: JSON text, typed as JSON.
  test('a config is created with POST configs and replaced with PUT', async () => {
    const config = {
      apiVersion: 'phenix.sandia.gov/v2',
      kind: 'Scenario',
      metadata: { name: 'ntp scn' },
      spec: { apps: [] },
    };
    const http = fakeHttp({
      'post configs': { data: {}, headers: {} },
      'put configs/Scenario/ntp%20scn': { data: {}, headers: {} },
    });
    const api = createBuilderApi(http);

    await api.createConfig(config);
    await api.updateConfig(config);

    expect(http.calls).toEqual([
      expect.objectContaining({
        method: 'post',
        url: 'configs',
        body: JSON.stringify(config),
        config: { headers: { 'Content-Type': 'application/json' } },
      }),
      expect.objectContaining({
        method: 'put',
        url: 'configs/Scenario/ntp%20scn',
        body: JSON.stringify(config),
        config: { headers: { 'Content-Type': 'application/json' } },
      }),
    ]);
  });

  test('a disk listing of another shape is refused', async () => {
    const http = fakeHttp({ 'get disks': { data: 'forbidden', headers: {} } });

    await expect(createBuilderApi(http).listDisks()).rejects.toThrow(
      /unexpected disk listing/,
    );
  });
});

describe('the experiment a diagram was published with', () => {
  test('is read from GET experiments/NAME, for whether it is running', async () => {
    const http = fakeHttp({
      'get experiments/lab-exp': {
        data: { name: 'lab-exp', running: true, vms: [] },
        headers: {},
      },
      'get experiments/a%2Fb%20c': { data: { name: 'a/b c' }, headers: {} },
      'get experiments/gone': httpError(404),
    });
    const api = createBuilderApi(http);

    await expect(api.experimentState('lab-exp')).resolves.toEqual({
      running: true,
    });
    // A stopped experiment's answer may leave the field out.
    await expect(api.experimentState('a/b c')).resolves.toEqual({
      running: false,
    });
    expect(http.calls.map((call) => `${call.method} ${call.url}`)).toEqual([
      'get experiments/lab-exp',
      'get experiments/a%2Fb%20c',
    ]);
    expect(experimentPath('a/b c')).toBe('experiments/a%2Fb%20c');
    // One that is gone is a failure: nothing is opened.
    await expect(api.experimentState('gone')).rejects.toThrow('status 404');
  });

  test('says why it could not be opened', () => {
    expect(experimentError('lab-exp', httpError(404))).toBe(
      'Could not open experiment lab-exp. Someone may have deleted or renamed it.',
    );
    expect(experimentError('lab-exp', httpError(403))).toBe(
      'Could not open experiment lab-exp. Your role does not allow it.',
    );
    expect(experimentError('lab-exp', httpError(401))).toBe(
      'Could not open experiment lab-exp. Your session has ended. Log in again.',
    );
    expect(experimentError('lab-exp', new Error('Network Error'))).toBe(
      'Could not open experiment lab-exp. Could not reach the server. Check the connection and try again.',
    );
    // Whatever else the server answers, its own words are not repeated.
    for (const status of [400, 409, 500]) {
      expect(experimentError('lab-exp', httpError(status))).toBe(
        'Could not open experiment lab-exp. Someone may have deleted or renamed it.',
      );
    }
  });
});
