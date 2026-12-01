import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { boundCharacter, clayCastMaterials, clayCastPalette, clayCastPrompt } from './clayPalette';

const person = (character?: string) => {
  const object = new THREE.Group();
  const body = new THREE.Group(); object.add(body);
  if (character) body.userData.bodyProfile = { character };
  return object;
};

describe('白模按角色分色', () => {
  it('只给可见且已绑定角色的人物上色，同名同色，未绑定的不猜', () => {
    const base = new THREE.MeshStandardMaterial({ color: 0xffffff, roughness: 0.95 });
    const hidden = person('隐身'); hidden.visible = false;
    const entries = [
      { id: 'a', object: person('林冲') }, { id: 'b', object: person() }, { id: 'c', object: person('鲁智深') },
      { id: 'd', object: person('林冲') }, { id: 'e', object: hidden },
    ];
    const result = clayCastMaterials(entries, base);
    expect(result.cast).toEqual([{ character: '林冲', ...clayCastPalette[0] }, { character: '鲁智深', ...clayCastPalette[1] }]);
    expect(result.materials.get('a')).toBe(result.materials.get('d'));
    expect(result.materials.has('b')).toBe(false); expect(result.materials.has('e')).toBe(false);
    const red = result.materials.get('a') as THREE.MeshStandardMaterial;
    expect(red.color.getHexString()).toBe('e53935'); expect(red.roughness).toBe(0.95);
    expect(base.color.getHexString()).toBe('ffffff');
    expect(boundCharacter(entries[1]!.object)).toBeNull();
    result.dispose();
  });

  it('超出调色板的角色保持白色并如实列出', () => {
    const entries = Array.from({ length: clayCastPalette.length + 2 }, (_, i) => ({ id: String(i), object: person(`角色${i}`) }));
    const result = clayCastMaterials(entries, new THREE.MeshStandardMaterial());
    expect(result.cast).toHaveLength(clayCastPalette.length);
    expect(result.overflow).toEqual([`角色${clayCastPalette.length}`, `角色${clayCastPalette.length + 1}`]);
    expect(result.materials.has(String(clayCastPalette.length))).toBe(false);
  });

  it('颜色对照说明按模板语法编号，只写人工指定的参考图，并声明颜色不是服装色', () => {
    const cast = [{ character: '林冲', ...clayCastPalette[0] }, { character: '鲁智深', ...clayCastPalette[1] }];
    expect(clayCastPrompt(cast, '<Picture N>', { 林冲: 2 })).toBe('<Picture 1>是白模结构图，人物用颜色区分：红色人物是「林冲」（外貌参照<Picture 2>）；蓝色人物是「鲁智深」。白模颜色只用于区分人物，不代表服装、肤色或画面色调。');
    expect(clayCastPrompt(cast.slice(0, 1), '<imageN>')).toBe('<image1>是白模结构图，人物用颜色区分：红色人物是「林冲」。白模颜色只用于区分人物，不代表服装、肤色或画面色调。');
  });
});
