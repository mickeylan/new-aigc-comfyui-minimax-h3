// 把角色体型档案（身高/体型/年龄段/比例）烘焙进人物的绑定姿势：
// 改写网格顶点与逆绑定矩阵，再把骨架放回新的绑定姿势；对象自身缩放保持 1，
// 因此手腕接触、动作重定向等要求单位缩放的工具仍然可用。
// 所有计算都在人物根节点的局部坐标系（米、Y 向上）里进行，与人物当前摆放位置无关。
import * as THREE from "three";
import { canonicalChild, primarySkinnedMesh, resolveHumanRig, restoreBindPose, type CanonicalBone, type HumanRig } from "./humanRig";
import { refitHumanAttachments } from "./humanAttachments";

export type BodyBuild = "slim" | "average" | "strong" | "heavy";
export type BodyAgeGroup = "child" | "teen" | "adult" | "elder";
export type BodyProportion = "realistic" | "anime";
export interface BodyProfile {
  height?: number;
  build?: BodyBuild | "";
  ageGroup?: BodyAgeGroup | "";
  proportion?: BodyProportion | "";
}

/** 后端角色字段 → 体型档案；角色未设比例时用项目默认。 */
export function bodyProfileFromCharacter(ch: { body_height?: number; body_build?: string; body_age_group?: string; body_proportion?: string }, projectProportion = ""): BodyProfile {
  return {
    height: Number(ch.body_height) > 0 ? Number(ch.body_height) : undefined,
    build: (ch.body_build || "") as BodyBuild | "",
    ageGroup: (ch.body_age_group || "") as BodyAgeGroup | "",
    proportion: (ch.body_proportion || projectProportion || "") as BodyProportion | "",
  };
}

const defaultHeights: Record<BodyAgeGroup, number> = { child: 1.2, teen: 1.6, adult: 1.75, elder: 1.68 };
const buildWidth: Record<BodyBuild, number> = { slim: 0.86, average: 1, strong: 1.12, heavy: 1.3 };

/** 动漫体型：头身比与腿长是目标值（按模型实测求解），其余是在写实基础上的倍数。 */
export interface AnimeBodyTargets {
  /** 目标头身比：身高 ÷ 头高（下巴到头顶）。 */
  headsTall: number;
  /** 目标腿长：髋关节高度 ÷ 身高。 */
  legRatio: number;
  /** 上臂/前臂/大腿/小腿垂直于骨段的粗细。 */
  limbGirth: number;
  hand: number;
  /** 脚的长度与宽度（不改脚踝高度）。 */
  foot: number;
  neckGirth: number;
  neckLength: number;
  /** 躯干横向（腰背）。 */
  torso: number;
}

// 参考常见动漫人体比例（接近即可）：成年约 6.5 头身、腿明显过半；少年约 6 头身；儿童约 4.5 头身、腿短。
// 写实 MPFB 约 7.1–7.3 头身、腿长 0.51–0.53。
const animeTargets: Record<BodyAgeGroup, Pick<AnimeBodyTargets, "headsTall" | "legRatio">> = {
  child: { headsTall: 4.6, legRatio: 0.47 },
  teen: { headsTall: 5.8, legRatio: 0.54 },
  adult: { headsTall: 6.4, legRatio: 0.56 },
  elder: { headsTall: 6.8, legRatio: 0.52 },
};

export interface BodyBakeFactors {
  targetHeight: number;
  /** 躯干/四肢横向（X/Z）宽度倍数。 */
  width: number;
  /** 头部相对整体的额外倍数（儿童、动漫大头）；动漫时只在模型无法实测时备用。 */
  head: number;
  /** 腿段相对整体的额外长度倍数（动漫长腿）；同上。 */
  leg: number;
  /** 肩宽额外倍数（动漫窄肩）。 */
  shoulder: number;
  anime?: AnimeBodyTargets;
}

