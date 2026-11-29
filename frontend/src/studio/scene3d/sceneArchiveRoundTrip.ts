/** Whole-archive round trip through the product's own scene-archive API (E follow-up).
 * Save the exact JSON the stage exports, read it straight back, and compare a canonical form.
 * This checks canonical JSON content, not byte equality, rendering or visual approval. */
export type SceneArchiveRoundTrip = { id: number; equal: boolean; differences: string[]; bytes: number; version: number | null };

const MAX_ARCHIVE_BYTES = 32 << 20;

/** Stable JSON: sorted object keys so a server that re-serialises cannot fake a difference. */
export function canonicalJson(value: unknown): string {
  if (value === null || typeof value !== 'object') return JSON.stringify(value) ?? 'null';
  if (Array.isArray(value)) return `[${value.map(canonicalJson).join(',')}]`;
  const record = value as Record<string, unknown>;
  return `{${Object.keys(record).sort().map(key => `${JSON.stringify(key)}:${canonicalJson(record[key])}`).join(',')}}`;
}

function firstDifference(left: string, right: string): string {
  const limit = Math.min(left.length, right.length);
  for (let index = 0; index < limit; index++) if (left[index] !== right[index]) return `第${index}个字符起不同：保存为「${left.slice(index, index + 40)}」，读回为「${right.slice(index, index + 40)}」`;
  return left.length === right.length ? '' : `长度不同：保存${left.length}字符，读回${right.length}字符`;
}

/** Stage may supply its existing multipart/source-association contract; default is raw JSON. */
export async function roundTripSceneArchive(archive: unknown, options: { fetchImpl?: typeof fetch; name?: string; isCurrent?: () => boolean;
  uploadBody?: (json: string) => FormData; verifyCreated?: (created: Record<string, unknown>) => void } = {}): Promise<SceneArchiveRoundTrip> {
  if (!archive || typeof archive !== 'object' || Array.isArray(archive)) throw Error('场景存档必须是对象');
  const body = JSON.stringify(archive);
  const bytes = new TextEncoder().encode(body).length;
  if (bytes === 0) throw Error('场景存档为空，拒绝提交');
  if (bytes > MAX_ARCHIVE_BYTES) throw Error(`场景存档超出 ${MAX_ARCHIVE_BYTES >> 20}MB 上限`);
  if (options.isCurrent && !options.isCurrent()) throw Error('场景已变化，请重新导出后再往返校验');
  const left = canonicalJson(JSON.parse(body)); // Freeze exactly what was sent, not the mutable caller object.
  const call = options.fetchImpl ?? fetch;
  const upload = options.uploadBody?.(body);
  const saved = await call('/api/scene-archives', { method: 'POST', ...(upload ? { body: upload } : { headers: { 'Content-Type': 'application/json' }, body }) });
  const created = await saved.json().catch(() => null);
  if (!saved.ok) throw Error(created?.error || `保存场景存档失败 HTTP ${saved.status}`);
  const id = Number(created?.id);
  if (!Number.isSafeInteger(id) || id <= 0) throw Error('保存场景存档后没有拿到有效 id，无法回读校验');
  options.verifyCreated?.(created);
  if (options.isCurrent && !options.isCurrent()) throw Error(`存档 #${id} 已保存，但保存期间场景已变化，读回内容不再对应当前场景；不要重复提交`);
  const loaded = await call(`/api/scene-archives/${id}`);
  if (!loaded.ok) {
    const failure = await loaded.json().catch(() => null);
    throw Error(failure?.error || `读回场景存档失败 HTTP ${loaded.status}`);
  }
  const raw = await loaded.text();
  if (options.isCurrent && !options.isCurrent()) throw Error('读回期间场景已变化，往返结果作废');
  let parsed: unknown;
  try { parsed = JSON.parse(raw); } catch { throw Error('读回内容不是JSON，往返校验失败'); }
  const right = canonicalJson(parsed);
  const difference = firstDifference(left, right);
  const record = parsed as { version?: unknown; model?: { data?: unknown } };
  return { id, equal: left === right, differences: difference ? [difference] : [], bytes,
    version: typeof record?.version === 'number' ? record.version : null };
}