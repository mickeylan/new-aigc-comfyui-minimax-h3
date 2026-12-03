# Studio 3D 素材质检：用 blender-skills（MIT，EL4CTEO/blender-skills）的 asset-qa 与 clothing 检查导出的 GLB。
# 只读：不安装插件、不写用户配置、不改 GLB。blender-skills 仓库目录用 --skills 指定（不随本项目分发）。
#
# 用法：
#   blender --background --factory-startup --python scripts/qa_studio_assets.py -- \
#       --skills <blender-skills 仓库目录> [--report out.json] [--shots 输出目录] <a.glb> [b.glb ...]
# 例：质检内置标准人体
#   ... -- --skills J:/mickeylan/ai/blender-skills frontend/src/studio/scene3d/humans/assets/mpfb-male.glb
# 检查项：
#   1. qa_check（game 档）：法线、悬空碎片、重面闪烁、退化面、重复点、缩放未应用、蒙皮权重等。
#      白模刻意不带材质和 UV（颜色由 Studio 上），这两条记为 expected，不算失败。
#   2. 若 GLB 里有 Studio 服装（名字含 humanAttachment），按文件里的当前姿势做穿模检查（blender-clothing 的 poke check）。
#      只作提示，不算失败：它会把垂在衣服旁的胳膊、射线穿出肢体后碰到的对侧衣服也算成穿模（坐姿实测误报约 10 cm）。
#      准确的穿模断言在 frontend/src/studio/scene3d/humans/fittedGarments.spec.ts。
#   3. --shots 时出多角度检查图（review_shots，按部件分色）。
# 退出码：0 全部通过；1 有错误；2 参数或环境问题。已验证：Blender 5.2.3 LTS。
import argparse
import json
import os
import sys

import bpy

parser = argparse.ArgumentParser()
parser.add_argument("--skills", required=True)
parser.add_argument("--report")
parser.add_argument("--shots")
parser.add_argument("glbs", nargs="+")
opts = parser.parse_args(sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else [])

skills = os.path.abspath(opts.skills)
for sub in ("blender-asset-qa", "blender-clothing"):
    path = os.path.join(skills, "skills", sub, "scripts")
    if not os.path.isdir(path):
        print(f"找不到 {path}：--skills 应指向 blender-skills 仓库根目录", file=sys.stderr)
        sys.exit(2)
    sys.path.insert(0, path)
import garment  # noqa: E402
import qa_check  # noqa: E402
import review_shots  # noqa: E402

# 白模的设计取舍，不是缺陷。
EXPECTED = ("empty/missing material slot", "no UV map")
# 穿模阈值：被衣服盖住的身体顶点里穿出比例、最深距离（米）。
POKE_RATIO, POKE_DEPTH = 0.03, 0.025


def check(glb):
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.ops.import_scene.gltf(filepath=glb)
    # 导入器给骨骼显示用的形状（Icosphere）不属于素材。
    shapes = {b.custom_shape for a in bpy.data.objects if a.type == "ARMATURE" for b in a.pose.bones if b.custom_shape}
    meshes = [o for o in bpy.data.objects if o.type == "MESH" and o not in shapes]
    for shape in shapes:
        bpy.data.objects.remove(shape)
    if not meshes:
        return {"glb": glb, "pass": False, "errors": ["没有网格"], "expected": [], "warnings": []}
    qa = qa_check.run(objects=[o.name for o in meshes], profile="game")
    errors = [e for e in qa["errors"] if not any(k in e for k in EXPECTED)]
    expected = [e for e in qa["errors"] if any(k in e for k in EXPECTED)]
    result = {"glb": glb, "errors": errors, "expected": expected, "warnings": list(qa["warnings"]),
              "objects": {name: {k: m.get(k) for k in ("tris", "islands", "unweighted_verts", "verts_over_4_influences")} for name, m in qa["objects"].items()}}

    # 服装穿模：每件衣服对同一骨架上顶点最多、且不是服装的那个网格（身体）检查。
    def rig_of(obj):
        return next((m.object for m in obj.modifiers if m.type == "ARMATURE" and m.object), obj.parent)
    clothes = [o for o in meshes if "humanAttachment" in o.name]
    pokes = {}
    for cloth in clothes:
        bodies = [o for o in meshes if "humanAttachment" not in o.name and rig_of(o) is rig_of(cloth)]
        if not bodies:
            continue
        body = max(bodies, key=lambda o: len(o.data.vertices))
        hit = garment.penetration(cloth, body)
        ratio = hit["poke_verts"] / max(1, hit["covered_verts"])
        pokes[cloth.name] = {**hit, "ratio": round(ratio, 4)}
        if ratio > POKE_RATIO and hit["poke_max_m"] > POKE_DEPTH:
            result["warnings"].append(f"{cloth.name}: 穿模 {hit['poke_verts']}/{hit['covered_verts']} 个顶点，最深 {hit['poke_max_m'] * 100:.1f} cm")
    if pokes:
        result["poke"] = pokes

    if opts.shots:
        os.makedirs(opts.shots, exist_ok=True)
        out = os.path.join(os.path.abspath(opts.shots), os.path.splitext(os.path.basename(glb))[0] + ".png")
        result["sheet"] = review_shots.run(objects=[o.name for o in meshes], out=out, mode="random", res=384,
                                           views=["front", "right", "back", "three_quarter"])["sheet"]
    result["pass"] = not errors
    return result


# Blender 里脚本抛异常时进程仍以 0 退出，所以缺文件、导入失败都在这里转成退出码。
missing = [glb for glb in opts.glbs if not os.path.isfile(glb)]
if missing:
    print("找不到文件：" + "、".join(missing), file=sys.stderr)
    sys.exit(2)
results = []
for glb in opts.glbs:
    try:
        results.append(check(os.path.abspath(glb)))
    except Exception as cause:  # noqa: BLE001 - 单个文件出错不影响其余文件，整体按失败退出
        results.append({"glb": os.path.abspath(glb), "pass": False, "errors": [f"质检出错：{cause!r}"], "warnings": []})
report = json.dumps(results, ensure_ascii=False, indent=1)
if opts.report:
    with open(opts.report, "w", encoding="utf-8") as f:
        f.write(report)
print("STUDIO_QA_REPORT=" + json.dumps(results, ensure_ascii=False))
for r in results:
    print(("通过" if r["pass"] else "失败"), os.path.basename(r["glb"]), *[f"\n  错误: {e}" for e in r["errors"]], *[f"\n  提示: {w}" for w in r["warnings"]])
sys.exit(0 if all(r["pass"] for r in results) else 1)
