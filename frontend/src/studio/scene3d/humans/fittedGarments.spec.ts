// @vitest-environment node
import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { primarySkinnedMesh, resolveHumanRig } from './humanRig';
import { loadStandardHuman } from './standardHumans';
import { applySinglePreset } from './humanPose';
import { humanAttachmentIds, wearHumanAttachment } from './humanAttachments';
import { fittedGarmentLayers, fittedGarmentSpecs, type FittedGarmentId } from './fittedGarments';

const loadFromDisk = async (url: string) => {
  const file = readFileSync(fileURLToPath(url));
  return new GLTFLoader().parseAsync(file.buffer.slice(file.byteOffset, file.byteOffset + file.byteLength) as ArrayBuffer, '');
};
const part = (root: THREE.Object3D, id: string) => root.getObjectByName(`humanAttachment:${id}`) as THREE.SkinnedMesh;

/** 当前姿势下蒙皮后的世界坐标网格。 */
function posed(mesh: THREE.SkinnedMesh) {
  let top: THREE.Object3D = mesh; while (top.parent) top = top.parent;
  top.updateMatrixWorld(true); mesh.skeleton.update();
  const source = mesh.geometry.getAttribute('position');
  const out = new Float32Array(source.count * 3), v = new THREE.Vector3();
  for (let i = 0; i < source.count; i++) mesh.applyBoneTransform(i, v.fromBufferAttribute(source, i)).applyMatrix4(mesh.matrixWorld).toArray(out, i * 3);
  const geometry = new THREE.BufferGeometry();
  geometry.setAttribute('position', new THREE.BufferAttribute(out, 3));
  if (mesh.geometry.getIndex()) geometry.setIndex(mesh.geometry.getIndex()!.clone());
  geometry.computeVertexNormals();
  return geometry;
}

/**
 * 穿模检查（同 blender-clothing 的 poke check）：从身体顶点沿法线两头打射线，先在皮肤里侧碰到衣服 = 穿出来。
 * 往里打的射线若先穿出身体另一侧（四肢、躯干），后面碰到的是对侧的衣服，不算（Blender 版没排除这种误报）。
 * only 给定时只查这些顶点（站姿下被这件衣服盖住的），坐下后手搭在大腿上、上臂贴着身体这类
 * “别处的身体碰到衣服”不算衣服穿模。near：衣服离皮肤不超过这个距离才算“盖住”（垂着的胳膊离躯干的护甲
 * 只有几厘米，不能因此算作被护甲盖住）。
 */
function poke(body: THREE.BufferGeometry, garment: THREE.BufferGeometry, only?: Set<number>, near = Infinity, reach = 0.1) {
  const target = new THREE.Mesh(garment, new THREE.MeshBasicMaterial({ side: THREE.DoubleSide }));
  const self = new THREE.Mesh(body, new THREE.MeshBasicMaterial({ side: THREE.DoubleSide }));
  const ray = new THREE.Raycaster(); ray.far = reach;
  const position = body.getAttribute('position'), normal = body.getAttribute('normal');
  const p = new THREE.Vector3(), n = new THREE.Vector3();
  const covered = new Set<number>(), depths: number[] = [];
  for (let i = 0; i < position.count; i += 5) {
    if (only && !only.has(i)) continue;
    p.fromBufferAttribute(position, i); n.fromBufferAttribute(normal, i).normalize();
    ray.set(p, n); const out = ray.intersectObject(target)[0]?.distance;
    ray.set(p, n.clone().negate()); const inner = ray.intersectObject(target)[0]?.distance;
    if (out === undefined && inner === undefined) continue;
    if (!only && (out === undefined || out > near)) continue;
    covered.add(i);
    if (inner === undefined || (out !== undefined && inner >= out)) continue;
    const exit = ray.intersectObject(self).find(hit => hit.distance > 0.002)?.distance;
    if (exit === undefined || inner < exit) depths.push(inner);
  }
  return { covered, poked: depths.length, deepest: Math.max(0, ...depths) };
}

