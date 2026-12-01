import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { canonicalChild, canonicalFromVrmBone, mirrorCanonical, primarySkinnedMesh, resolveHumanRig } from './humanRig';

function chain(names: [string, string | null][]) {
  const root = new THREE.Group();
  const made = new Map<string, THREE.Bone>();
  for (const [name, parent] of names) {
    const bone = new THREE.Bone(); bone.name = name; bone.position.set(0, 0.1, 0);
    (parent ? made.get(parent)! : root).add(bone); made.set(name, bone);
  }
  return root;
}

describe('humanRig 骨骼映射', () => {
  it('内置骨骼人物映射到规范骨名', () => {
    const person = createRiggedPerson('#ffffff');
    const rig = resolveHumanRig(person)!;
    expect(rig).not.toBeNull();
    expect(rig.kind).toBe('riggedPerson');
    expect(rig.bones.get('leftForeArm')!.name).toBe('leftForeArm');
    expect(rig.bones.get('rightShin')!.name).toBe('rightShin');
    expect(canonicalChild(rig, 'leftShin')!.name).toBe('leftFoot');
    expect(primarySkinnedMesh(person)!.name).toBe('riggedPersonBody');
  });

  it('MPFB game_engine 与 Mixamo 骨名都能解析', () => {
    const mpfb = [['Root', null], ['pelvis', 'Root'], ['spine_01', 'pelvis'], ['spine_02', 'spine_01'], ['spine_03', 'spine_02'], ['neck_01', 'spine_03'], ['head', 'neck_01']] as [string, string | null][];
    for (const s of ['l', 'r']) mpfb.push([`clavicle_${s}`, 'spine_03'], [`upperarm_${s}`, `clavicle_${s}`], [`lowerarm_${s}`, `upperarm_${s}`], [`hand_${s}`, `lowerarm_${s}`], [`index_01_${s}`, `hand_${s}`], [`thigh_${s}`, 'pelvis'], [`calf_${s}`, `thigh_${s}`], [`foot_${s}`, `calf_${s}`], [`ball_${s}`, `foot_${s}`]);
    const a = resolveHumanRig(chain(mpfb))!;
    expect(a.kind).toBe('mpfb');
    expect(a.bones.get('chest')!.name).toBe('spine_02');
    expect(a.bones.get('rightShin')!.name).toBe('calf_r');
    expect(a.bones.get('leftIndex1')!.name).toBe('index_01_l');

    const mixamo = [['mixamorig:Hips', null], ['mixamorig:Spine', 'mixamorig:Hips'], ['mixamorig:Neck', 'mixamorig:Spine'], ['mixamorig:Head', 'mixamorig:Neck']] as [string, string | null][];
    for (const s of ['Left', 'Right']) mixamo.push([`mixamorig:${s}Arm`, 'mixamorig:Spine'], [`mixamorig:${s}ForeArm`, `mixamorig:${s}Arm`], [`mixamorig:${s}Hand`, `mixamorig:${s}ForeArm`], [`mixamorig:${s}UpLeg`, 'mixamorig:Hips'], [`mixamorig:${s}Leg`, `mixamorig:${s}UpLeg`], [`mixamorig:${s}Foot`, `mixamorig:${s}Leg`]);
    const b = resolveHumanRig(chain(mixamo))!;
    expect(b.kind).toBe('mixamo');
    expect(b.bones.get('leftThigh')!.name).toBe('mixamorig:LeftUpLeg');
  });

  it('缺骨或链断开时拒绝解析', () => {
    expect(resolveHumanRig(new THREE.Group())).toBeNull();
    const broken = [['hips', null], ['spine', 'hips'], ['head', 'spine']] as [string, string | null][];
    for (const s of ['left', 'right']) broken.push([`${s}UpperArm`, 'spine'], [`${s}ForeArm`, 'spine'], [`${s}Hand`, `${s}ForeArm`], [`${s}Thigh`, 'hips'], [`${s}Shin`, `${s}Thigh`], [`${s}Foot`, `${s}Shin`]);
    expect(resolveHumanRig(chain(broken))).toBeNull();
  });

  it('VRM 人形骨名与左右镜像', () => {
    expect(canonicalFromVrmBone('leftLowerArm')).toBe('leftForeArm');
    expect(canonicalFromVrmBone('rightLittleDistal')).toBe('rightPinky3');
    expect(canonicalFromVrmBone('leftThumbMetacarpal')).toBe('leftThumb1');
    expect(canonicalFromVrmBone('jaw')).toBeNull();
    expect(mirrorCanonical('leftHand')).toBe('rightHand');
    expect(mirrorCanonical('head')).toBe('head');
  });
});