export function bodyBakeFactors(profile: BodyProfile): BodyBakeFactors {
  const age = profile.ageGroup || "adult";
  const targetHeight = profile.height && profile.height > 0 ? profile.height : defaultHeights[age];
  const anime = profile.proportion === "anime";
  const child = age === "child";
  return {
    targetHeight,
    width: buildWidth[profile.build || "average"] * (child ? 0.92 : 1),
    head: (anime ? 1.18 : 1) * (child ? 1.22 : age === "teen" ? 1.06 : 1),
    leg: (anime ? 1.12 : 1) * (child ? 0.9 : 1),
    shoulder: anime ? 0.88 : 1,
    anime: anime ? { ...animeTargets[age], limbGirth: 0.84, hand: 0.85, foot: 0.86, neckGirth: 0.8, neckLength: 1.15, torso: 0.94 } : undefined,
  };
}

type Region = "head" | "neck" | "leg" | "arm" | "torso";
function regionOf(name: CanonicalBone | undefined): Region {
  if (!name) return "torso";
  if (name === "head") return "head";
  if (name === "neck") return "neck";
  if (/Thigh|Shin|Foot|Toe/.test(name)) return "leg";
  if (/Clavicle|UpperArm|ForeArm|Hand|Thumb|Index|Middle|Ring|Pinky/.test(name)) return "arm";
  return "torso";
}
function depth(node: THREE.Object3D) { let d = 0; for (let p = node.parent; p; p = p.parent) d++; return d; }
function nearestCanonical(rig: HumanRig, bone: THREE.Object3D): CanonicalBone | undefined {
  for (let p: THREE.Object3D | null = bone; p; p = p.parent) { const name = rig.canonicalOf.get(p as THREE.Bone); if (name) return name; }
  return undefined;
}

/** 绑定姿势下的人物布局（根局部空间）：骨关节位置与脚底/头顶/下巴高度。 */
function bindLayout(root: THREE.Object3D) {
  const rig = resolveHumanRig(root);
  const primary = primarySkinnedMesh(root);
  if (!rig || !primary) throw new Error("该模型不是可识别的人体骨架，不能应用体型档案");
  const skeleton = primary.skeleton;
  const meshes: THREE.SkinnedMesh[] = [];
  // 服装/道具剪影不算身体：烘焙时它们已被摘下，单独测量时也要跳过。
  root.traverse(node => { const mesh = node as THREE.SkinnedMesh; if (mesh.isSkinnedMesh && mesh.skeleton === skeleton && !mesh.userData.humanAttachment) meshes.push(mesh); });
  root.updateMatrixWorld(true);
  const rootInverse = root.matrixWorld.clone().invert();
  // 网格局部 → 根局部；绑定骨矩阵（根局部）= toRoot · bindMatrix⁻¹ · boneInverse⁻¹。
  const toRoot = (mesh: THREE.SkinnedMesh) => rootInverse.clone().multiply(mesh.matrixWorld);
  const primaryToRoot = toRoot(primary);
  const bindRoot = skeleton.boneInverses.map(inverse => primaryToRoot.clone().multiply(primary.bindMatrix.clone().invert()).multiply(inverse.clone().invert()));
  const restPos = new Map<THREE.Bone, THREE.Vector3>();
  skeleton.bones.forEach((bone, i) => restPos.set(bone, new THREE.Vector3().setFromMatrixPosition(bindRoot[i]!)));
  // 下巴 = 主要跟随头骨的顶点里最低的那个。
  const v = new THREE.Vector3();
  let floor = Infinity, top = -Infinity, chin = Infinity;
  for (const mesh of meshes) {
    const position = mesh.geometry.getAttribute("position");
    const skinIndex = mesh.geometry.getAttribute("skinIndex"), skinWeight = mesh.geometry.getAttribute("skinWeight");
    const matrix = toRoot(mesh);
    for (let i = 0; i < position.count; i++) {
      v.fromBufferAttribute(position, i).applyMatrix4(matrix);
      floor = Math.min(floor, v.y); top = Math.max(top, v.y);
      let best = -1, weight = 0;
      for (let k = 0; k < 4; k++) { const w = skinWeight.getComponent(i, k); if (w > weight) { weight = w; best = skinIndex.getComponent(i, k); } }
      const bone = skeleton.bones[best];
      if (bone && (rig.canonicalOf.get(bone) ?? nearestCanonical(rig, bone)) === "head") chin = Math.min(chin, v.y);
    }
  }
  return { rig, primary, skeleton, meshes, toRoot, primaryToRoot, bindRoot, restPos, floor, top, chin };
}
type BindLayout = ReturnType<typeof bindLayout>;

