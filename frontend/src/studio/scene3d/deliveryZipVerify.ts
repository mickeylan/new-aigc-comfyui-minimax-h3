import { readStoreZip } from './zip';
export const REQUIRED_DELIVERY_ENTRIES = ['reference-pack.zip', 'video-delivery.zip', 'delivery.json'] as const;

/** One inner media result. `decoded:false` is never a pass: it means the runtime could not
 * decode it, so the file's playability stays unverified. Video frames and audio are not
 * examined here — this project has no audio path at all. */
export type DeliveryMediaReport = { name: string; kind: 'png' | 'webm'; bytes: number;
  decoded: boolean; width?: number; height?: number; detail?: string };

type Decoder = (blob: Blob) => Promise<{ width: number; height: number; close?(): void }>;
const MAX_MEDIA = 8, MAX_MEDIA_BYTES = 64 * 1024 * 1024;

function kindOf(name: string) { return name.toLowerCase().endsWith('.png') ? 'png' as const : name.toLowerCase().endsWith('.webm') ? 'webm' as const : null; }

async function decodeMedia(entries: { name: string; data: Uint8Array }[], decoder: Decoder | undefined): Promise<DeliveryMediaReport[]> {
  const media = entries.filter(entry => kindOf(entry.name)).slice(0, MAX_MEDIA);
  if (!media.length) return [];
  const reports: DeliveryMediaReport[] = [];
  for (const entry of media) {
    const kind = kindOf(entry.name)!;
    const report: DeliveryMediaReport = { name: entry.name, kind, bytes: entry.data.length, decoded: false };
    if (entry.data.length > MAX_MEDIA_BYTES) reports.push({ ...report, detail: '文件过大，未解码' });
    else if (!decoder) reports.push({ ...report, detail: '当前运行时不支持解码（createImageBitmap 不可用）' });
    else if (kind === 'webm') reports.push({ ...report, detail: '视频只核对字节长度，未解码帧；无音频通路' });
    else {
      try {
        const bitmap = await decoder(new Blob([entry.data], { type: 'image/png' }));
        bitmap.close?.();
        if (!Number.isFinite(bitmap.width) || !Number.isFinite(bitmap.height) || bitmap.width <= 0 || bitmap.height <= 0) throw Error('解码尺寸无效');
        reports.push({ ...report, decoded: true, width: bitmap.width, height: bitmap.height });
      } catch (cause) {
        reports.push({ ...report, detail: `解码失败：${cause instanceof Error ? cause.message : String(cause)}` });
      }
    }
  }
  return reports;
}

/** Verifies a delivery ZIP the user downloaded earlier (selected from disk) without
 * trusting its file name: STORE only, CRCs checked, required members present, and — when the
 * runtime can decode — inner PNG dimensions read. Manifest format is not trusted either. */
export async function verifyDeliveryZip(bytes: Uint8Array, options: { decoder?: Decoder | null } = {}) {
  const entries = readStoreZip(bytes);
  const names = entries.map(entry => entry.name);
  const missing = REQUIRED_DELIVERY_ENTRIES.filter(name => !names.includes(name));
  if (missing.length) throw Error(`交付ZIP缺少成员：${missing.join('、')}`);
  const manifest = entries.find(entry => entry.name === 'delivery.json')!;
  let parsed: unknown;
  try { parsed = JSON.parse(new TextDecoder().decode(manifest.data)); } catch { throw Error('delivery.json 不是有效JSON'); }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw Error('delivery.json 不是对象');
  const globalDecoder = (globalThis as { createImageBitmap?: Decoder }).createImageBitmap;
  const decoder = 'decoder' in options ? options.decoder ?? undefined : globalDecoder;
  // Inner media: the reference pack is itself a STORE zip; list one level so PNGs can be
  // decoded and counted. Anything unparsable is reported, never silently ignored.
  const sources: { name: string; data: Uint8Array }[] = entries.filter(entry => kindOf(entry.name)).map(entry => ({ name: entry.name, data: entry.data }));
  let nested = '';
  const packEntry = entries.find(entry => entry.name === 'reference-pack.zip');
  if (packEntry) {
    try {
      for (const inner of readStoreZip(packEntry.data)) sources.push({ name: `reference-pack.zip/${inner.name}`, data: inner.data });
    } catch (cause) { nested = `参考子包不是有效的STORE ZIP，未解码内层媒体：${cause instanceof Error ? cause.message : String(cause)}`; }
  }
  const media = await decodeMedia(sources, decoder);
  return { bytes: bytes.length, entries: names.length, names, manifest: parsed as Record<string, unknown>,
    media, mediaDecoded: media.filter(item => item.decoded).length, audio: 'none' as const, ...(nested ? { nested } : {}) };
}