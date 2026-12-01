// VRM 人物导入（仅限用户自己的模型文件；本项目不生成、不分发 VRM 网格）。
// 读取后：给原始人形骨打上 userData.humanBone（humanRig 据此映射规范骨名，存档后仍在），
// 把 MToon 换成标准材质（存档导出 GLB 不认着色器材质），合并多套蒙皮骨架（体型烘焙要求同一套骨架）。
// VRM 0.x 面朝 -Z，转半圈与其它人物一致（面朝 +Z、角色左手在 +X）。
import * as THREE from "three";
import { GLTFLoader } from "three/examples/jsm/loaders/GLTFLoader.js";
import { VRMLoaderPlugin, VRMUtils, type VRM } from "@pixiv/three-vrm";

export interface VrmMetaSummary {
  version: "0" | "1";
  name: string;
  authors: string;
  /** 许可原文（VRM1 为许可地址；VRM0 为许可名称及其它许可地址）。 */
  license: string;
  /** 许可明确禁止修改：不允许烘焙体型。 */
  modificationProhibited: boolean;
  /** 许可只允许作者本人使用。 */
  onlyAuthor: boolean;
}

function summarizeMeta(vrm: VRM): VrmMetaSummary {
  const meta = vrm.meta as unknown as Record<string, unknown>;
  if (meta.metaVersion === "0") {
    return {
      version: "0",
      name: String(meta.title || ""),
      authors: String(meta.author || ""),
      license: [meta.licenseName, meta.otherLicenseUrl].filter(Boolean).join(" "),
      modificationProhibited: false,
      onlyAuthor: meta.allowedUserName === "OnlyAuthor",
    };
  }
  return {
    version: "1",
    name: String(meta.name || ""),
    authors: Array.isArray(meta.authors) ? meta.authors.join("、") : "",
    license: [meta.licenseUrl, meta.otherLicenseUrl].filter(Boolean).join(" "),
    modificationProhibited: meta.modification === "prohibited",
    onlyAuthor: meta.avatarPermission === "onlyAuthor",
  };
}

function toStandardMaterial(material: THREE.Material): THREE.Material {
  const source = material as THREE.Material & { isMToonMaterial?: boolean; color?: THREE.Color; map?: THREE.Texture | null };
  if (!source.isMToonMaterial) return material;
  const standard = new THREE.MeshStandardMaterial({
    color: source.color?.clone() ?? new THREE.Color(1, 1, 1),
    map: source.map ?? null,
    transparent: source.transparent,
    alphaTest: source.alphaTest,
    side: source.side,
    roughness: 0.85,
    metalness: 0,
  });
  standard.name = material.name;
  material.dispose();
  return standard;
}

/** 解析 VRM 文件字节；不是 VRM（无人形骨定义）时抛错。 */
export async function parseVrm(buffer: ArrayBuffer) {
  const loader = new GLTFLoader();
  loader.register(parser => new VRMLoaderPlugin(parser));
  const gltf = await loader.parseAsync(buffer, "");
  const vrm = gltf.userData.vrm as VRM | undefined;
  if (!vrm?.humanoid) throw new Error("不是有效的 VRM 人物（缺少人形骨定义）");
  const meta = summarizeMeta(vrm);
  const scene = vrm.scene;
  // 不跑 vrm.update()，规范化代理骨用不上；留着会被存档导出成多余节点。
  scene.remove(vrm.humanoid.normalizedHumanBonesRoot);
  for (const [name, bone] of Object.entries(vrm.humanoid.humanBones)) {
    if (bone?.node) bone.node.userData.humanBone = name;
  }
  scene.traverse(node => {
    const mesh = node as THREE.Mesh;
    if (!mesh.isMesh) return;
    // MToon 描边是“同一几何、第二个材质组”：只留表面材质，描边随之消失。
    if (Array.isArray(mesh.material)) {
      mesh.material.slice(1).forEach(item => item.dispose());
      mesh.material = mesh.material[0]!;
    }
    mesh.material = toStandardMaterial(mesh.material);
    mesh.frustumCulled = false;
  });
  VRMUtils.combineSkeletons(scene);
  // combineSkeletons 只留有权重的骨；没权重的骨（如 Root）仍是 Bone，但存档 GLB 会把它导成普通节点，
  // 重开时动作路径校验因此拒绝整个场景。补回骨架（无权重，不影响蒙皮），保证存档往返。
  scene.updateMatrixWorld(true);
  const skeletons = new Set<THREE.Skeleton>();
  scene.traverse(node => { if ((node as THREE.SkinnedMesh).isSkinnedMesh) skeletons.add((node as THREE.SkinnedMesh).skeleton); });
  const joints = new Set([...skeletons].flatMap(skeleton => skeleton.bones));
  const loose: THREE.Bone[] = [];
  scene.traverse(node => { if ((node as THREE.Bone).isBone && !joints.has(node as THREE.Bone)) loose.push(node as THREE.Bone); });
  const first = skeletons.values().next().value;
  if (first && loose.length) {
    first.bones.push(...loose);
    first.boneInverses.push(...loose.map(bone => bone.matrixWorld.clone().invert()));
    first.boneTexture?.dispose(); first.boneTexture = null;
    first.init();
  }
  VRMUtils.rotateVRM0(vrm);
  scene.name = meta.name || "VRM 人物";
  scene.userData.vrmMeta = meta;
  scene.animations = gltf.animations;
  return { scene, meta };
}

/** 状态栏里给人看的许可提示：只陈述文件自带的许可信息，不替用户判断是否有权使用。 */
export function vrmLicenseNote(meta: VrmMetaSummary) {
  const parts = [`作者：${meta.authors || "未填"}`, `许可：${meta.license || "未填"}`];
  if (meta.onlyAuthor) parts.push("许可写明仅作者本人可用");
  if (meta.modificationProhibited) parts.push("许可禁止修改，不能套用体型");
  return `${parts.join("；")}。请确认你有权使用该模型。`;
}
