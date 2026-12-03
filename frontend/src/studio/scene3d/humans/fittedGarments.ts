// 贴身衣物：把身体表面的一块（按骨骼权重与高度划区）沿法线外推成衣片并加厚，蒙皮权重逐顶点照抄身体，
// 所以摆姿、IK、体型烘焙后都贴着身体走。做法参照 blender-skills 的 blender-clothing
//（区域外推 + 加厚 + 权重拷贝），但在浏览器里按当前身体现做，不另带素材；只表达轮廓。
// 改进两点：区域边界按连续标量场的等值线裁三角形（衣摆、袖口是平整的环，不随网格锯齿），
// 并丢掉零碎小块（Blender 版按权重阈值选面时，胸口会留下孤立的细条）。
import * as THREE from "three";
import type { CanonicalBone, HumanRig } from "./humanRig";

export type FittedGarmentId = "shirt" | "vest" | "pants" | "shorts" | "armor";

export interface GarmentBody {
  rig: HumanRig;
  mesh: THREE.SkinnedMesh;
  /** 绑定姿势身高（网格局部单位）。 */
  height: number;
  /** 关节在角色坐标（X=左、Y=上、Z=前，原点在髋）。 */
  joint(name: CanonicalBone): THREE.Vector3 | null;
  toFrame(p: THREE.Vector3): THREE.Vector3;
}

/** points 为主蒙皮网格局部坐标；skin 为 [骨骼在 skeleton.bones 里的下标, 权重]。 */
export interface FittedPart { points: THREE.Vector3[]; skin: Array<Array<[number, number]>>; index: number[] }

/** 每个身体顶点的取样：y 为角色坐标高度；arm/leg 为沿肢体的位置（0=肩/髋，1=肘/膝，2=腕/踝，再往外是手/脚）。 */
interface Sample { y: number; arm: number; leg: number; armness: number }
interface Guides { H: number; hips: number; waist: number; neck: number }
interface GarmentSpec {
  /** 离皮肤的距离与布料厚度（身高的比例）。 */
  offset: number;
  thickness: number;
  /** ≤0 的地方是衣服。 */
  field(s: Sample, g: Guides): number;
}

// 高度线只管躯干：手臂顶点（armness≈1）在这一项上被推到很远的负值，由袖长那一项决定去留。
const AWAY = 10;

// 层次从里到外：长裤/短裤 < 上衣 < 背心 < 护甲，上衣下摆盖住裤腰。
// 相邻两层之间留空隙：外层内表面必须在里层外表面之外，否则重叠处共面闪烁（Blender 质检报 z-fighting）。
export const fittedGarmentLayers: FittedGarmentId[][] = [["pants", "shorts"], ["shirt"], ["vest"], ["armor"]];
export const fittedGarmentSpecs: Record<FittedGarmentId, GarmentSpec> = {
  // 长袖上衣：领口到胯下，袖口到手腕。
  shirt: { offset: 0.012, thickness: 0.002, field: (s, g) => Math.max(g.hips - 0.07 * g.H - s.y - AWAY * s.armness, s.y - g.neck, s.arm - 1.88) },
  // 背心/坎肩：无袖，到胯。
  vest: { offset: 0.016, thickness: 0.003, field: (s, g) => Math.max(g.hips - 0.03 * g.H - s.y - AWAY * s.armness, s.y - g.neck, s.arm - 0.1) },
  // 护甲：胸腹到腰，带一点护肩，厚。
  armor: { offset: 0.021, thickness: 0.008, field: (s, g) => Math.max(g.waist - 0.01 * g.H - s.y - AWAY * s.armness, s.y - (g.neck - 0.03 * g.H), s.arm - 0.35) },
  // 长裤：腰到脚踝。
  pants: { offset: 0.004, thickness: 0.002, field: (s, g) => Math.max(s.y - g.waist, s.armness - 0.5, s.leg - 1.9) },
  // 短裤：腰到膝上（宽松一点，坐下时大腿根不顶穿）。
  shorts: { offset: 0.008, thickness: 0.002, field: (s, g) => Math.max(s.y - g.waist, s.armness - 0.5, s.leg - 0.82) },
};

interface BoneInfo { kind: "arm" | "leg" | "none"; base: number; from?: THREE.Vector3; to?: THREE.Vector3 }
const NONE: BoneInfo = { kind: "none", base: 0 };

