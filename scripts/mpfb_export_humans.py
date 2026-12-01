# 用 MPFB（MakeHuman 的 Blender 插件）的 CC0 素材导出 Studio 内置标准人体白模（game_engine 骨架）。
# 只导出素材（基础网格、形态目标、骨架与权重均为 CC0），不分发 MPFB 的 GPL 代码。
#
# 用法（不安装插件、不写用户配置；MPFB 解压目录用 --mpfb 指定）：
#   blender --background --factory-startup --python scripts/mpfb_export_humans.py -- \
#       --mpfb <mpfb 解压后的 src 目录> --out frontend/src/studio/scene3d/humans/assets
# 已验证：Blender 5.2.3 LTS + MPFB 2.0.18。
import argparse
import importlib.util
import json
import os
import sys
import tempfile

import bpy

parser = argparse.ArgumentParser()
parser.add_argument("--mpfb", required=True)
parser.add_argument("--out", required=True)
opts = parser.parse_args(sys.argv[sys.argv.index("--") + 1:])
src = os.path.abspath(opts.mpfb)
out_dir = os.path.abspath(opts.out)
os.makedirs(out_dir, exist_ok=True)

# 未安装为扩展时 extension_path_user 会拒绝；MPFB 的用户目录改用临时目录。
user_home = tempfile.mkdtemp(prefix="mpfb-user-")
bpy.utils.extension_path_user = lambda package, path="", create=False: user_home

spec = importlib.util.spec_from_file_location("mpfb", os.path.join(src, "__init__.py"), submodule_search_locations=[src])
mpfb = importlib.util.module_from_spec(spec)
sys.modules["mpfb"] = mpfb
spec.loader.exec_module(mpfb)

# 未安装时偏好里没有 mpfb；子模块在导入时绑定 get_preference，所以在 register() 之前换成读声明的默认值。
from mpfb._preferences import MpfbPreferences  # noqa: E402

_defaults = {name: getattr(prop, "keywords", {}).get("default") for name, prop in MpfbPreferences.__annotations__.items()}
mpfb.get_preference = lambda name: _defaults.get(name)
mpfb.set_preference = lambda name, value: _defaults.__setitem__(name, value) or True
mpfb.register()

from mpfb.services.humanservice import HumanService  # noqa: E402
from mpfb.services.targetservice import TargetService  # noqa: E402

# 其余宏参数取 MPFB 默认（25 岁、中等肌肉与体重、三族裔平均）；身高体型由 Studio 按角色档案另行烘焙。
variants = {"male": 1.0, "female": 0.0}
report = {}
for name, gender in variants.items():
    bpy.ops.wm.read_factory_settings(use_empty=True)
    macro = TargetService.get_default_macro_info_dict()
    macro["gender"] = gender
    # detailed_helpers 必须保留：骨架关节位置由辅助几何上的关节点拟合，缺了骨架会错位。
    # mask_helpers 用遮罩修改器隐藏辅助几何，导出时 export_apply 会把它们剔除。
    basemesh = HumanService.create_human(mask_helpers=True, detailed_helpers=True, extra_vertex_groups=False,
                                         feet_on_ground=True, scale=0.1, macro_detail_dict=macro)
    rig = HumanService.add_builtin_rig(basemesh, "game_engine", import_weights=True)
    basemesh.name = "MPFBHuman"
    rig.name = "MPFBRig"
    bpy.context.view_layer.objects.active = basemesh
    for obj in bpy.context.scene.objects:
        obj.select_set(obj in (basemesh, rig))
    path = os.path.join(out_dir, f"mpfb-{name}.glb")
    bpy.ops.export_scene.gltf(filepath=path, export_format="GLB", use_selection=True, export_apply=True,
                              export_morph=False, export_animations=False, export_materials="NONE",
                              export_texcoords=False, export_yup=True)
    report[name] = {"bytes": os.path.getsize(path), "height_m": round(basemesh.dimensions.z, 3), "bones": len(rig.data.bones)}
print("MPFB_EXPORT_REPORT=" + json.dumps(report))
