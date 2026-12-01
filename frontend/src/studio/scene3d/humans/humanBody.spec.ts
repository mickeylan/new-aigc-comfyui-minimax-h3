import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { bakeBodyProfile, bodyBakeFactors, bodyProfileFromCharacter } from './humanBody';
import { resolveHumanRig } from './humanRig';

function meshHeight(root: THREE.Object3D) {
  root.updateMatrixWorld(true);
  const box = new THREE.Box3();
  root.traverse(node => { const mesh = node as THREE.SkinnedMesh; if (mesh.isSkinnedMesh) { mesh.geometry.computeBoundingBox(); box.union(mesh.geometry.boundingBox!.clone()); } });
  return box;
}
const world = (root: THREE.Object3D, name: string) => { root.updateMatrixWorld(true); return root.getObjectByName(name)!.getWorldPosition(new THREE.Vector3()); };

describe('humanBody 体型烘焙', () => {
  it('档案转换：角色未设比例时用项目默认', () => {
    expect(bodyProfileFromCharacter({ body_height: 1.6, body_build: 'slim' }, 'anime')).toEqual({ height: 1.6, build: 'slim', ageGroup: '', proportion: 'anime' });
    expect(bodyProfileFromCharacter({ body_height: 0 }).height).toBeUndefined();
    expect(bodyBakeFactors({ ageGroup: 'child' }).targetHeight).toBe(1.2);
    expect(bodyBakeFactors({ proportion: 'anime' }).leg).toBeGreaterThan(1);
  });

  it('按目标身高烘焙，脚底贴地，对象缩放保持 1', () => {
    const tall = createRiggedPerson('#fff');
    const short = createRiggedPerson('#fff');
    expect(bakeBodyProfile(tall, { height: 1.9, build: 'strong' })).toBe(1.9);
    bakeBodyProfile(short, { height: 1.5, build: 'slim' });
    const a = meshHeight(tall), b = meshHeight(short);
    expect(a.max.y - a.min.y).toBeCloseTo(1.9, 2);
    expect(b.max.y - b.min.y).toBeCloseTo(1.5, 2);
    expect(a.min.y).toBeCloseTo(0, 3);
    expect(tall.scale.toArray()).toEqual([1, 1, 1]);
    // 壮比瘦更宽（按身高归一后比较）。
    expect((a.max.x - a.min.x) / 1.9).toBeGreaterThan((b.max.x - b.min.x) / 1.5);
    // 关节随网格移动：头顶骨仍在网格内，髋高按身高变化。
    expect(world(tall, 'hips').y).toBeGreaterThan(world(short, 'hips').y);
    expect(world(tall, 'headTip').y).toBeLessThanOrEqual(1.9 + 1e-3);
    expect(resolveHumanRig(tall)).not.toBeNull();
  });

  it('动漫比例：头身比更大、腿更长', () => {
    const real = createRiggedPerson('#fff'), anime = createRiggedPerson('#fff');
    bakeBodyProfile(real, { height: 1.7, proportion: 'realistic' });
    bakeBodyProfile(anime, { height: 1.7, proportion: 'anime' });
    const headSize = (r: THREE.Object3D) => world(r, 'headTip').y - world(r, 'neck').y;
    const legLength = (r: THREE.Object3D) => world(r, 'leftThigh').y - world(r, 'leftFoot').y;
    expect(headSize(anime)).toBeGreaterThan(headSize(real));
    expect(legLength(anime) / 1.7).toBeGreaterThan(legLength(real) / 1.7);
  });

  it('蒙皮在烘焙后仍跟随骨骼：抬臂后手部顶点移动', () => {
    const person = createRiggedPerson('#fff');
    bakeBodyProfile(person, { height: 1.8 });
    const mesh = person.getObjectByName('riggedPersonBody') as THREE.SkinnedMesh;
    const before = new THREE.Box3().setFromObject(mesh, true);
    (person.getObjectByName('leftUpperArm') as THREE.Bone).rotation.z = Math.PI / 2;
    person.updateMatrixWorld(true);
    const after = new THREE.Box3().setFromObject(mesh, true);
    expect(after.max.x).toBeGreaterThan(before.max.x + 0.3);
  });

  it('人物已被移动、转向、摆过姿势时烘焙结果与原地烘焙一致', () => {
    const home = createRiggedPerson('#fff');
    bakeBodyProfile(home, { height: 1.6, build: 'heavy' });
    const scene = new THREE.Scene(), wrapper = new THREE.Group(), moved = createRiggedPerson('#fff');
    wrapper.add(moved); scene.add(wrapper);
    wrapper.position.set(3, 0.5, -2); wrapper.rotation.y = 1.1;
    (moved.getObjectByName('rightForeArm') as THREE.Bone).rotation.x = 0.8;
    bakeBodyProfile(moved, { height: 1.6, build: 'heavy' });
    const local = (root: THREE.Object3D, name: string) => { root.updateMatrixWorld(true); return root.worldToLocal(root.getObjectByName(name)!.getWorldPosition(new THREE.Vector3())); };
    for (const name of ['hips', 'head', 'rightHand', 'leftFoot']) expect(local(moved, name).distanceTo(local(home, name))).toBeLessThan(1e-4);
    const box = new THREE.Box3().setFromObject(moved, true);
    expect(box.max.y - box.min.y).toBeCloseTo(1.6, 2);
    expect(box.min.y).toBeCloseTo(0.5, 3);
  });

  it('烘焙克隆副本不影响原件（共用 boneInverses 数组的情况）', async () => {
    const { clone } = await import('three/addons/utils/SkeletonUtils.js');
    const original = createRiggedPerson('#fff');
    const copy = clone(original);
    const before = (original.getObjectByName('riggedPersonBody') as THREE.SkinnedMesh).skeleton.boneInverses.map(m => m.toArray());
    bakeBodyProfile(copy, { height: 1.4 });
    expect((original.getObjectByName('riggedPersonBody') as THREE.SkinnedMesh).skeleton.boneInverses.map(m => m.toArray())).toEqual(before);
    expect(meshHeight(original).max.y).toBeCloseTo(1.75, 2);
    expect(meshHeight(copy).max.y).toBeCloseTo(1.4, 2);
  });

  it('同一人物重复烘焙被拒绝，非人体模型被拒绝', () => {
    const person = createRiggedPerson('#fff');
    bakeBodyProfile(person, { height: 1.7 });
    expect(() => bakeBodyProfile(person, { height: 1.8 })).toThrow('已应用过');
    expect(() => bakeBodyProfile(new THREE.Group(), {})).toThrow('人体骨架');
  });

  it('髋部位移动画随身高缩放', () => {
    const person = createRiggedPerson('#fff');
    const walk = person.animations.find(c => c.name === 'Walk')!;
    const before = walk.tracks.find(t => t.name === 'hips.position')!.values[1]!;
    bakeBodyProfile(person, { height: 1.4 });
    const after = person.animations.find(c => c.name === 'Walk')!.tracks.find(t => t.name === 'hips.position')!.values[1]!;
    expect(after).toBeLessThan(before);
  });
});