const avgY = (layout: BindLayout, names: CanonicalBone[]) => {
  const ys = names.map(name => layout.rig.bones.get(name)).filter((b): b is THREE.Bone => !!b).map(b => layout.restPos.get(b)!.y);
  return ys.length ? ys.reduce((a, b) => a + b, 0) / ys.length : NaN;
};

export interface BodyProportions {
  height: number;
  /** 身高 ÷ 头高（下巴到头顶）。 */
  headsTall: number;
  /** 髋关节高度 ÷ 身高。 */
  legRatio: number;
  /** 两肩关节间距 ÷ 身高。 */
  shoulderRatio: number;
}

function proportionsOf(layout: BindLayout): BodyProportions {
  const height = layout.top - layout.floor;
  const arm = (side: "left" | "right") => layout.restPos.get(layout.rig.bones.get(`${side}UpperArm`)!);
  const l = arm("left"), r = arm("right");
  return {
    height,
    headsTall: height / (layout.top - layout.chin),
    legRatio: (avgY(layout, ["leftThigh", "rightThigh"]) - layout.floor) / height,
    shoulderRatio: l && r ? l.distanceTo(r) / height : NaN,
  };
}

/** 实测绑定姿势下的头身比、腿长和肩宽（不含服装/道具剪影）。 */
export function measureBodyProportions(root: THREE.Object3D): BodyProportions {
  return proportionsOf(bindLayout(root));
}

/**
 * 动漫头/腿倍数：按竖直分段（脚底→髋→颈→头骨→头顶）解出达到目标头身比与腿长的倍数。
 * 只放大不缩小；原模型头已经比目标大时（简易人物、VRoid）以原头身比为准再略放大，
 * 免得腿拉长后头反而显小。测不出来时返回 null。
 */
function solveAnimeLengths(layout: BindLayout, anime: AnimeBodyTargets): { head: number; leg: number } | null {
  const thigh = avgY(layout, ["leftThigh", "rightThigh"]);
  const headBone = avgY(layout, ["head"]);
  const neckBone = layout.rig.bones.has("neck") ? avgY(layout, ["neck"]) : headBone;
  const L = thigh - layout.floor, T = neckBone - thigh, N = headBone - neckBone;
  const U = layout.top - headBone, D = headBone - layout.chin;
  if (![L, T, N, U, D].every(Number.isFinite) || L <= 0 || T <= 0 || U <= 0 || U + D <= 0) return null;
  const headsTall = Math.min(anime.headsTall, (layout.top - layout.floor) / (U + D) * 0.9);
  const denominator = 1 - anime.legRatio - U / (U + D) / headsTall;
  if (denominator < 0.05) return null;
  const height = (T + anime.neckLength * N) / denominator;
  const clamp = (x: number, max: number) => Math.min(max, Math.max(1, x));
  return { head: clamp(height / (headsTall * (U + D)), 1.8), leg: clamp(anime.legRatio * height / L, 1.4) };
}

/**
 * 烘焙体型；当前摆姿会被清回绑定姿势（调用方负责历史记录）。返回烘焙后的身高（米）。
 * 同一人物只能烘焙一次（避免倍数累积）；要换体型请重新放置人物。
 * 身上的服装/道具剪影先摘下，烘焙后按新身体重新量体穿上。
 */
export function bakeBodyProfile(root: THREE.Object3D, profile: BodyProfile): number {
  return refitHumanAttachments(root, () => bakeBody(root, profile));
}