/** 不配对的有向边数：0 = 闭合壳。 */
function openEdges(geometry: THREE.BufferGeometry) {
  const index = geometry.getIndex()!.array, edges = new Map<string, number>();
  for (let t = 0; t < index.length; t += 3) for (let k = 0; k < 3; k++) {
    const key = `${index[t + k]}:${index[t + (k + 1) % 3]}`; edges.set(key, (edges.get(key) ?? 0) + 1);
  }
  let bad = 0;
  for (const [key, count] of edges) { const [a, b] = key.split(':'); if (count !== 1 || edges.get(`${b}:${a}`) !== 1) bad++; }
  return bad;
}

/** 衣服世界包围盒的上下沿（角色站姿，单位米）。 */
const span = (geometry: THREE.BufferGeometry) => { geometry.computeBoundingBox(); return geometry.boundingBox!; };

const ids: FittedGarmentId[] = ['shirt', 'vest', 'armor', 'pants', 'shorts'];

describe('贴身衣物', () => {
  it.each(ids)('%s：闭合壳、与身体共用骨架；站姿不穿模，坐下后关节处只有浅层穿插', async id => {
    const human = await loadStandardHuman('male', loadFromDisk);
    expect(wearHumanAttachment(human, id)).toBe(true);
    const garment = part(human, id), body = primarySkinnedMesh(human)!;
    expect(garment.skeleton).toBe(body.skeleton);
    expect(openEdges(garment.geometry)).toBe(0);
    const spec = fittedGarmentSpecs[id];
    const stand = poke(posed(body), posed(garment), undefined, spec.offset + spec.thickness + 0.01);
    expect(stand.covered.size).toBeGreaterThan(100);
    expect(stand.poked / stand.covered.size).toBeLessThan(0.03);
    applySinglePreset(resolveHumanRig(human)!, 'sit');
    const sit = poke(posed(body), posed(garment), stand.covered);
    // 线性蒙皮在胯、肩的折角处会让皮肤和衣服一起挤进去，允许少量 2.5 cm 内的浅层穿插；
    // 护甲在最外层、离皮肤最远，坐下时折角挤得更深，按用户决定放宽到 3 cm（硬甲局部穿插可接受）。
    expect(sit.poked / sit.covered.size).toBeLessThan(0.1);
    expect(sit.deepest).toBeLessThan(id === 'armor' ? 0.03 : 0.025);
  }, 30_000); // 穿模检查是不带加速结构的逐顶点射线，全量并行跑时会超过默认 5 秒

  it('层与层之间留空隙：外层内表面在里层外表面之外（重叠处不共面闪烁）', () => {
    expect(fittedGarmentLayers.flat().sort()).toEqual([...ids].sort());
    for (let k = 1; k < fittedGarmentLayers.length; k++) {
      const innerTop = Math.max(...fittedGarmentLayers[k - 1]!.map(id => fittedGarmentSpecs[id].offset + fittedGarmentSpecs[id].thickness));
      for (const id of fittedGarmentLayers[k]!) expect(fittedGarmentSpecs[id].offset).toBeGreaterThan(innerTop + 0.001);
    }
  });

  it('各件衣物盖住对应部位：上衣到手腕、短裤止于膝上、长裤到脚踝', async () => {
    const human = await loadStandardHuman('male', loadFromDisk);
    const rig = resolveHumanRig(human)!;
    const y = (name: string) => rig.bones.get(name as never)!.getWorldPosition(new THREE.Vector3()).y;
    for (const id of ids) wearHumanAttachment(human, id);
    expect(humanAttachmentIds(human)).not.toContain('pants'); // 短裤与长裤互换
    const shorts = span(posed(part(human, 'shorts')));
    expect(shorts.max.y).toBeGreaterThan(y('hips')); expect(shorts.min.y).toBeGreaterThan(y('leftShin'));
    wearHumanAttachment(human, 'pants');
    expect(humanAttachmentIds(human)).not.toContain('shorts');
    const pants = span(posed(part(human, 'pants'))), shirt = span(posed(part(human, 'shirt'))), vest = span(posed(part(human, 'vest')));
    expect(pants.min.y).toBeLessThan(y('leftShin') - 0.25);
    expect(pants.min.y).toBeGreaterThan(0.03); // 不包脚
    // 上衣袖子到手腕，背心没有袖子：左右跨度相差一大截。
    expect(shirt.max.x - shirt.min.x).toBeGreaterThan(vest.max.x - vest.min.x + 0.3);
    expect(shirt.max.y).toBeLessThan(y('head'));
  });
});
