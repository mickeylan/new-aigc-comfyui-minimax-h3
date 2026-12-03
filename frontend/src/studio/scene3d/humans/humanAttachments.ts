// 人物服装/道具剪影：长袍长裙、披风、斗笠，贴身的上衣/背心/护甲/长裤/短裤，以及右手的剑、刀、长枪、棍。
// 都是与人物共用骨架的蒙皮网格，几何按人物“绑定姿势”现量（身体顶点与关节），
// 所以随摆姿、导演动作一起动，白模分色时也跟着人物上色，存档时作为普通蒙皮网格进 GLB。
// 只表达轮廓，不代表布料、花纹或颜色。
import * as THREE from "three";
import { mergeGeometries } from "three/addons/utils/BufferGeometryUtils.js";
import { primarySkinnedMesh, resolveHumanRig, type CanonicalBone, type HumanRig } from "./humanRig";
import { buildFittedGarment, type FittedGarmentId } from "./fittedGarments";

export const humanAttachments = {
  robe: { label: "长袍/长裙", kind: "outfit" },
  cape: { label: "披风", kind: "outfit" },
  hat: { label: "斗笠", kind: "outfit" },
  shirt: { label: "长袖上衣", kind: "fitted" },
  vest: { label: "背心", kind: "fitted" },
  armor: { label: "护甲", kind: "fitted" },
  pants: { label: "长裤", kind: "fitted" },
  shorts: { label: "短裤", kind: "fitted" },
  sword: { label: "剑", kind: "prop" },
  saber: { label: "刀", kind: "prop" },
  spear: { label: "长枪", kind: "prop" },
  staff: { label: "棍", kind: "prop" },
} as const;
export type HumanAttachmentId = keyof typeof humanAttachments;
const isAttachmentId = (value: unknown): value is HumanAttachmentId => typeof value === "string" && Object.hasOwn(humanAttachments, value);
const isFitted = (id: HumanAttachmentId): id is FittedGarmentId => humanAttachments[id].kind === "fitted";
// 同一部位只穿一件：长裤和短裤互换。
const exclusive: Partial<Record<HumanAttachmentId, HumanAttachmentId[]>> = { pants: ["shorts"], shorts: ["pants"] };

type Weights = Array<[CanonicalBone, number]>;
type P3 = [number, number, number];

const clamp = THREE.MathUtils.clamp;
const smooth = (e0: number, e1: number, x: number) => { const t = clamp((x - e0) / (e1 - e0), 0, 1); return t * t * (3 - 2 * t); };

/** 人物绑定姿势的“角色坐标系”：X=角色左侧，Y=上，Z=正前方；原点在髋关节。坐标都在主蒙皮网格的局部空间里量。 */
interface BindFrame {
  rig: HumanRig;
  mesh: THREE.SkinnedMesh;
  height: number;
  floor: number;
  joint(name: CanonicalBone): THREE.Vector3 | null;
  /** 不含手臂的身体顶点（角色坐标）。 */
  body: THREE.Vector3[];
  head: THREE.Vector3[];
  toMesh(p: THREE.Vector3): THREE.Vector3;
  toFrame(p: THREE.Vector3): THREE.Vector3;
}

