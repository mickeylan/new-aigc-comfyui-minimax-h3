// GLTFExporter 需要 FileReader，故在 jsdom 下测存档往返（用内置骨骼人物）。
import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { GLTFExporter } from 'three/addons/exporters/GLTFExporter.js';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { clonePosedContent } from '../posing/poseExport';
import { applyBonePose, serializeBonePose } from '../posing/bonePose';
import { primarySkinnedMesh, resolveHumanRig } from './humanRig';
import { humanAttachmentIds, wearHumanAttachment } from './humanAttachments';

describe('服装/道具剪影存档', () => {
  it('经 GLB 存档往返后剪影仍在，人物仍可识别、姿势可套回', async () => {
    const group = new THREE.Group();
    const person = createRiggedPerson('#fff'); group.add(person);
    wearHumanAttachment(person, 'robe'); wearHumanAttachment(person, 'saber');
    (person.getObjectByName('leftUpperArm') as THREE.Bone).rotation.z = 1;
    const pose = serializeBonePose(group)!;
    const scene = new THREE.Scene(); scene.add(clonePosedContent(group));
    const bytes = await new GLTFExporter().parseAsync(scene, { binary: true, onlyVisible: false }) as ArrayBuffer;
    const loaded = (await new GLTFLoader().parseAsync(bytes, '')).scene.children[0]!;
    expect(humanAttachmentIds(loaded).sort()).toEqual(['robe', 'saber']);
    expect(resolveHumanRig(loaded)?.kind).toBe('riggedPerson');
    expect(primarySkinnedMesh(loaded)!.userData.humanAttachment).toBeUndefined();
    expect(applyBonePose(loaded, pose)).toBe(true);
  });
});
