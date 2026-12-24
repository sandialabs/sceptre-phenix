import { describe, expect, test } from 'vitest';

import { splitArgs } from '@/builder/minimegaArgs.js';

// The cases of TestSplitArgs in util/mm/args_test.go, which compares the Go
// code with minimega, and the white space that \s and unicode.IsSpace differ on.
describe('splitArgs', () => {
  test.each([
    ['', []],
    [' -vga  std\t-nographic ', ['-vga', 'std', '-nographic']],
    ['-name "guest -vga std"', ['-name', 'guest -vga std']],
    ["'-vga' std", ['-vga', 'std']],
    ['-v"g"a', ['-vga']],
    ['a "" b', ['a', '', 'b']],
    ['"it\'s"', ["it's"]],
    ['-nographic # -vga std', ['-nographic']],
    ['"#1"', ['#1']],
    ['\\"c\\" \\#d \\\\ "\\t"', ['"c"', '#d', '\\', '\t']],
    ["\\r\\n\\'", ["\r\n'"]],
    ['a\u00a0b', ['a', 'b']],
    ['a\u0085b', ['a', 'b']],
    ['a\ufeffb', ['a\ufeffb']],
    ['a\\ b', null],
    ['-vga "std', null],
    ['-vga std\\', null],
    ['-vga \\std', null],
  ])('of %j', (text, want) => {
    expect(splitArgs(text)).toEqual(want);
  });
});
