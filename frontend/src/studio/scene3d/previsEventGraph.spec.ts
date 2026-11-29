import * as THREE from 'three';
import { expect, it } from 'vitest';
import { samplingOrder, sessionEvents, setSessionEvents, type PrevisEvent } from './previsEvents';
import { parseEventSidecar, serializeEventSidecar, validateSidecarEvents } from './previsEventSidecar';
const base = { offset: [0, 0, 0], rotation: [0, 0, 0], scale: 1, velocity: [0, 0, 0] } as const;
const attach = (over: Partial<PrevisEvent>): PrevisEvent => ({ ...base, kind: 'attach', objectId: 'sword', targetId: 'actor', bone: 'hand', start: 0, end: 1, ...over }) as PrevisEvent;
const scatter = (over: Partial<PrevisEvent>): PrevisEvent => ({ ...base, kind: 'scatter', objectId: 'sword', start: 1, end: 2, ...over }) as PrevisEvent;
const fire = (over: Partial<PrevisEvent>): PrevisEvent => ({ ...base, kind: 'fire', objectId: 'torch', start: 0, end: 1, ...over }) as PrevisEvent;
const scene = () => new THREE.Scene();
it('orders explicit dependencies even without overlapping intervals', () => {
  // No time overlap at all: only the authored ids can order these two attaches.
  const events = [attach({ id: 'child', objectId: 'sword', targetId: 'shield', bone: 'grip', start: 2, end: 3, dependsOn: ['parent'] }),
    attach({ id: 'parent', objectId: 'shield', targetId: 'actor', bone: 'hand', start: 0, end: 1 })];
  expect(samplingOrder(events)).toEqual([1, 0]);
  const target = scene(); setSessionEvents(target, events);
  expect(sessionEvents(target).map(event => event.id)).toEqual(['child', 'parent']);
});
it('keeps the inferred parent-first order when no ids are authored', () => {
  const events = [attach({ objectId: 'sword', targetId: 'shield', bone: 'grip' }), attach({ objectId: 'shield', targetId: 'actor', bone: 'hand' })];
  expect(samplingOrder(events)).toEqual([1, 0]);
});
it('rejects unknown ids, self references, duplicates, over-long lists and backward phases', () => {
  expect(() => setSessionEvents(scene(), [attach({ id: 'a' }), attach({ id: 'b', targetId: 'x', dependsOn: ['missing'] })])).toThrow('不存在的事件ID');
  expect(() => setSessionEvents(scene(), [attach({ id: 'a', dependsOn: ['a'] })])).toThrow('不能指向自身');
  expect(() => setSessionEvents(scene(), [attach({ id: 'a' }), scatter({ id: 'a' })])).toThrow('事件ID重复');
  expect(() => setSessionEvents(scene(), [attach({ id: 'a', dependsOn: Array.from({ length: 9 }, () => 'a') })])).toThrow('最多8个事件ID');
  expect(() => setSessionEvents(scene(), [attach({ id: 'a', dependsOn: ['f'] }), fire({ id: 'f' })])).toThrow('反向阶段依赖');
  expect(() => setSessionEvents(scene(), [attach({ id: '' })])).toThrow('1–64字符');
});
it('rejects explicit dependency cycles and leaves the previous session untouched', () => {
  const target = scene(), events = [attach({ id: 'a', objectId: 'p', targetId: 'q', start: 0, end: 1, dependsOn: ['b'] }), attach({ id: 'b', objectId: 'q', targetId: 'p', start: 2, end: 3, dependsOn: ['a'] })];
  expect(() => setSessionEvents(target, events)).toThrow('循环依赖');
  expect(sessionEvents(target)).toEqual([]);
});
it('honours a forward dependency from an effect to a scatter', () => {
  const events = [fire({ id: 'f', dependsOn: ['s'] }), scatter({ id: 's', objectId: 'torch' })];
  // Scatter is always sampled before effects, so a forward edge needs no extra reordering.
  expect(samplingOrder(events)).toEqual([1, 0]);
  expect(() => setSessionEvents(scene(), events)).not.toThrow();
});
it('keeps ids and dependencies through the strict sidecar and rejects bad ones there', () => {
  const events = [attach({ id: 'parent' }), scatter({ id: 'fly', dependsOn: ['parent'] })];
  const parsed = parseEventSidecar(serializeEventSidecar('source', events), 'source');
  expect(parsed.events).toEqual(events);
  expect(validateSidecarEvents(events)).toEqual(events);
  expect(() => validateSidecarEvents([{ ...events[0], dependsOn: 'parent' }])).toThrow('依赖字段无效');
  expect(() => validateSidecarEvents([{ ...events[0], unknown: 1 }])).toThrow('未知字段');
});