/** 每根骨骼对“沿肢体位置”的贡献：非规范骨沿父链归到最近的规范骨。 */
function boneInfos(body: GarmentBody): BoneInfo[] {
  const { rig, mesh } = body;
  const canonicalAbove = (bone: THREE.Object3D) => {
    for (let p: THREE.Object3D | null = bone; p; p = p.parent) { const c = rig.canonicalOf.get(p as THREE.Bone); if (c) return c; }
    return null;
  };
  return mesh.skeleton.bones.map(bone => {
    const c = canonicalAbove(bone);
    const side = c?.startsWith("left") ? "left" : c?.startsWith("right") ? "right" : null;
    if (!c || !side) return NONE;
    const J = (part: string) => body.joint(`${side}${part}` as CanonicalBone) ?? undefined;
    const seg = (kind: "arm" | "leg", base: number, from?: THREE.Vector3, to?: THREE.Vector3): BoneInfo => from && to ? { kind, base, from, to } : { kind, base: base + 0.5 };
    switch (c.slice(side.length)) {
      case "Clavicle": return NONE;
      case "UpperArm": return seg("arm", 0, J("UpperArm"), J("ForeArm"));
      case "ForeArm": return seg("arm", 1, J("ForeArm"), J("Hand"));
      case "Thigh": return seg("leg", 0, J("Thigh"), J("Shin"));
      case "Shin": return seg("leg", 1, J("Shin"), J("Foot"));
      case "Foot": return seg("leg", 2, J("Foot"), J("Toe"));
      case "Toe": return { kind: "leg", base: 3 };
      default: return { kind: "arm", base: 2.2 }; // 手与手指
    }
  });
}

const along = (info: BoneInfo, p: THREE.Vector3) => {
  if (!info.from || !info.to) return info.base;
  const axis = info.to.clone().sub(info.from), length = axis.lengthSq();
  return info.base + (length > 0 ? THREE.MathUtils.clamp(p.clone().sub(info.from).dot(axis) / length, 0, 1) : 0);
};

type Skin = Array<[number, number]>;
function topFour(weights: Map<number, number>): Skin {
  const list = [...weights].filter(([, w]) => w > 1e-4).sort((a, b) => b[1] - a[1]).slice(0, 4);
  const total = list.reduce((sum, [, w]) => sum + w, 0) || 1;
  return list.map(([bone, w]) => [bone, w / total]);
}

