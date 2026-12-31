// Follow on the WebShark page: the packet list in WebShark's frame, against a
// stand-in for the frame's document (the selector itself is checked in a
// browser with a real WebShark build).
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { followPacketList } from '@/utils/webSharkFollow.js';
import { packetListFrame } from './helpers/webSharkFrame.js';

let followers = [];

// follows the list in frame, recording what it tells
function follow(frame, { enabled = true, wait } = {}) {
  const told = [];
  const follower = followPacketList(frame, {
    enabled,
    wait,
    onChange: (s) => told.push({ ...s }),
  });
  followers.push(follower);
  return { follower, told, last: () => told[told.length - 1] };
}

beforeEach(() => {
  followers = [];
});

afterEach(() => {
  followers.forEach((f) => f.stop());
  vi.useRealTimers();
});

describe('following', () => {
  it('scrolls the list to its bottom when it shows, and after each change', async () => {
    const frame = packetListFrame({ rows: 50 });
    const { last } = follow(frame);
    expect(last()).toEqual({ found: true, paused: false });
    expect(frame.list.scrollTop).toBe(frame.list.maxTop());

    frame.addRows(10);
    await Promise.resolve();
    expect(frame.list.scrollTop).toBe(frame.list.maxTop());
  });

  it('finds a list WebShark draws after the frame loaded', async () => {
    const frame = packetListFrame({ rows: 50, drawn: false });
    const { told } = follow(frame);
    expect(told).toEqual([]);

    frame.draw();
    await Promise.resolve();
    expect(told).toEqual([{ found: true, paused: false }]);
    expect(frame.list.scrollTop).toBe(frame.list.maxTop());
  });

  it('stops when the user scrolls up, and keeps the list there', async () => {
    const frame = packetListFrame({ rows: 50 });
    const { last } = follow(frame);
    frame.list.userScroll(100);
    expect(last()).toEqual({ found: true, paused: true });

    frame.addRows(10);
    await Promise.resolve();
    expect(frame.list.scrollTop).toBe(100);
  });

  it('keeps the list where it is when WebShark scrolls a list near its bottom down', async () => {
    const frame = packetListFrame({ rows: 50 });
    follow(frame);
    frame.list.userScroll(frame.list.maxTop() - 20);

    // WebShark's own follow: rows, then to the bottom, in one task
    frame.addRows(10);
    frame.list.scrollTop = frame.list.scrollHeight;
    await Promise.resolve();
    expect(frame.list.scrollTop).toBe(frame.list.maxTop() - 20 - 300);
  });

  it('stops when the user clicks a packet, not a column heading', async () => {
    const frame = packetListFrame({ rows: 50 });
    const { last } = follow(frame);
    frame.heading.click();
    expect(last().paused).toBe(false);

    frame.row(3).click();
    expect(last().paused).toBe(true);
    const top = frame.list.scrollTop;
    frame.addRows(10);
    await Promise.resolve();
    expect(frame.list.scrollTop).toBe(top);
  });

  it('follows again when the user scrolls back to the bottom', async () => {
    const frame = packetListFrame({ rows: 50 });
    const { last } = follow(frame);
    frame.list.userScroll(100);
    frame.list.userScroll(frame.list.maxTop());
    expect(last()).toEqual({ found: true, paused: false });

    frame.addRows(10);
    await Promise.resolve();
    expect(frame.list.scrollTop).toBe(frame.list.maxTop());
  });

  it('follows again, from the bottom, on resume', () => {
    const frame = packetListFrame({ rows: 50 });
    const { follower, last } = follow(frame);
    frame.list.userScroll(100);
    follower.resume();
    expect(last()).toEqual({ found: true, paused: false });
    expect(frame.list.scrollTop).toBe(frame.list.maxTop());
  });

  it('leaves the list alone when turned off, and goes down when turned on', async () => {
    const frame = packetListFrame({ rows: 50 });
    const { follower } = follow(frame, { enabled: false });
    expect(frame.list.scrollTop).toBe(0);
    frame.addRows(10);
    await Promise.resolve();
    expect(frame.list.scrollTop).toBe(0);

    follower.setEnabled(true);
    expect(frame.list.scrollTop).toBe(frame.list.maxTop());
  });

  it('lets go of the frame when stopped', async () => {
    const frame = packetListFrame({ rows: 50 });
    const { follower, told } = follow(frame);
    follower.stop();
    frame.list.userScroll(0);
    frame.addRows(10);
    await Promise.resolve();
    expect(frame.list.scrollTop).toBe(0);
    expect(told).toHaveLength(1);
  });
});

describe('without a packet list', () => {
  it('says so once WebShark had time to draw it, and still finds it later', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const frame = packetListFrame({ rows: 5, drawn: false });
    const { told } = follow(frame, { wait: 1000 });
    vi.advanceTimersByTime(999);
    expect(told).toEqual([]);
    vi.advanceTimersByTime(1);
    expect(told).toEqual([{ found: false, paused: false }]);

    frame.draw();
    await Promise.resolve();
    expect(told.at(-1)).toEqual({ found: true, paused: false });
  });

  it('says nothing more once stopped before WebShark drew it', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const frame = packetListFrame({ rows: 5, drawn: false });
    const { follower, told } = follow(frame, { wait: 1000 });
    follower.stop();
    vi.advanceTimersByTime(1000);
    expect(told).toEqual([]);
  });

  it('says so for a WebShark that draws it under another name', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const frame = packetListFrame({ rows: 5, listClass: 'packet-scroll' });
    const { told } = follow(frame, { wait: 1000 });
    frame.addRows(1);
    await Promise.resolve();
    vi.advanceTimersByTime(1000);
    expect(told).toEqual([{ found: false, paused: false }]);
  });

  it.each([
    [
      'a document it may not read',
      {
        get contentDocument() {
          throw new DOMException('Blocked', 'SecurityError');
        },
      },
    ],
    ['no document', { contentDocument: null }],
    ['a document with no body', { contentDocument: {} }],
  ])('says so at once, without an error, for %s', (_, frame) => {
    let follower;
    const { told } = { told: [] };
    expect(() => {
      follower = followPacketList(frame, {
        enabled: true,
        onChange: (s) => told.push(s),
      });
      follower.setEnabled(true);
      follower.resume();
      follower.stop();
    }).not.toThrow();
    expect(told[0]).toEqual({ found: false, paused: false });
  });
});
