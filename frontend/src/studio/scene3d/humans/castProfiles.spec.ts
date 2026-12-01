import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { GLTFExporter } from 'three/addons/exporters/GLTFExporter.js';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { clonePosedContent } from '../posing/poseExport';
import { markAnimationArchivePaths, restoreAnimationClips, saveAnimationClips } from '../animationPreview';
import { applyBonePose, serializeBonePose } from '../posing/bonePose';
import { bakeCastAdditions, castProfilesFromProject } from './castProfiles';
import { resolveHumanRig } from './humanRig';

const height = (root: THREE.Object3D) => { root.updateMatrixWorld(true); const box = new THREE.Box3().setFromObject(root, true); return box.max.y - box.min.y; };

describe('castProfiles 角色体型落到白模', () => {
  const reply = { project: { body_proportion: 'anime' }, characters: [
    { name: ' 林冲 ', body_height: 1.88, body_build: 'strong' },
    { name: '小童', body_age_group: 'child' },
    { name: '路人' },
  ] };

  it('解析项目角色：项目默认比例兜底，空档案标记出来', () => {
    const cast = castProfilesFromProject(reply);
    expect(cast.map(c => c.name)).toEqual(['林冲', '小童', '路人']);
    expect(cast[0]!.profile).toEqual({ height: 1.88, build: 'strong', ageGroup: '', proportion: 'anime' });
    expect(cast[2]!.hasProfile).toBe(false);
    expect(castProfilesFromProject({})).toEqual([]);
  });

  it('只给绑定了同名角色的人体新增对象烘焙，其余写进跳过报告', () => {
    const cast = castProfilesFromProject(reply);
    const additions = [
      { id: 'a', object: createRiggedPerson('#fff') },
      { id: 'b', object: createRiggedPerson('#fff') },
      { id: 'c', object: new THREE.Group() },
      { id: 'd', object: createRiggedPerson('#fff') },
    ];
    const report = bakeCastAdditions(additions, [
      { character: '林冲', object_id: 'a' }, { character: '小童', object_id: 'b' },
      { character: '路人', object_id: 'c' }, { character: '鲁智深', object_id: 'd' },
      { character: '林冲', object_id: 'existing' },
    ], cast);
    expect(report.applied).toEqual(['林冲', '小童']);
    expect(report.skipped).toEqual(['路人（不是可识别的人体骨架）', '鲁智深（项目里没有同名角色）']);
    expect(height(additions[0]!.object)).toBeCloseTo(1.88, 1);
    expect(height(additions[1]!.object)).toBeCloseTo(1.2, 1);
    expect(height(additions[3]!.object)).toBeCloseTo(1.75, 1);
    expect(additions[0]!.object.userData.bodyProfile.character).toBe('林冲');
  });

  it('烘焙后的体型、摆姿与髋部动画经 GLB 存档往返仍保留', async () => {
    const group = new THREE.Group();
    const person = createRiggedPerson('#fff'); group.add(person);
    bakeCastAdditions([{ id: 'x', object: person }], [{ character: '林冲', object_id: 'x' }], castProfilesFromProject(reply));
    group.animations = person.animations;
    (person.getObjectByName('leftUpperArm') as THREE.Bone).rotation.z = 1;
    const pose = serializeBonePose(group)!;
    const clips = saveAnimationClips(group);
    const exported = clonePosedContent(group); markAnimationArchivePaths(exported);
    const scene = new THREE.Scene(); scene.add(exported);
    const bytes = await new GLTFExporter().parseAsync(scene, { binary: true, onlyVisible: false }) as ArrayBuffer;
    const loaded = (await new GLTFLoader().parseAsync(bytes, '')).scene.children[0]!;
    loaded.animations = restoreAnimationClips(loaded, clips);
    expect(saveAnimationClips(loaded)).toEqual(clips);
    expect(applyBonePose(loaded, pose)).toBe(true);
    expect(resolveHumanRig(loaded)).not.toBeNull();
    expect(height(loaded)).toBeCloseTo(height(group), 2);
  });
});
