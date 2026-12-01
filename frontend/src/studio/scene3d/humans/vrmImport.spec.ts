// @vitest-environment node
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import * as THREE from 'three';
import { resolveHumanRig, primarySkinnedMesh } from './humanRig';
import { bakeBodyProfile } from './humanBody';
import { applyHandPreset, applySinglePreset, hasFingers } from './humanPose';
import { parseVrm, vrmLicenseNote } from './vrmImport';

// 没有可入库的 VRM 样本：把仓库里的 MPFB GLB 改写成 VRM（只改 JSON 段，网格与骨架原样），
// 走真实的 @pixiv/three-vrm 加载路径。
const mpfbToVrm = { pelvis: 'hips', spine_01: 'spine', spine_02: 'chest', spine_03: 'upperChest', neck_01: 'neck', head: 'head' } as Record<string, string>;
for (const [s, side] of [['l', 'left'], ['r', 'right']]) {
  Object.assign(mpfbToVrm, {
    [`clavicle_${s}`]: `${side}Shoulder`, [`upperarm_${s}`]: `${side}UpperArm`, [`lowerarm_${s}`]: `${side}LowerArm`, [`hand_${s}`]: `${side}Hand`,
    [`thigh_${s}`]: `${side}UpperLeg`, [`calf_${s}`]: `${side}LowerLeg`, [`foot_${s}`]: `${side}Foot`, [`ball_${s}`]: `${side}Toes`,
    [`thumb_01_${s}`]: `${side}ThumbMetacarpal`, [`thumb_02_${s}`]: `${side}ThumbProximal`, [`thumb_03_${s}`]: `${side}ThumbDistal`,
  });
  for (const [f, vf] of [['index', 'Index'], ['middle', 'Middle'], ['ring', 'Ring'], ['pinky', 'Little']]) {
    Object.assign(mpfbToVrm, { [`${f}_01_${s}`]: `${side}${vf}Proximal`, [`${f}_02_${s}`]: `${side}${vf}Intermediate`, [`${f}_03_${s}`]: `${side}${vf}Distal` });
  }
}

function makeVrm(version: '0' | '1', meta: Record<string, unknown> = {}) {
  const glb = readFileSync(fileURLToPath(new URL('./assets/mpfb-male.glb', import.meta.url)));
  const jsonLength = glb.readUInt32LE(12);
  const json = JSON.parse(glb.subarray(20, 20 + jsonLength).toString('utf8'));
  const rest = glb.subarray(20 + jsonLength);
  const nodes: { name: string }[] = json.nodes;
  const bones = nodes.flatMap((node, index) => mpfbToVrm[node.name] ? [[mpfbToVrm[node.name]!, index] as const] : []);
  json.extensionsUsed = [...(json.extensionsUsed ?? []), version === '1' ? 'VRMC_vrm' : 'VRM'];
  json.extensions = json.extensions ?? {};
  if (version === '1') {
    json.extensions.VRMC_vrm = {
      specVersion: '1.0',
      meta: { name: '测试人物', authors: ['作者甲'], licenseUrl: 'https://vrm.dev/licenses/1.0/', avatarPermission: 'onlyAuthor', commercialUsage: 'personalNonProfit', modification: 'prohibited', ...meta },
      humanoid: { humanBones: Object.fromEntries(bones.map(([name, node]) => [name, { node }])) },
    };
  } else {
    json.extensions.VRM = {
      exporterVersion: 'test', specVersion: '0.0',
      meta: { title: '旧版人物', author: '作者乙', licenseName: 'CC0', allowedUserName: 'Everyone', ...meta },
      // VRM0 拇指三节叫 Proximal/Intermediate/Distal（对应 VRM1 的 Metacarpal/Proximal/Distal）。
      humanoid: { humanBones: bones.map(([bone, node]) => ({ bone: bone.replace('ThumbProximal', 'ThumbIntermediate').replace('ThumbMetacarpal', 'ThumbProximal'), node })) },
    };
  }
  let text = JSON.stringify(json);
  while (Buffer.byteLength(text) % 4) text += ' ';
  const chunk = Buffer.from(text);
  const header = Buffer.alloc(20);
  header.writeUInt32LE(0x46546c67, 0); header.writeUInt32LE(2, 4); header.writeUInt32LE(20 + chunk.length + rest.length, 8);
  header.writeUInt32LE(chunk.length, 12); header.writeUInt32LE(0x4e4f534a, 16);
  const out = Buffer.concat([header, chunk, rest]);
  return out.buffer.slice(out.byteOffset, out.byteOffset + out.byteLength) as ArrayBuffer;
}