function bindFrame(rig: HumanRig, mesh: THREE.SkinnedMesh): BindFrame {
  const toLocal = mesh.bindMatrix.clone().invert();
  const bones = mesh.skeleton.bones;
  const jointLocal = (bone: THREE.Bone | undefined) => {
    const index = bone ? bones.indexOf(bone) : -1;
    return index < 0 ? null : new THREE.Vector3().setFromMatrixPosition(toLocal.clone().multiply(mesh.skeleton.boneInverses[index]!.clone().invert()));
  };
  const need = (name: CanonicalBone) => { const p = jointLocal(rig.bones.get(name)); if (!p) throw new Error(`人物骨架缺少 ${name}，不能添加服装/道具剪影`); return p; };
  const origin = need("hips");
  const left = need("leftUpperArm").sub(need("rightUpperArm")).normalize();
  const forward = new THREE.Vector3().crossVectors(left, need("head").sub(origin)).normalize();
  const up = new THREE.Vector3().crossVectors(forward, left).normalize();
  const toFrame = (p: THREE.Vector3) => { const d = p.clone().sub(origin); return new THREE.Vector3(d.dot(left), d.dot(up), d.dot(forward)); };

  // 每根骨属于手臂、头还是身体（沿父链找规范骨）。
  const armRoots = new Set([rig.bones.get("leftUpperArm"), rig.bones.get("rightUpperArm")]);
  const headBone = rig.bones.get("head");
  const region = bones.map(bone => {
    for (let p: THREE.Object3D | null = bone; p; p = p.parent) {
      if (armRoots.has(p as THREE.Bone)) return "arm";
      if (p === headBone) return "head";
    }
    return "body";
  });
  const position = mesh.geometry.getAttribute("position");
  const skinIndex = mesh.geometry.getAttribute("skinIndex"), skinWeight = mesh.geometry.getAttribute("skinWeight");
  const body: THREE.Vector3[] = [], head: THREE.Vector3[] = [];
  let floor = Infinity, top = -Infinity;
  const v = new THREE.Vector3();
  for (let i = 0; i < position.count; i++) {
    const p = toFrame(v.fromBufferAttribute(position, i));
    floor = Math.min(floor, p.y); top = Math.max(top, p.y);
    let best = 0, bone = 0;
    for (let k = 0; k < 4; k++) { const w = skinWeight.getComponent(i, k); if (w > best) { best = w; bone = skinIndex.getComponent(i, k); } }
    const kind = region[bone] ?? "body";
    if (kind === "body") body.push(p); else if (kind === "head") head.push(p);
  }
  if (!(top - floor > 0.3)) throw new Error("人物网格高度无效，不能添加服装/道具剪影");
  return {
    rig, mesh, height: top - floor, floor, body, head, toFrame,
    joint: name => { const p = jointLocal(rig.bones.get(name)); return p && toFrame(p); },
    toMesh: p => origin.clone().addScaledVector(left, p.x).addScaledVector(up, p.y).addScaledVector(forward, p.z),
  };
}

/** 身体在某一高度附近的水平范围（角色坐标）。 */
function band(points: THREE.Vector3[], y: number, half: number) {
  let minX = Infinity, maxX = -Infinity, minZ = Infinity, maxZ = -Infinity;
  for (const p of points) {
    if (Math.abs(p.y - y) > half) continue;
    minX = Math.min(minX, p.x); maxX = Math.max(maxX, p.x); minZ = Math.min(minZ, p.z); maxZ = Math.max(maxZ, p.z);
  }
  return Number.isFinite(minX) ? { minX, maxX, minZ, maxZ } : null;
}

interface Part { points: THREE.Vector3[]; weights: Weights[]; index: number[] }

/** 行×列网格（wrap 为首尾相接的筒）。 */
function grid(rows: number, cols: number, wrap: boolean, at: (r: number, c: number) => [THREE.Vector3, Weights]): Part {
  const points: THREE.Vector3[] = [], weights: Weights[] = [], index: number[] = [];
  const width = wrap ? cols : cols + 1;
  for (let r = 0; r <= rows; r++) for (let c = 0; c < width; c++) { const [p, w] = at(r, c); points.push(p); weights.push(w); }
  for (let r = 0; r < rows; r++) for (let c = 0; c < cols; c++) {
    const a = r * width + c, b = r * width + (c + 1) % width, d = (r + 1) * width + c, e = (r + 1) * width + (c + 1) % width;
    index.push(a, d, b, b, d, e);
  }
  return { points, weights, index };
}

/** 由若干基本几何拼成刚性部件：point 把部件空间坐标映射到角色坐标。 */
function rigid(geometries: THREE.BufferGeometry[], point: (p: THREE.Vector3) => THREE.Vector3, weights: Weights): Part {
  const parts = geometries.map(g => { g.deleteAttribute("normal"); g.deleteAttribute("uv"); return g; });
  const merged = mergeGeometries(parts, false)!;
  parts.forEach(g => g.dispose());
  const position = merged.getAttribute("position");
  const points: THREE.Vector3[] = [];
  for (let i = 0; i < position.count; i++) points.push(point(new THREE.Vector3().fromBufferAttribute(position, i)));
  const index = Array.from(merged.getIndex()!.array);
  merged.dispose();
  return { points, weights: points.map(() => weights), index };
}

