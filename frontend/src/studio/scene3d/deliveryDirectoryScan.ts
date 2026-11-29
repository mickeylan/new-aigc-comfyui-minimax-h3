import { REQUIRED_DELIVERY_ENTRIES, verifyDeliveryZip } from './deliveryZipVerify';
import { createStoreZip, readStoreZip } from './zip';

/** Picks a download folder and verifies the delivery ZIP inside it (G follow-up).
 * The browser only exposes a directory after an explicit user gesture, so nothing here reads
 * the disk on its own: the caller hands in a picker (a fake in tests). Members are still
 * verified by content, never by file name. */
export type DeliveryDirectoryScan = { directory: string; files: string[]; missing: string[];
  verified: Awaited<ReturnType<typeof verifyDeliveryZip>> | null; failures: string[] };
type DirectoryEntry = { kind: 'file' | 'directory'; name: string; getFile: () => Promise<File> };
type DirectoryHandle = { name?: string; values: () => AsyncIterable<DirectoryEntry> };
const MAX_FILES = 64, MAX_BYTES = 256 << 20;

export const deliveryDirectorySupported = () => typeof (globalThis as { showDirectoryPicker?: unknown }).showDirectoryPicker === 'function';

/** Reads an unpacked delivery directory, not a total ZIP disguised as a child ZIP.
 * Both child archives must independently pass STORE/CRC validation. */
export async function scanDeliveryDirectory(picker: () => Promise<DirectoryHandle>): Promise<DeliveryDirectoryScan> {
  const handle = await picker();
  const files: { name: string; bytes: Uint8Array }[] = [];
  let total = 0, visited = 0;
  for await (const entry of handle.values()) {
    if (++visited > MAX_FILES) throw Error(`目录超过 ${MAX_FILES} 项上限，拒绝继续读取`);
    if (entry.kind !== 'file') continue;
    if (!REQUIRED_DELIVERY_ENTRIES.includes(entry.name as typeof REQUIRED_DELIVERY_ENTRIES[number])) continue;
    const file = await entry.getFile();
    total += file.size;
    if (total > MAX_BYTES) throw Error(`交付文件超过 ${MAX_BYTES >> 20}MB 上限，拒绝读取`);
    files.push({ name: entry.name, bytes: new Uint8Array(await file.arrayBuffer()) });
  }
  const names = files.map(file => file.name);
  const missing = REQUIRED_DELIVERY_ENTRIES.filter(name => !names.includes(name));
  const failures: string[] = [];
  let verified: DeliveryDirectoryScan['verified'] = null;
  if (missing.length) failures.push(`目录缺少 ${missing.join('、')}`);
  const delivery = files.find(file => file.name === 'delivery.json');
  if (delivery) {
    try {
      const parsed = JSON.parse(new TextDecoder().decode(delivery.bytes));
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) failures.push('delivery.json 不是对象');
    } catch { failures.push('delivery.json 不是有效JSON'); }
  }
  if (!missing.length && !failures.length) {
    try {
      for (const file of files.filter(file => file.name.endsWith('.zip'))) {
        try { readStoreZip(file.bytes); }
        catch (cause) { throw Error(`${file.name} ZIP校验失败：${cause instanceof Error ? cause.message : String(cause)}`); }
      }
      // Compose only in memory to reuse the total-package manifest/media validator.
      verified = await verifyDeliveryZip(createStoreZip(files.map(file => ({ name: file.name, data: file.bytes }))));
    } catch (cause) { failures.push(cause instanceof Error ? cause.message : String(cause)); }
  }
  return { directory: handle.name ?? '', files: names, missing, verified, failures };
}