const at = (root: THREE.Object3D, name: string) => resolveHumanRig(root)!.bones.get(name as never)!.getWorldPosition(new THREE.Vector3());

describe('VRM 导入', () => {
  it('VRM 1.0：人形骨映射到规范骨名，去掉规范化代理骨，并读出文件自带许可', async () => {
    const { scene, meta } = await parseVrm(makeVrm('1'));
    scene.updateMatrixWorld(true);
    const rig = resolveHumanRig(scene)!;
    expect(rig.kind).toBe('vrm');
    expect(hasFingers(rig)).toBe(true);
    expect(rig.bones.get('leftThumb1')!.name).toBe('thumb_01_l');
    expect(rig.bones.get('leftPinky3')!.name).toBe('pinky_03_l');
    expect(scene.getObjectByName('Normalized_pelvis') ?? null).toBeNull();
    expect(scene.name).toBe('测试人物');
    expect(meta).toMatchObject({ version: '1', authors: '作者甲', onlyAuthor: true, modificationProhibited: true });
    expect(vrmLicenseNote(meta)).toMatch(/仅作者本人可用.*禁止修改/);
    // 包进场景分组后仍按文件许可拒绝改体型。
    const group = new THREE.Group(); group.add(scene);
    expect(() => bakeBodyProfile(group, { height: 1.8 })).toThrow(/禁止修改/);
    // 面朝 +Z、左手在 +X：与标准人体同一角色坐标系，预设与双人工具可直接用。
    expect(at(scene, 'leftToe').z).toBeGreaterThan(at(scene, 'leftFoot').z);
    expect(at(scene, 'leftHand').x).toBeGreaterThan(0);
  });

  it('骨名标记随场景克隆保留；可套体型、预设与手型', async () => {
    const { scene } = await parseVrm(makeVrm('1', { modification: 'allowModification' }));
    const copy = scene.clone(true);
    expect(resolveHumanRig(copy)?.kind).toBe('vrm');
    bakeBodyProfile(scene, { height: 1.6, ageGroup: 'teen' });
    scene.updateMatrixWorld(true);
    expect(new THREE.Box3().setFromObject(scene).getSize(new THREE.Vector3()).y).toBeCloseTo(1.6, 2);
    const rig = resolveHumanRig(scene)!;
    applySinglePreset(rig, 'kneel');
    applyHandPreset(rig, 'right', 'fist');
    expect(primarySkinnedMesh(scene)!.skeleton.bones.length).toBeGreaterThan(50);
  });

  it('无权重骨也留在骨架里：存档 GLB 不会把它们导成普通节点，重开不被动作路径校验拒绝', async () => {
    const { scene } = await parseVrm(makeVrm('1', { modification: 'allowModification' }));
    const joints = new Set(primarySkinnedMesh(scene)!.skeleton.bones);
    const loose: string[] = [];
    scene.traverse(node => { if ((node as THREE.Bone).isBone && !joints.has(node as THREE.Bone)) loose.push(node.name); });
    expect(loose).toEqual([]);
  });

  it('VRM 0.x：转半圈，拇指三节按 0.x 命名映射', async () => {
    const { scene, meta } = await parseVrm(makeVrm('0'));
    expect(meta).toMatchObject({ version: '0', name: '旧版人物', authors: '作者乙', license: 'CC0', onlyAuthor: false });
    expect(scene.rotation.y).toBeCloseTo(Math.PI);
    const rig = resolveHumanRig(scene)!;
    expect(rig.bones.get('leftThumb1')!.name).toBe('thumb_01_l');
    expect(rig.bones.get('leftThumb3')!.name).toBe('thumb_03_l');
  });

  it('普通 GLB 不是 VRM，明确报错', async () => {
    const glb = readFileSync(fileURLToPath(new URL('./assets/mpfb-male.glb', import.meta.url)));
    await expect(parseVrm(glb.buffer.slice(glb.byteOffset, glb.byteOffset + glb.byteLength) as ArrayBuffer)).rejects.toThrow(/VRM/);
  });
});