function robe(f: BindFrame): Part {
  const H = f.height, rows = 14, segs = 28;
  const top = f.joint("spine")!.y, bottom = f.floor + 0.035 * H;
  const kneeY = (f.joint("leftShin")!.y + f.joint("rightShin")!.y) / 2;
  const rings: { y: number; cx: number; cz: number; rx: number; rz: number }[] = [];
  let cx = 0, cz = 0, rx = 0.08 * H, rz = 0.06 * H;
  for (let r = 0; r <= rows; r++) {
    const t = r / rows, y = THREE.MathUtils.lerp(top, bottom, t);
    const b = band(f.body, y, 0.025 * H);
    if (b) {
      cx = (b.minX + b.maxX) / 2; cz = (b.minZ + b.maxZ) / 2;
      rx = Math.max(rx, (b.maxX - b.minX) / 2 + 0.02 * H); rz = Math.max(rz, (b.maxZ - b.minZ) / 2 + 0.02 * H);
    }
    rings.push({ y, cx, cz, rx: rx + t * 0.07 * H, rz: rz + t * 0.05 * H });
  }
  return grid(rows, segs, true, (r, c) => {
    const ring = rings[r]!, angle = (c / segs) * Math.PI * 2, a = Math.cos(angle);
    // 上段跟髋部，往下逐渐交给大腿、过膝交给小腿；左右两半各跟各的腿，前后正中两腿各半。
    const u = clamp((top - ring.y) / Math.max(1e-3, top - kneeY), 0, 1);
    const hips = clamp(1 - u / 0.6, 0, 1), leg = 1 - hips;
    const shin = smooth(kneeY + 0.06 * H, kneeY - 0.06 * H, ring.y), left = smooth(-0.35, 0.35, a);
    return [new THREE.Vector3(ring.cx + ring.rx * a, ring.y, ring.cz + ring.rz * Math.sin(angle)), [
      ["hips", hips],
      ["leftThigh", leg * (1 - shin) * left], ["leftShin", leg * shin * left],
      ["rightThigh", leg * (1 - shin) * (1 - left)], ["rightShin", leg * shin * (1 - left)],
    ]];
  });
}

function cape(f: BindFrame): Part {
  const H = f.height, rows = 14, cols = 12;
  const la = f.joint("leftUpperArm")!, ra = f.joint("rightUpperArm")!;
  const top = (la.y + ra.y) / 2 + 0.012 * H, bottom = f.floor + 0.14 * H;
  const half0 = (Math.abs(la.x - ra.x) / 2) * 1.08, cx = (la.x + ra.x) / 2;
  const chest: CanonicalBone = f.rig.bones.has("upperChest") ? "upperChest" : f.rig.bones.has("chest") ? "chest" : "spine";
  const rows3: { y: number; back: number; half: number; wrap: number; t: number }[] = [];
  let back = Infinity;
  for (let r = 0; r <= rows; r++) {
    const t = r / rows, y = THREE.MathUtils.lerp(top, bottom, t);
    const b = band(f.body, y, 0.025 * H);
    if (b) back = Math.min(back, b.minZ - 0.02 * H);
    rows3.push({ y, back: (Number.isFinite(back) ? back : -0.1 * H) - 0.03 * H * t, half: half0 * (1 + 0.45 * t), wrap: THREE.MathUtils.lerp(0.09, 0.03, t) * H, t });
  }
  return grid(rows, cols, false, (r, c) => {
    const row = rows3[r]!, s = (c / cols) * 2 - 1;
    const upper = 1 - smooth(0.15, 0.55, row.t);
    return [new THREE.Vector3(cx + s * row.half, row.y, row.back + s * s * row.wrap), [[chest, upper], ["hips", 1 - upper]]];
  });
}