function bakeBody(root: THREE.Object3D, profile: BodyProfile): number {
  if (!resolveHumanRig(root) || !primarySkinnedMesh(root)) throw new Error("该模型不是可识别的人体骨架，不能应用体型档案");
  if (root.userData.bodyProfile) throw new Error("该人物已应用过体型档案；要换体型请重新放置人物");
  let prohibited = false;
  root.traverse(node => { if (node.userData.vrmMeta?.modificationProhibited) prohibited = true; });
  if (prohibited) throw new Error("该 VRM 模型的许可禁止修改，不能套用体型");
  const layout = bindLayout(root);
  const { rig, primary, skeleton, meshes, toRoot, primaryToRoot, bindRoot, restPos } = layout;

  const f = bodyBakeFactors(profile);
  const anime = f.anime;
  const lengths = (anime && solveAnimeLengths(layout, anime)) || { head: f.head, leg: f.leg };
  const regionScale = (region: Region) => {
    const head = f.width * lengths.head;
    switch (region) {
      case "head": return new THREE.Vector3(head, lengths.head, head);
      // 写实时颈部与头同倍数（保持原行为）；动漫颈部细而长。
      case "neck": return anime ? new THREE.Vector3(f.width * anime.neckGirth, anime.neckLength, f.width * anime.neckGirth) : new THREE.Vector3(head, lengths.head, head);
      case "leg": return new THREE.Vector3(f.width, lengths.leg, f.width);
      case "arm": return new THREE.Vector3(f.width, 1, f.width);
      default: return new THREE.Vector3(f.width * (anime?.torso ?? 1), 1, f.width * (anime?.torso ?? 1));
    }
  };
  // 动漫小手小脚：手与手指整体缩小；脚只缩长度与宽度，脚踝高度不变。
  const extremity = (name: CanonicalBone | undefined) => {
    if (!anime || !name) return null;
    if (/Hand|Thumb|Index|Middle|Ring|Pinky/.test(name)) return new THREE.Vector3(anime.hand, anime.hand, anime.hand);
    if (/Foot|Toe/.test(name)) return new THREE.Vector3(anime.foot, 1, anime.foot);
    return null;
  };
  // 动漫细长四肢：只缩垂直于骨段的分量（与 T/A 姿无关）。
  const limbAxis = new Map<THREE.Bone, THREE.Vector3>();
  if (anime) for (const [name, bone] of rig.bones) {
    if (!/UpperArm|ForeArm|Thigh|Shin/.test(name)) continue;
    const child = canonicalChild(rig, name);
    if (child && restPos.has(child)) limbAxis.set(bone, restPos.get(child)!.clone().sub(restPos.get(bone)!).normalize());
  }
  // 新关节位置（父优先）：骨段按父骨所在区域缩放；上臂起点代表肩宽，大腿起点代表髋宽。
  const newPos = new Map<THREE.Bone, THREE.Vector3>();
  const ordered = [...skeleton.bones].sort((a, b) => depth(a) - depth(b));
  for (const bone of ordered) {
    const parent = bone.parent as THREE.Bone;
    if (!parent?.isBone || !restPos.has(parent)) { newPos.set(bone, restPos.get(bone)!.clone()); continue; }
    const offset = restPos.get(bone)!.clone().sub(restPos.get(parent)!);
    const parentName = rig.canonicalOf.get(parent) ?? nearestCanonical(rig, parent);
    const scale = regionScale(regionOf(parentName));
    const small = extremity(parentName);
    if (small) scale.multiply(small);
    const own = rig.canonicalOf.get(bone);
    if (own?.endsWith("UpperArm")) scale.x *= f.shoulder;
    if (own?.endsWith("Thigh")) scale.set(f.width, 1, f.width);
    newPos.set(bone, newPos.get(parent)!.clone().add(offset.multiply(scale)));
  }

  // 顶点按蒙皮权重跟随各自骨骼的区域变换（根局部空间）。
  const v = new THREE.Vector3(), acc = new THREE.Vector3(), tmp = new THREE.Vector3(), along = new THREE.Vector3();
  let minY = Infinity, bMin = Infinity, bMax = -Infinity;
  const baked = meshes.map(mesh => {
    const position = mesh.geometry.getAttribute("position") as THREE.BufferAttribute;
    const skinIndex = mesh.geometry.getAttribute("skinIndex"), skinWeight = mesh.geometry.getAttribute("skinWeight");
    const matrix = toRoot(mesh);
    const out = new Float32Array(position.count * 3);
    for (let i = 0; i < position.count; i++) {
      v.fromBufferAttribute(position, i).applyMatrix4(matrix);
      minY = Math.min(minY, v.y);
      acc.set(0, 0, 0);
      let total = 0;
      for (let k = 0; k < 4; k++) {
        const w = skinWeight.getComponent(i, k);
        const bone = w > 0 ? skeleton.bones[skinIndex.getComponent(i, k)] : undefined;
        if (!bone) continue;
        const name = rig.canonicalOf.get(bone) ?? nearestCanonical(rig, bone);
        const scale = regionScale(regionOf(name));
        const small = extremity(rig.canonicalOf.get(bone));
        if (small) scale.multiply(small);
        tmp.copy(v).sub(restPos.get(bone)!);
        const axis = limbAxis.get(bone);
        if (axis && anime) { along.copy(axis).multiplyScalar(tmp.dot(axis)); tmp.sub(along).multiplyScalar(anime.limbGirth).add(along); }
        acc.addScaledVector(tmp.multiply(scale).add(newPos.get(bone)!), w);
        total += w;
      }
      if (total > 0) acc.divideScalar(total); else acc.copy(v);
      out.set([acc.x, acc.y, acc.z], i * 3);
      bMin = Math.min(bMin, acc.y); bMax = Math.max(bMax, acc.y);
    }
    return { mesh, position, matrix, out };
  });
  if (!(bMax - bMin > 0.05)) throw new Error("人物网格高度无效");
  const uniform = f.targetHeight / (bMax - bMin);
  const lift = minY - bMin * uniform; // 保持原来的脚底高度（通常为 0）
  const finish = (p: THREE.Vector3) => p.set(p.x * uniform, p.y * uniform + lift, p.z * uniform);
  for (const item of baked) {
    const { mesh, matrix, out } = item;
    // 克隆出来的人物与原件共用几何体：写到自己的副本上，不改动原件。
    // 旧几何释放 GPU 缓冲是安全的——仍在用它的对象下次渲染会重新上传。
    const previous = mesh.geometry;
    mesh.geometry = previous.clone();
    previous.dispose();
    const position = mesh.geometry.getAttribute("position") as THREE.BufferAttribute;
    const back = matrix.clone().invert();
    for (let i = 0; i < position.count; i++) {
      finish(v.fromArray(out, i * 3)).applyMatrix4(back);
      position.setXYZ(i, v.x, v.y, v.z);
    }
    position.needsUpdate = true;
    mesh.geometry.computeVertexNormals();
    mesh.geometry.computeBoundingBox();
    mesh.geometry.computeBoundingSphere();
    // SkinnedMesh 自己缓存了按蒙皮算的包围盒/球；不清掉，视锥剔除和点选仍按旧身高算。
    mesh.boundingBox = null;
    mesh.boundingSphere = null;
  }
  newPos.forEach(finish);

  // 逆绑定矩阵：保留绑定旋转，只换关节位置。必须整体换新数组——
  // SkeletonUtils.clone 出来的副本与原件共用同一个 boneInverses 数组，原地写会连带改坏原件。
  const meshFromRoot = primary.bindMatrix.clone().multiply(primaryToRoot.clone().invert());
  skeleton.boneInverses = skeleton.bones.map((bone, i) => meshFromRoot.clone().multiply(bindRoot[i]!.clone().setPosition(newPos.get(bone)!)).invert());
  restoreBindPose(primary);
  root.updateMatrixWorld(true);

  // 动画里的髋部位移是绝对值：竖直按新髋高、水平按躯干长度缩放，否则换了身高的人会悬空或陷地。
  const hips = rig.bones.get("hips")!, head = rig.bones.get("head")!;
  const hipsRatio = (newPos.get(hips)!.y - minY) / Math.max(1e-6, restPos.get(hips)!.y - minY);
  const strideRatio = newPos.get(hips)!.distanceTo(newPos.get(head)!) / Math.max(1e-6, restPos.get(hips)!.distanceTo(restPos.get(head)!));
  root.animations = root.animations.map(clip => {
    const copy = clip.clone();
    for (const track of copy.tracks) {
      if (track.name !== `${hips.name}.position` && track.name !== `${hips.uuid}.position`) continue;
      for (let i = 0; i < track.values.length; i++) track.values[i] = track.values[i]! * (i % 3 === 1 ? hipsRatio : strideRatio);
    }
    return copy;
  });
  root.userData.bodyProfile = { ...profile, bakedHeight: f.targetHeight };
  return f.targetHeight;
}
