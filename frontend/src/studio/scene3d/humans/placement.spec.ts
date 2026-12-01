import * as THREE from "three";
import { describe, expect, it } from "vitest";
import { freeHumanSpot } from "./placement";

describe("freeHumanSpot", () => {
  it("空场景放在中心", () => {
    expect(freeHumanSpot([]).toArray()).toEqual([0, 0, 0]);
  });

  it("中心有人时左右交替错开 0.8 米", () => {
    const first = freeHumanSpot([new THREE.Vector3()]);
    expect(first.x).toBeCloseTo(0.8);
    const second = freeHumanSpot([new THREE.Vector3(), first]);
    expect(second.x).toBeCloseTo(-0.8);
    const third = freeHumanSpot([new THREE.Vector3(), first, second]);
    expect(third.x).toBeCloseTo(1.6);
  });

  it("只看水平距离：不同高度的人仍算占位", () => {
    expect(freeHumanSpot([new THREE.Vector3(0.1, 3, -0.2)]).x).toBeCloseTo(0.8);
  });

  it("远处的人不影响中心", () => {
    expect(freeHumanSpot([new THREE.Vector3(0, 0, 5)]).toArray()).toEqual([0, 0, 0]);
  });
});
