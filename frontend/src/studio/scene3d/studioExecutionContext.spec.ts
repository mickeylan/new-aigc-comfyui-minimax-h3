import { describe, expect, it } from 'vitest';
import { AnimationClip, Object3D, VectorKeyframeTrack, InterpolateDiscrete, AdditiveAnimationBlendMode } from 'three';
import { captureStudioExecutionContext } from './studioExecutionContext';
import { catalogAssets } from './toonflow/assetCatalog';

describe('actual editor execution directory', () => {
  it.each(['value', 'time', 'binding', 'interpolation', 'blend'])('invalidates same-identity clips after an in-place %s edit without exposing tracks', async kind => {
    const object = new Object3D();
    const track = new VectorKeyframeTrack('hips.position', [0, 1, 2], [0, 0, 0, 0, 1, 0, 0, 0, 0]);
    const clip = new AnimationClip('authored', 2, [track]); object.animations = [clip];
    const entries = [{ id: 'a', name: 'a', object }];
    const before = await captureStudioExecutionContext(entries);
    const stable = await captureStudioExecutionContext(entries); expect(stable.revision).toBe(before.revision);
    if (kind === 'value') track.values[4] = 2;
    if (kind === 'time') track.times[1] = .5;
    if (kind === 'binding') track.name = 'chest.position';
    if (kind === 'interpolation') track.setInterpolation(InterpolateDiscrete);
    if (kind === 'blend') clip.blendMode = AdditiveAnimationBlendMode;
    const pending = captureStudioExecutionContext(entries);
    const changed = await pending;
    expect(changed.revision).not.toBe(before.revision);
    expect(changed.assets).toEqual(before.assets); expect(changed.objects).toEqual(before.objects);
    expect(JSON.stringify(changed)).not.toContain('tracks');
    expect(object.animations[0]).toBe(clip);
  });
  it('freezes clip contents before the first await rather than hashing later edits', async () => {
    const object = new Object3D(); const track = new VectorKeyframeTrack('hips.position', [0, 2], [0, 0, 0, 0, 1, 0]);
    object.animations = [new AnimationClip('authored', 2, [track])];
    const entries = [{ id: 'a', name: 'a', object }]; const before = await captureStudioExecutionContext(entries);
    const pending = captureStudioExecutionContext(entries); track.values[4] = 9;
    expect((await pending).revision).toBe(before.revision);
    expect((await captureStudioExecutionContext(entries)).revision).not.toBe(before.revision);
  });
  it('includes the complete real catalog without silently truncating to a keyword template', async () => {
    const context = await captureStudioExecutionContext([]);
    expect(context.assets.map(asset => asset.id)).toEqual(catalogAssets.map(asset => `catalog:${asset.id}`));
    expect(context.assets.length).toBeGreaterThan(10000);
    expect(context.objects).toEqual([]);
    expect(context.assets.every(asset => asset.clips.length === 0)).toBe(true);
    expect(context.revision).toMatch(/^[a-f0-9]{64}$/);
  });
  it('copies actual transforms and attached clips, excluding hidden/locked/splat objects from executable targets', async () => {
    const actor = new Object3D(); actor.position.set(1, 2, 3); actor.animations = [new AnimationClip('walk', 2, [])];
    const hidden = new Object3D(); hidden.visible = false;
    const entries = [{ id: 'actor', name: '真实演员', object: actor }, { id: 'hidden', name: '隐藏', object: hidden }, { id: 'locked', name: '锁定', object: new Object3D(), locked: true }, { id: 'splat', name: '泼溅', object: new Object3D(), splat: {} }];
    const promise = captureStudioExecutionContext(entries); actor.position.x = 99;
    const context = await promise;
    expect(context.objects).toHaveLength(1);
    expect(context.objects[0].position).toEqual([1, 2, 3]);
    const asset = context.assets.find(asset => asset.id === 'object:actor')!;
    expect(asset.clips).toEqual([{ id: `0:${actor.animations[0].uuid}`, name: 'walk', duration: 2 }]);
    const newer = await captureStudioExecutionContext(entries);
    expect(newer.revision).not.toBe(context.revision);
    expect(actor.animations).toHaveLength(1);
  });
  it('invalidates revision on visibility, locking and clip changes and rejects duplicate object identities', async () => {
    const object = new Object3D(); const entry = { id: 'a', name: 'a', object, locked: false };
    const first = await captureStudioExecutionContext([entry]);
    entry.locked = true; const locked = await captureStudioExecutionContext([entry]); expect(locked.revision).not.toBe(first.revision);
    entry.locked = false; object.visible = false; expect((await captureStudioExecutionContext([entry])).revision).not.toBe(first.revision);
    object.visible = true; object.animations.push(new AnimationClip('run', 1, [])); expect((await captureStudioExecutionContext([entry])).revision).not.toBe(first.revision);
    await expect(captureStudioExecutionContext([entry, entry])).rejects.toThrow(/重复/);
  });
});
