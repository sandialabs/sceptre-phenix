// The names that the files of an upload get in the recordings/ folder of an
// experiment, and why the server would refuse a file. The UI checks each file
// first: a browser can show a network error when the server refuses a large one.
import { sizeLimitText } from './recordings.js';

const EXTENSION = /\.(?:kb|fb)$/;
const MAX_NAME_LENGTH = 255;
const MIB = 1024 ** 2;

// The last number after the time in a name that phēnix reads the VM from:
// one VM has at most 100 recordings of one second.
const MAX_SUFFIX = 99;

export const FILE_EXISTS =
  'A file with this name exists. An upload does not replace a file.';

export const tooLargeText = (maxSizeMiB) =>
  `The file is larger than the limit of ${sizeLimitText(maxSizeMiB)}.`;

// a Date as the UTC time in a recording's name: 20260929-161502
const timeStamp = (time) =>
  time.toISOString().slice(0, 19).replace(/[-:]/g, '').replace('T', '-');

/**
 * The name that each file gets on the server, in the order of `files`.
 *
 * Without a VM each name stays. With one, the name is that of a recording of
 * the VM started at `time`. Files that differ only in their extension get the
 * same new base name, so that the player pairs them.
 *
 * @param {{ name: string }[]} files .kb and .fb files
 * @param {string} vm the VM name, '' for none
 * @param {Date} time
 * @param {Set<string>} taken the names in recordings/
 * @returns {(string | null)[]} null for a file after the last free name
 */
export function uploadNames(files, vm, time, taken) {
  if (!vm) return files.map((file) => file.name);

  const start = `${vm}-${timeStamp(time)}`;
  let suffix = -1;
  const nextBase = () => {
    while (++suffix <= MAX_SUFFIX) {
      const base = suffix ? `${start}_${suffix}` : start;
      if (!taken.has(`${base}.fb`) && !taken.has(`${base}.kb`)) return base;
    }
    return null;
  };

  // the last group of files with each base name
  const groups = new Map();
  return files.map(({ name }) => {
    const dot = name.lastIndexOf('.');
    const [base, extension] = [name.slice(0, dot), name.slice(dot)];
    let group = groups.get(base);
    if (!group || group.extensions.has(extension)) {
      group = { newBase: nextBase(), extensions: new Set() };
      groups.set(base, group);
    }
    group.extensions.add(extension);
    return group.newBase === null ? null : group.newBase + extension;
  });
}

// why the server refuses a name, '' for a good one
export function nameProblem(name) {
  if (!EXTENSION.test(name)) return 'Only .kb and .fb files are recordings.';
  if (/[^A-Za-z0-9._-]/.test(name)) {
    return 'The name can have only letters, digits, and the characters . _ and -';
  }
  if (!/^[A-Za-z0-9]/.test(name)) {
    return 'The name must start with a letter or a digit.';
  }
  if (name.startsWith('mm_vnc_')) {
    return 'A name that starts with mm_vnc_ is reserved.';
  }
  if (name.length > MAX_NAME_LENGTH) {
    return `The name is longer than ${MAX_NAME_LENGTH} characters.`;
  }
  return '';
}

// why a file cannot be a recording under any name, '' for a good one
function fileProblem({ name, size, gzip }, maxSizeMiB) {
  if (!EXTENSION.test(name)) return nameProblem(name);
  if (maxSizeMiB > 0 && size > maxSizeMiB * MIB) {
    return tooLargeText(maxSizeMiB);
  }
  if (name.endsWith('.fb') && gzip === false) {
    return 'The file is not a screen recording.';
  }
  return '';
}

/**
 * What becomes of each file of an upload.
 *
 * @param {{ name: string, size: number, gzip: boolean | null }[]} entries
 *   gzip: whether the file starts as a gzip file does
 * @param {object} options
 * @param {string} options.vm
 * @param {Date} options.time
 * @param {Set<string>} options.taken
 * @param {number | null} options.maxSizeMiB 0 for no limit, null for not known
 * @returns {{ saveAs: string | null, problem: string }[]} `problem` is ''
 *   for a file to send
 */
export function uploadPlan(entries, { vm, time, taken, maxSizeMiB }) {
  const problems = entries.map((entry) => fileProblem(entry, maxSizeMiB));
  const names = uploadNames(
    entries.filter((_, i) => !problems[i]),
    vm,
    time,
    taken,
  );
  const used = new Set(taken);

  return problems.map((refused) => {
    if (refused) return { saveAs: null, problem: refused };
    const saveAs = names.shift();
    if (saveAs === null) {
      return {
        saveAs,
        problem: `Upload at most ${MAX_SUFFIX + 1} recordings of one VM at a time.`,
      };
    }
    const problem =
      nameProblem(saveAs) || (used.has(saveAs) ? FILE_EXISTS : '');
    if (!problem) used.add(saveAs);
    return { saveAs, problem };
  });
}
