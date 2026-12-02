import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import HumanPosePanel from './HumanPosePanel';

let host: HTMLDivElement, root: Root | undefined;
afterEach(async () => { if (root) await act(async () => root!.unmount()); root = undefined; host?.remove(); });
async function render(props: Partial<React.ComponentProps<typeof HumanPosePanel>> = {}) {
  const handlers = { onSingle: vi.fn(), onMirror: vi.fn(), onLookAt: vi.fn(), onPinFeet: vi.fn(), onPair: vi.fn(), onContact: vi.fn() };
  host = document.createElement('div'); document.body.appendChild(host); root = createRoot(host);
  await act(async () => root!.render(<HumanPosePanel partners={[]} feetPinned={false} {...handlers} {...props} />));
  return handlers;
}
const button = (text: string) => [...host.querySelectorAll('button')].find(b => b.textContent === text)!;
async function choose(label: string, value: string) {
  await act(async () => {
    const el = host.querySelector<HTMLSelectElement>(`[aria-label="${label}"]`)!;
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!.call(el, value);
    el.dispatchEvent(new Event('change', { bubbles: true }));
  });
}

it('单人预设、镜像、看镜头、钉脚只发出意图', async () => {
  const f = await render();
  await act(async () => button('坐').click());
  await act(async () => button('左右镜像').click());
  await act(async () => button('看镜头').click());
  await act(async () => button('钉住双脚').click());
  expect(f.onSingle).toHaveBeenCalledWith('sit');
  expect(f.onMirror).toHaveBeenCalledTimes(1);
  expect(f.onLookAt).toHaveBeenCalledWith('camera');
  expect(f.onPinFeet).toHaveBeenCalledWith(true);
  expect(host.textContent).toContain('场景里还没有第二个可识别的人体');
});

it('角色体型：先读取，再按所选角色套用；已套用时只显示结果', async () => {
  const onLoadCast = vi.fn(), onApplyCast = vi.fn();
  await render({ onLoadCast, onApplyCast, cast: null });
  await act(async () => button('读取项目角色体型').click());
  expect(onLoadCast).toHaveBeenCalledTimes(1);
  await act(async () => root!.unmount()); host.remove(); root = undefined;
  await render({ onLoadCast, onApplyCast, cast: [{ name: '林冲', summary: '1.85米·壮' }, { name: '小童', summary: '儿童' }] });
  await choose('套用角色体型', '小童');
  await act(async () => button('套用体型').click());
  expect(onApplyCast).toHaveBeenCalledWith('小童');
  await act(async () => root!.unmount()); host.remove(); root = undefined;
  await render({ onApplyCast, cast: [], bakedCharacter: '林冲' });
  expect(host.textContent).toContain('已套用体型：林冲');
  expect(button('套用体型')).toBeUndefined();
});

it('手型：有手指才显示，按所选左右手发出意图', async () => {
  await render();
  expect(host.querySelector('[data-testid="human-hands"]')).toBeNull();
  await act(async () => root!.unmount()); host.remove(); root = undefined;
  const onHand = vi.fn();
  await render({ onHand });
  await act(async () => button('握拳').click());
  expect(onHand).toHaveBeenCalledWith('both', 'fist');
  await choose('手型左右', 'right');
  await act(async () => button('握剑').click());
  expect(onHand).toHaveBeenLastCalledWith('right', 'swordHold');
});

it('换成标准人体：只在给出回调时显示，并发出男女意图', async () => {
  await render();
  expect(host.querySelector('[data-testid="human-replace-standard"]')).toBeNull();
  await act(async () => root!.unmount()); host.remove(); root = undefined;
  const onReplaceStandard = vi.fn();
  await render({ onReplaceStandard });
  await act(async () => button('换成标准女性').click());
  expect(onReplaceStandard).toHaveBeenCalledWith('female');
});

it('服装/道具剪影：只在给出回调时显示，已穿的标为按下', async () => {
  await render();
  expect(host.querySelector('[data-testid="human-attachments"]')).toBeNull();
  await act(async () => root!.unmount()); host.remove(); root = undefined;
  const onAttachment = vi.fn();
  await render({ onAttachment, attachments: ['robe'] });
  expect(button('长袍/长裙').getAttribute('aria-pressed')).toBe('true');
  expect(button('剑').getAttribute('aria-pressed')).toBe('false');
  await act(async () => button('剑').click());
  expect(onAttachment).toHaveBeenCalledWith('sword');
});

it('全身 IK 选项：给了回调才显示，钉手/全身跟随/髋部旋转只发出意图', async () => {
  await render();
  expect(host.querySelector('[data-testid="human-ik-options"]')).toBeNull();
  await act(async () => root!.unmount()); host.remove(); root = undefined;
  const onPinHands = vi.fn(), onFullBody = vi.fn(), onHipsRotate = vi.fn();
  await render({ onPinHands, onFullBody, onHipsRotate });
  await act(async () => button('钉住双手').click());
  await act(async () => button('全身跟随').click());
  await act(async () => button('髋：平移').click());
  expect(onPinHands).toHaveBeenCalledWith(true);
  expect(onFullBody).toHaveBeenCalledWith(false);
  expect(onHipsRotate).toHaveBeenCalledWith(true);
});

it('双人预设与接触作用于选中的搭档', async () => {
  const f = await render({ partners: [{ id: 'a', name: '林冲' }, { id: 'b', name: '鲁智深' }] });
  await choose('搭档', 'b');
  await act(async () => button('搀扶').click());
  expect(f.onPair).toHaveBeenCalledWith('b', 'support');
  await choose('接触肢体', 'leftArm');
  await choose('搭档部位', 'waistBack');
  await act(async () => button('贴上接触').click());
  expect(f.onContact).toHaveBeenCalledWith('b', 'leftArm', 'waistBack');
  await act(async () => button('看向搭档').click());
  expect(f.onLookAt).toHaveBeenCalledWith({ partnerId: 'b' });
});
