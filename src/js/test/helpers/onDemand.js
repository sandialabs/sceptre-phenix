// The code of a component that loads when the user opens it: waits for it, and
// has it wait or fail. Load the page itself after vi.resetModules(), or the
// code can be there from an earlier test.
import { flushPromises } from '@vue/test-utils';
import { vi } from 'vitest';

// Waits for each import() under way, and for what follows it.
export async function importsDone() {
  await vi.dynamicImportSettled();
  await flushPromises();
}

// Has the module at `path` wait; the function returned lets it load.
export function holdModule(path) {
  const { promise, resolve } = Promise.withResolvers();
  vi.doMock(path, async (original) => {
    await promise;
    return original();
  });
  return resolve;
}

// Has the module at `path` fail to load until vi.doUnmock(path), as when the
// server was updated: Vite reports the error before the import() rejects.
export function failModule(path) {
  vi.doMock(path, async () => {
    const { handlePreloadError } = await import('@/utils/staleChunk.js');
    const err = new TypeError(
      `Failed to fetch dynamically imported module: ${path}`,
    );
    handlePreloadError(err);
    throw err;
  });
}
