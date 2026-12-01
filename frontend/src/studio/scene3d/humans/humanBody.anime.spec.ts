// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { GLTFLoader } from 'three/examples/jsm/loaders/GLTFLoader.js';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { bakeBodyProfile, measureBodyProportions, type BodyProfile } from './humanBody';
import { loadStandardHuman, type StandardHumanId } from './standardHumans';

// 直接读仓库里的 MPFB GLB：动漫体型按模型实测求解，必须用真实网格验证。
const fromDisk = async (url: string) => {
  const bytes = readFileSync(fileURLToPath(url));
  return new GLTFLoader().parseAsync(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer, '');
};
const measure = async (id: StandardHumanId, profile?: BodyProfile) => {
  const root = await loadStandardHuman(id, fromDisk);
  if (profile) bakeBodyProfile(root, profile);
  return measureBodyProportions(root);
};

describe('动漫体型（接近即可，不追求精确）', () => {
  it.each(['male', 'female'] as StandardHumanId[])('%s：成年动漫约 6.5 头身、腿明显过半、窄肩，身高仍按档案', async id => {
    const real = await measure(id, { height: 1.7 });
    const anime = await measure(id, { height: 1.7, proportion: 'anime' });
    console.log(`[anime] ${id} real`, real, 'anime', anime);
    expect(anime.height).toBeCloseTo(1.7, 2);
    expect(anime.headsTall).toBeGreaterThan(6);
    expect(anime.headsTall).toBeLessThan(6.9);
    expect(anime.headsTall).toBeLessThan(real.headsTall - 0.4);
    expect(anime.legRatio).toBeGreaterThan(0.52);
    expect(anime.legRatio).toBeGreaterThan(real.legRatio + 0.02);
    expect(anime.shoulderRatio).toBeLessThan(real.shoulderRatio);
  });

  it('年龄段拉开差距：儿童头最大腿最短，少年介于儿童与成年之间', async () => {
    const child = await measure('female', { ageGroup: 'child', proportion: 'anime' });
    const teen = await measure('female', { ageGroup: 'teen', proportion: 'anime' });
    const adult = await measure('female', { ageGroup: 'adult', proportion: 'anime' });
    console.log('[anime] child', child, 'teen', teen, 'adult', adult);
    expect(child.headsTall).toBeLessThan(5.6);
    expect(child.headsTall).toBeLessThan(teen.headsTall);
    expect(teen.headsTall).toBeLessThan(adult.headsTall);
    expect(child.legRatio).toBeLessThan(adult.legRatio);
  });

  it('内置简易人物也能套动漫体型（头更大、腿更长）', () => {
    const real = createRiggedPerson('#fff'), anime = createRiggedPerson('#fff');
    bakeBodyProfile(real, { height: 1.7 });
    bakeBodyProfile(anime, { height: 1.7, proportion: 'anime' });
    const r = measureBodyProportions(real), a = measureBodyProportions(anime);
    console.log('[anime] riggedPerson real', r, 'anime', a);
    expect(a.headsTall).toBeLessThan(r.headsTall);
    expect(a.legRatio).toBeGreaterThan(r.legRatio);
  });
});
