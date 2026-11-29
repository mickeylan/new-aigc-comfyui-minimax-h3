import { expect, it } from 'vitest';
import { createStoreZip, readStoreZip } from './zip';
const zip = () => createStoreZip([{ name: 'delivery.json', data: new TextEncoder().encode('{"a":1}') }, { name: 'a.png', data: new Uint8Array([137, 80, 78, 71]) }]);
it('roundtrips our own STORE zip with verified CRCs and names', () => {
  const entries = readStoreZip(zip());
  expect(entries.map(e => e.name)).toEqual(['delivery.json', 'a.png']);
  expect(new TextDecoder().decode(entries[0].data)).toBe('{"a":1}');
  expect([...entries[1].data]).toEqual([137, 80, 78, 71]);
});
it('rejects a corrupted CRC instead of returning the bytes', () => {
  const bytes = zip(), target = new Uint8Array([137, 80, 78, 71]);
  const at = bytes.findIndex((_, i) => bytes.slice(i, i + 4).every((v, j) => v === target[j]));
  bytes[at + 1] ^= 0xff;
  expect(() => readStoreZip(bytes)).toThrow('校验失败：a.png');
});
it('rejects truncated data, missing EOCD and encrypted/compressed entries', () => {
  const bytes = zip();
  expect(() => readStoreZip(bytes.slice(0, bytes.length - 10))).toThrow('缺少中央目录结尾');
  expect(() => readStoreZip(new Uint8Array(10))).toThrow('过短');
  const compressed = zip(); const view = new DataView(compressed.buffer);
  const eocd = compressed.length - 22; view.setUint16(eocd + 10, 2, true); view.setUint16(eocd + 12, 0, true);
  const central = view.getUint32(eocd + 16, true); view.setUint16(central + 10, 8, true);
  expect(() => readStoreZip(compressed)).toThrow('STORE');
  const encrypted = zip(); const ev = new DataView(encrypted.buffer); const ce = ev.getUint32(encrypted.length - 6, true);
  ev.setUint16(ce + 8, 1, true);
  expect(() => readStoreZip(encrypted)).toThrow('加密');
});
it('bounds entry count and total size before trusting the directories', () => {
  const bytes = zip();
  expect(() => readStoreZip(bytes, { entries: 1, bytes: 1e9 })).toThrow('条目数');
  expect(() => readStoreZip(bytes, { entries: 4096, bytes: 10 })).toThrow('超过256MiB');
});