export function buildFittedGarment(body: GarmentBody, id: FittedGarmentId): FittedPart {
  const spec = fittedGarmentSpecs[id];
  const { mesh, height: H } = body;
  const geometry = mesh.geometry;
  const position = geometry.getAttribute("position"), skinIndex = geometry.getAttribute("skinIndex"), skinWeight = geometry.getAttribute("skinWeight");
  if (!skinIndex || !skinWeight) throw new Error("人物网格没有蒙皮权重，不能穿贴身衣物");

  // 1. 按位置焊接（导出时法线/UV 拆开的重复顶点要共用一个，外推后才不开裂）。
  const q = 1e-5 * H, weld = new Map<string, number>(), welded: number[] = [], source: number[] = [];
  const v = new THREE.Vector3();
  for (let i = 0; i < position.count; i++) {
    v.fromBufferAttribute(position, i);
    const key = `${Math.round(v.x / q)},${Math.round(v.y / q)},${Math.round(v.z / q)}`;
    let w = weld.get(key);
    if (w === undefined) { w = source.length; weld.set(key, w); source.push(i); }
    welded.push(w);
  }
  const index = geometry.getIndex();
  const corners = index ? Array.from(index.array) : Array.from({ length: position.count }, (_, i) => i);
  const tris: number[] = corners.map(i => welded[i]!);
  const points = source.map(i => new THREE.Vector3().fromBufferAttribute(position, i));
  const normals = points.map(() => new THREE.Vector3());
  const e1 = new THREE.Vector3(), e2 = new THREE.Vector3(), n = new THREE.Vector3();
  for (let t = 0; t < tris.length; t += 3) {
    const a = points[tris[t]!]!, b = points[tris[t + 1]!]!, c = points[tris[t + 2]!]!;
    n.crossVectors(e1.subVectors(b, a), e2.subVectors(c, a)); // 面积加权
    for (let k = 0; k < 3; k++) normals[tris[t + k]!]!.add(n);
  }
  normals.forEach(nm => nm.lengthSq() > 0 ? nm.normalize() : nm.set(0, 1, 0));

  // 2. 每个顶点的标量场。
  const infos = boneInfos(body);
  const hips = body.joint("hips")!.y;
  const neckJoint = body.joint("neck"), headJoint = body.joint("head")!;
  const guides: Guides = { H, hips, waist: hips + 0.06 * H, neck: neckJoint ? neckJoint.y : headJoint.y - 0.05 * H };
  const skins: Skin[] = [];
  const field = source.map((i, w) => {
    const p = body.toFrame(points[w]!);
    let arm = 0, leg = 0, armness = 0, total = 0;
    const weights = new Map<number, number>();
    for (let k = 0; k < 4; k++) {
      const weight = skinWeight.getComponent(i, k), bone = skinIndex.getComponent(i, k);
      if (!(weight > 0)) continue;
      total += weight;
      weights.set(bone, (weights.get(bone) ?? 0) + weight);
      const info = infos[bone] ?? NONE;
      if (info.kind === "arm") { arm += weight * along(info, p); armness += weight; }
      else if (info.kind === "leg") leg += weight * along(info, p);
    }
    skins.push(topFour(weights));
    total ||= 1;
    return spec.field({ y: p.y, arm: arm / total, leg: leg / total, armness: armness / total }, guides);
  });

  // 3. 沿等值线裁三角形；边上的交点按边缓存，相邻三角形共用，衣摆不开缝。离端点太近的交点并到端点，免得生出细碎三角。
  const outPoint: THREE.Vector3[] = [], outNormal: THREE.Vector3[] = [], outSkin: Skin[] = [];
  const kept = new Map<number, number>(), cut = new Map<string, number>();
  const keep = (w: number) => {
    let o = kept.get(w);
    if (o === undefined) { o = outPoint.length; kept.set(w, o); outPoint.push(points[w]!); outNormal.push(normals[w]!); outSkin.push(skins[w]!); }
    return o;
  };
  const cross = (a: number, b: number) => {
    const key = a < b ? `${a}:${b}` : `${b}:${a}`;
    let o = cut.get(key);
    if (o !== undefined) return o;
    const t = field[a]! / (field[a]! - field[b]!);
    if (t < 0.05) o = keep(a);
    else if (t > 0.95) o = keep(b);
    else {
      o = outPoint.length;
      outPoint.push(points[a]!.clone().lerp(points[b]!, t));
      outNormal.push(normals[a]!.clone().lerp(normals[b]!, t).normalize());
      const mixed = new Map<number, number>();
      for (const [bone, w] of skins[a]!) mixed.set(bone, (mixed.get(bone) ?? 0) + w * (1 - t));
      for (const [bone, w] of skins[b]!) mixed.set(bone, (mixed.get(bone) ?? 0) + w * t);
      outSkin.push(topFour(mixed));
    }
    cut.set(key, o);
    return o;
  };
  let faces: number[] = [];
  for (let t = 0; t < tris.length; t += 3) {
    const tri = [tris[t]!, tris[t + 1]!, tris[t + 2]!];
    if (tri.every(w => field[w]! > 0)) continue;
    const poly: number[] = [];
    for (let k = 0; k < 3; k++) {
      const a = tri[k]!, b = tri[(k + 1) % 3]!;
      const inA = field[a]! <= 0, inB = field[b]! <= 0;
      if (inA) poly.push(keep(a));
      if (inA !== inB) poly.push(cross(a, b));
    }
    const ring = poly.filter((o, k) => o !== poly[(k + poly.length - 1) % poly.length]);
    for (let k = 1; k + 1 < ring.length; k++) {
      const a = ring[0]!, b = ring[k]!, c = ring[k + 1]!;
      // 只丢拓扑退化的三角形（两角并成同一点）；按面积丢会在壳上留洞。
      if (a === b || b === c || a === c) continue;
      faces.push(a, b, c);
    }
  }

  // 4. 丢掉零碎小块（按共用顶点连通）。
  const parent = outPoint.map((_, i) => i);
  const find = (i: number): number => { while (parent[i] !== i) { parent[i] = parent[parent[i]!]!; i = parent[i]!; } return i; };
  for (let t = 0; t < faces.length; t += 3) { const a = find(faces[t]!); parent[find(faces[t + 1]!)] = a; parent[find(faces[t + 2]!)] = a; }
  const size = new Map<number, number>();
  for (let t = 0; t < faces.length; t += 3) { const r = find(faces[t]!); size.set(r, (size.get(r) ?? 0) + 1); }
  const largest = Math.max(0, ...size.values());
  faces = faces.filter((_, k) => (size.get(find(faces[k - (k % 3)]!)) ?? 0) >= Math.max(20, 0.03 * largest));
  if (!faces.length) throw new Error("这具身体上划不出这件衣物的区域");

  // 5. 加厚成闭合壳：外层朝外、内层反向，开口边缝一圈。
  const used = [...new Set(faces)], local = new Map(used.map((o, i) => [o, i]));
  const count = used.length, inner = spec.offset * H, outer = (spec.offset + spec.thickness) * H;
  const result: FittedPart = { points: [], skin: [], index: [] };
  for (const off of [outer, inner]) used.forEach(o => { result.points.push(outPoint[o]!.clone().addScaledVector(outNormal[o]!, off)); result.skin.push(outSkin[o]!); });
  const edges = new Map<string, number>();
  for (let t = 0; t < faces.length; t += 3) {
    const a = local.get(faces[t]!)!, b = local.get(faces[t + 1]!)!, c = local.get(faces[t + 2]!)!;
    result.index.push(a, b, c, a + count, c + count, b + count);
    for (const [x, y] of [[a, b], [b, c], [c, a]] as const) edges.set(`${x}:${y}`, (edges.get(`${x}:${y}`) ?? 0) + 1);
  }
  for (const key of edges.keys()) {
    const [a, b] = key.split(":").map(Number) as [number, number];
    if (edges.has(`${b}:${a}`)) continue;
    result.index.push(b, a, a + count, b, a + count, b + count);
  }
  return result;
}
