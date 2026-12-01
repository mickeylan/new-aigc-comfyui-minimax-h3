// 把角色体型档案（身高/体型/年龄段/比例）烘焙进人物的绑定姿势：
// 改写网格顶点与逆绑定矩阵，再把骨架放回新的绑定姿势；对象自身缩放保持 1，
// 因此手腕接触、动作重定向等要求单位缩放的工具仍然可用。
// 所有计算都在人物根节点的局部坐标系（米、Y 向上）里进行，与人物当前摆放位置无关。
import * as THREE from "three";
import { primarySkinnedMesh, resolveHumanRig, restoreBindPose, type CanonicalBone, type HumanRig } from "./humanRig";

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

export interface BodyBakeFactors {
  targetHeight: number;
  /** 躯干/四肢横向（X/Z）宽度倍数。 */
  width: number;
  /** 头部相对整体的额外倍数（儿童、动漫大头）。 */
  head: number;
  /** 腿段相对整体的额外长度倍数（动漫长腿）。 */
  leg: number;
  /** 肩宽额外倍数（动漫窄肩）。 */
  shoulder: number;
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
    shoulder: anime ? 0.9 : 1,
  };
}

type Region = "head" | "leg" | "arm" | "torso";
function regionOf(name: CanonicalBone | undefined): Region {
  if (!name) return "torso";
  if (name === "head" || name === "neck") return "head";
  if (/Thigh|Shin|Foot|Toe/.test(name)) return "leg";
  if (/Clavicle|UpperArm|ForeArm|Hand|Thumb|Index|Middle|Ring|Pinky/.test(name)) return "arm";
  return "torso";
}
function depth(node: THREE.Object3D) { let d = 0; for (let p = node.parent; p; p = p.parent) d++; return d; }
function nearestCanonical(rig: HumanRig, bone: THREE.Object3D): CanonicalBone | undefined {
  for (let p: THREE.Object3D | null = bone; p; p = p.parent) { const name = rig.canonicalOf.get(p as THREE.Bone); if (name) return name; }
  return undefined;
}

/**
 * 烘焙体型；当前摆姿会被清回绑定姿势（调用方负责历史记录）。返回烘焙后的身高（米）。
 * 同一人物只能烘焙一次（避免倍数累积）；要换体型请重新放置人物。
 */
export function bakeBodyProfile(root: THREE.Object3D, profile: BodyProfile): number {
  const rig = resolveHumanRig(root);
  const primary = primarySkinnedMesh(root);
  if (!rig || !primary) throw new Error("该模型不是可识别的人体骨架，不能应用体型档案");
  if (root.userData.bodyProfile) throw new Error("该人物已应用过体型档案；要换体型请重新放置人物");
  let prohibited = false;
  root.traverse(node => { if (node.userData.vrmMeta?.modificationProhibited) prohibited = true; });
  if (prohibited) throw new Error("该 VRM 模型的许可禁止修改，不能套用体型");
  const skeleton = primary.skeleton;
  const meshes: THREE.SkinnedMesh[] = [];
  root.traverse(node => { const mesh = node as THREE.SkinnedMesh; if (mesh.isSkinnedMesh && mesh.skeleton === skeleton) meshes.push(mesh); });
  root.updateMatrixWorld(true);
  const rootInverse = root.matrixWorld.clone().invert();
  // 网格局部 → 根局部；绑定骨矩阵（根局部）= toRoot · bindMatrix⁻¹ · boneInverse⁻¹。
  const toRoot = (mesh: THREE.SkinnedMesh) => rootInverse.clone().multiply(mesh.matrixWorld);
  const primaryToRoot = toRoot(primary);
  const bindRoot = skeleton.boneInverses.map(inverse => primaryToRoot.clone().multiply(primary.bindMatrix.clone().invert()).multiply(inverse.clone().invert()));
  const restPos = new Map<THREE.Bone, THREE.Vector3>();
  skeleton.bones.forEach((bone, i) => restPos.set(bone, new THREE.Vector3().setFromMatrixPosition(bindRoot[i]!)));

  const f = bodyBakeFactors(profile);
  const regionScale = (region: Region) => new THREE.Vector3(
    f.width * (region === "head" ? f.head : 1),
    region === "leg" ? f.leg : region === "head" ? f.head : 1,
    f.width * (region === "head" ? f.head : 1),
  );
  // 新关节位置（父优先）：骨段按父骨所在区域缩放；上臂起点代表肩宽，大腿起点代表髋宽。
  const newPos = new Map<THREE.Bone, THREE.Vector3>();
  const ordered = [...skeleton.bones].sort((a, b) => depth(a) - depth(b));
  for (const bone of ordered) {
    const parent = bone.parent as THREE.Bone;
    if (!parent?.isBone || !restPos.has(parent)) { newPos.set(bone, restPos.get(bone)!.clone()); continue; }
    const offset = restPos.get(bone)!.clone().sub(restPos.get(parent)!);
    const scale = regionScale(regionOf(rig.canonicalOf.get(parent) ?? nearestCanonical(rig, parent)));
    const own = rig.canonicalOf.get(bone);
    if (own?.endsWith("UpperArm")) scale.x *= f.shoulder;
    if (own?.endsWith("Thigh")) scale.set(f.width, 1, f.width);
    newPos.set(bone, newPos.get(parent)!.clone().add(offset.multiply(scale)));
  }

  // 顶点按蒙皮权重跟随各自骨骼的区域变换（根局部空间）。
  const v = new THREE.Vector3(), acc = new THREE.Vector3(), tmp = new THREE.Vector3();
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
        const scale = regionScale(regionOf(rig.canonicalOf.get(bone) ?? nearestCanonical(rig, bone)));
        acc.addScaledVector(tmp.copy(v).sub(restPos.get(bone)!).multiply(scale).add(newPos.get(bone)!), w);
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