function hat(f: BindFrame): Part {
  if (!f.head.length) throw new Error("找不到人物头部网格，不能戴斗笠");
  const H = f.height;
  let topY = -Infinity, minX = Infinity, maxX = -Infinity, minZ = Infinity, maxZ = -Infinity;
  for (const p of f.head) { topY = Math.max(topY, p.y); minX = Math.min(minX, p.x); maxX = Math.max(maxX, p.x); minZ = Math.min(minZ, p.z); maxZ = Math.max(maxZ, p.z); }
  const radius = 0.17 * H, height = 0.075 * H, rimY = topY - 0.05 * H;
  const center = new THREE.Vector3((minX + maxX) / 2, rimY + height / 2, (minZ + maxZ) / 2);
  return rigid([new THREE.ConeGeometry(radius, height, 28, 1, true)], p => p.add(center), [["head", 1]]);
}

/** 右手道具：部件空间 Y=刃/杆方向（角色正前方），X=刃宽（向上），Z=刃厚（向左）；原点在握持中心。 */
function prop(f: BindFrame, parts: THREE.BufferGeometry[]): Part {
  const hand = f.joint("rightHand")!, fore = f.joint("rightForeArm")!;
  const grip = hand.clone().addScaledVector(hand.clone().sub(fore).normalize(), 0.05 * f.height);
  return rigid(parts, p => new THREE.Vector3(grip.x + p.z, grip.y + p.x, grip.z + p.y), [["rightHand", 1]]);
}
const at = (geometry: THREE.BufferGeometry, y: number) => geometry.translate(0, y, 0);
const box = (wide: number, along: number, thin: number, y: number) => at(new THREE.BoxGeometry(wide, along, thin), y);
const rod = (radius: number, length: number, y: number, segments = 10) => at(new THREE.CylinderGeometry(radius, radius, length, segments), y);

const builders: Record<Exclude<HumanAttachmentId, FittedGarmentId>, (f: BindFrame) => Part> = {
  robe, cape, hat,
  sword: f => prop(f, [rod(0.016, 0.19, 0.005), box(0.09, 0.02, 0.03, 0.11), box(0.035, 0.74, 0.008, 0.49)]),
  saber: f => prop(f, [rod(0.017, 0.24, 0), rod(0.045, 0.012, 0.125, 16), box(0.05, 0.7, 0.008, 0.48)]),
  spear: f => prop(f, [rod(0.015, 2.2, 0.45), at(new THREE.ConeGeometry(0.03, 0.22, 12), 1.66)]),
  staff: f => prop(f, [rod(0.018, 1.7, 0.15)]),
};

/** 人物身上已有的服装/道具剪影（按场景树顺序，不重复）。 */
export function humanAttachmentIds(root: THREE.Object3D): HumanAttachmentId[] {
  const ids: HumanAttachmentId[] = [];
  root.traverse(node => { const id = node.userData.humanAttachment; if (isAttachmentId(id) && !ids.includes(id)) ids.push(id); });
  return ids;
}

export function removeHumanAttachment(root: THREE.Object3D, id: HumanAttachmentId) {
  const found: THREE.Mesh[] = [];
  root.traverse(node => { if (node.userData.humanAttachment === id) found.push(node as THREE.Mesh); });
  for (const mesh of found) {
    mesh.removeFromParent();
    mesh.geometry?.dispose();
    (Array.isArray(mesh.material) ? mesh.material : [mesh.material]).forEach(material => material?.dispose());
  }
  return found.length > 0;
}

/** 给人物加一件剪影；已有则不重复加。道具只拿一件：换道具会先放下手里的。 */
export function wearHumanAttachment(root: THREE.Object3D, id: HumanAttachmentId) {
  if (!isAttachmentId(id)) throw new Error("未知的服装/道具剪影");
  if (humanAttachmentIds(root).includes(id)) return false;
  let prohibited = false;
  root.traverse(node => { if (node.userData.vrmMeta?.modificationProhibited) prohibited = true; });
  if (prohibited) throw new Error("该 VRM 模型的许可禁止修改，不能添加服装/道具剪影");
  const rig = resolveHumanRig(root), mesh = primarySkinnedMesh(root);
  if (!rig || !mesh?.parent) throw new Error("该模型不是可识别的人体骨架，不能添加服装/道具剪影");
  if (humanAttachments[id].kind === "prop") {
    for (const other of humanAttachmentIds(root)) if (humanAttachments[other].kind === "prop") removeHumanAttachment(root, other);
  }
  for (const other of exclusive[id] ?? []) removeHumanAttachment(root, other);
  root.updateMatrixWorld(true);
  const frame = bindFrame(rig, mesh);
  const bones = mesh.skeleton.bones;
  let points: THREE.Vector3[], skins: Array<Array<readonly [number, number]>>, index: number[];
  if (isFitted(id)) {
    // 贴身衣物直接在身体网格局部坐标里生成，权重逐顶点抄身体。
    ({ points, skin: skins, index } = buildFittedGarment(frame, id));
  } else {
    const part = builders[id](frame);
    points = part.points.map(point => frame.toMesh(point));
    skins = part.weights.map(weights => weights
      .map(([name, weight]) => [bones.indexOf(rig.bones.get(name)!), weight] as const)
      .filter(([index, weight]) => index >= 0 && weight > 1e-4)
      .sort((a, b) => b[1] - a[1]).slice(0, 4));
    index = part.index;
  }
  const position = new Float32Array(points.length * 3), skinIndex = new Uint16Array(points.length * 4), skinWeight = new Float32Array(points.length * 4);
  const hips = bones.indexOf(rig.bones.get("hips")!);
  points.forEach((point, i) => {
    position.set(point.toArray() as P3, i * 3);
    const influences = skins[i]!;
    const total = influences.reduce((sum, [, weight]) => sum + weight, 0);
    if (!total) { skinIndex[i * 4] = hips; skinWeight[i * 4] = 1; return; }
    influences.forEach(([index, weight], k) => { skinIndex[i * 4 + k] = index; skinWeight[i * 4 + k] = weight / total; });
  });
  const geometry = new THREE.BufferGeometry();
  geometry.setAttribute("position", new THREE.BufferAttribute(position, 3));
  geometry.setAttribute("skinIndex", new THREE.Uint16BufferAttribute(skinIndex, 4));
  geometry.setAttribute("skinWeight", new THREE.BufferAttribute(skinWeight, 4));
  geometry.setIndex(index);
  geometry.computeVertexNormals();
  const prop = humanAttachments[id].kind === "prop";
  // 贴身衣物是闭合壳，单面渲染，免得内层透过身体闪烁。
  const attachment = new THREE.SkinnedMesh(geometry, new THREE.MeshStandardMaterial({ color: prop ? 0x8d959c : 0xaeb6bd, roughness: 0.85, side: isFitted(id) ? THREE.FrontSide : THREE.DoubleSide }));
  attachment.name = `humanAttachment:${id}`;
  attachment.userData.humanAttachment = id;
  attachment.frustumCulled = false;
  attachment.position.copy(mesh.position); attachment.quaternion.copy(mesh.quaternion); attachment.scale.copy(mesh.scale);
  attachment.bindMode = mesh.bindMode;
  mesh.parent.add(attachment);
  attachment.bind(mesh.skeleton, mesh.bindMatrix.clone());
  root.updateMatrixWorld(true);
  return true;
}

/** 有则摘下，无则穿上；返回操作后是否穿着。 */
export function toggleHumanAttachment(root: THREE.Object3D, id: HumanAttachmentId) {
  if (humanAttachmentIds(root).includes(id)) { removeHumanAttachment(root, id); return false; }
  wearHumanAttachment(root, id);
  return true;
}

/**
 * 改动人物身体（套用体型等）前先摘下剪影，改完按新身体重新量体做一遍。
 * 克隆或存档重开后剪影各有一份骨架对象，体型烘焙改不到它们，直接保留会被拉变形。
 */
export function refitHumanAttachments<T>(root: THREE.Object3D, change: () => T): T {
  const worn = humanAttachmentIds(root);
  worn.forEach(id => removeHumanAttachment(root, id));
  // 改动失败时身体未变，照样穿回去。
  try { return change(); } finally { worn.forEach(id => wearHumanAttachment(root, id)); }
}
