package service

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"comfyui-console/internal/models"
)

// These three templates back the 2D canvas buttons (inpaint, background
// removal) and the 3D scene's "generate mesh". They only use nodes present
// in the ComfyUI tree vendored in this repository, so a missing custom-node
// pack cannot make them fail at render time.
func TestNewImageWorkflowsAreEmbedded(t *testing.T) {
	files, _, err := loadSystemTemplateFiles("")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"image_inpaint.json",
		"image_remove_background.json",
		"image_to_3d_hunyuan3d.json",
		"image_to_3d_trellis2.json",
		"mesh_multiview_projection.json",
		"image_inpaint_krea2.json",
		"image_segment_sam3.json",
		"image_segment_sam3_matte.json",
		"image_to_3d_triposplat.json",
		"image_to_3d_triposplat_birefnet.json",
	} {
		if _, ok := files[name]; !ok {
			t.Fatalf("%s is not embedded in the binary", name)
		}
	}
}

func TestNewImageWorkflowsRender(t *testing.T) {
	fileParam := func(name string) map[string]any {
		return map[string]any{"task_id": "task-1", "name": name}
	}

	cases := []struct {
		file   string
		code   string
		params map[string]any
	}{
		{
			file: "image_inpaint.json",
			code: "image_inpaint",
			params: map[string]any{
				"image":    fileParam("source.png"),
				"mask":     fileParam("mask.png"),
				"prompt":   "a red hat",
				"_task_id": "task-1",
			},
		},
		{
			file: "image_remove_background.json",
			code: "image_remove_background",
			params: map[string]any{
				"image":    fileParam("photo.jpg"),
				"_task_id": "task-1",
			},
		},
		{
			file: "image_to_3d_hunyuan3d.json",
			code: "image_to_3d_hunyuan3d",
			params: map[string]any{
				"image":    fileParam("character.png"),
				"_task_id": "task-1",
			},
		},
		{
			file: "image_to_3d_trellis2.json",
			code: "image_to_3d_trellis2",
			params: map[string]any{
				"image":    fileParam("character.png"),
				"_task_id": "task-1",
			},
		},
		{
			file: "mesh_multiview_projection.json",
			code: "mesh_multiview_projection",
			params: map[string]any{
				"front_view": fileParam("front.png"),
				"side_view":  fileParam("side.png"),
				"back_view":  fileParam("back.png"),
				"model_file": "3d/task-0_00001_.glb [output]",
				"target_x":   0.0, "target_y": 0.0, "target_z": 0.0,
				"front_x": 0.0, "front_y": 0.0, "front_z": 1.7,
				"side_x": -1.7, "side_y": 0.0, "side_z": 0.0,
				"back_x": 0.0, "back_y": 0.0, "back_z": -1.7,
				"_task_id": "task-1",
			},
		},
		{
			file: "image_inpaint_krea2.json",
			code: "image_inpaint_krea2",
			params: map[string]any{
				"image":    fileParam("source.png"),
				"mask":     fileParam("mask.png"),
				"prompt":   "a red hat",
				"_task_id": "task-1",
			},
		},
		{
			file: "image_segment_sam3.json",
			code: "image_segment_sam3",
			params: map[string]any{
				"image":    fileParam("photo.png"),
				"prompt":   "person",
				"_task_id": "task-1",
			},
		},
		{
			file: "image_segment_sam3_matte.json",
			code: "image_segment_sam3_matte",
			params: map[string]any{
				"image":    fileParam("photo.png"),
				"prompt":   "person",
				"_task_id": "task-1",
			},
		},
		{
			file: "image_to_3d_triposplat.json",
			code: "image_to_3d_triposplat",
			params: map[string]any{
				"image":    fileParam("character.png"),
				"_task_id": "task-1",
			},
		},
		{
			file: "image_to_3d_triposplat_birefnet.json",
			code: "image_to_3d_triposplat_birefnet",
			params: map[string]any{
				"image":    fileParam("character.png"),
				"_task_id": "task-1",
			},
		},
	}

	placeholderRe := regexp.MustCompile(`\{\{([^}]+)\}\}`)

	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			data, err := os.ReadFile("templates/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			var tf templateFile
			if err := json.Unmarshal(data, &tf); err != nil {
				t.Fatalf("parse: %v", err)
			}
			if tf.Code != tc.code {
				t.Fatalf("code=%q want %q", tf.Code, tc.code)
			}
			if len(tf.Inputs) == 0 || len(tf.Workflow) == 0 {
				t.Fatal("template has no inputs or no workflow")
			}

			declared := map[string]string{}
			for _, input := range tf.Inputs {
				key, _ := input["key"].(string)
				typ, _ := input["type"].(string)
				if key == "" || typ == "" {
					t.Fatalf("input without key/type: %v", input)
				}
				declared[key] = typ
			}

			// Every placeholder must be either declared, task_id, or an
			// image placeholder whose key is declared as an image input.
			for nodeID, node := range tf.Workflow {
				inputs, ok := node["inputs"].(map[string]any)
				if !ok {
					continue
				}
				for inputKey, value := range inputs {
					text, ok := value.(string)
					if !ok {
						continue
					}
					for _, match := range placeholderRe.FindAllStringSubmatch(text, -1) {
						inner := match[1]
						if inner == "task_id" {
							continue
						}
						if strings.HasPrefix(inner, "img:") {
							key := strings.TrimPrefix(inner, "img:")
							if declared[key] != "image" {
								t.Errorf("node %s input %s references undeclared image %q", nodeID, inputKey, key)
							}
							continue
						}
						if _, ok := declared[inner]; !ok {
							t.Errorf("node %s input %s references undeclared param %q", nodeID, inputKey, inner)
						}
					}
				}
			}

			inputsJSON, _ := json.Marshal(tf.Inputs)
			workflowJSON, _ := json.Marshal(tf.Workflow)
			tpl := &models.Template{
				Code:         tf.Code,
				InputsJSON:   string(inputsJSON),
				WorkflowJSON: string(workflowJSON),
			}
			rendered, err := (&TaskService{}).RenderWorkflow(tpl, tc.params)
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			encoded, err := json.Marshal(rendered)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "{{") {
				t.Fatalf("unrendered placeholder: %s", encoded)
			}
		})
	}
}

// 镜像侧面是第四个视图：相机、翻转后的侧面图、剪影都进同一批次，默认 mirror_side=0 时其掩膜被清零（ADR-0054）。
func TestMultiviewProjectionMirrorSideIsOptIn(t *testing.T) {
	data, err := os.ReadFile("templates/mesh_multiview_projection.json")
	if err != nil {
		t.Fatal(err)
	}
	var tf templateFile
	if err := json.Unmarshal(data, &tf); err != nil {
		t.Fatal(err)
	}
	inputsJSON, _ := json.Marshal(tf.Inputs)
	workflowJSON, _ := json.Marshal(tf.Workflow)
	tpl := &models.Template{Code: tf.Code, InputsJSON: string(inputsJSON), WorkflowJSON: string(workflowJSON)}
	file := func(name string) map[string]any { return map[string]any{"task_id": "task-1", "name": name} }
	render := func(extra map[string]any) map[string]any {
		params := map[string]any{
			"front_view": file("front.png"), "side_view": file("side.png"), "back_view": file("back.png"),
			"model_file": "3d/task-0_00001_.glb [output]",
			"target_x":   0.0, "target_y": 0.0, "target_z": 0.0,
			"front_x": 0.0, "front_y": 0.0, "front_z": 1.7,
			"side_x": -1.7, "side_y": 0.0, "side_z": 0.0,
			"back_x": 0.0, "back_y": 0.0, "back_z": -1.7,
			"_task_id": "task-1",
		}
		for k, v := range extra {
			params[k] = v
		}
		rendered, err := (&TaskService{}).RenderWorkflow(tpl, params)
		if err != nil {
			t.Fatal(err)
		}
		return rendered
	}
	node := func(nodes map[string]any, id string) (string, map[string]any) {
		n, _ := nodes[id].(map[string]any)
		class, _ := n["class_type"].(string)
		inputs, _ := n["inputs"].(map[string]any)
		return class, inputs
	}
	ref := func(v any) string {
		arr, _ := v.([]any)
		if len(arr) != 2 {
			return ""
		}
		id, _ := arr[0].(string)
		return id
	}
	find := func(nodes map[string]any, class string) []string {
		var ids []string
		for id := range nodes {
			if c, _ := node(nodes, id); c == class {
				ids = append(ids, id)
			}
		}
		return ids
	}

	off := render(nil)
	if n := len(find(off, "SaveGLB")); n != 1 {
		t.Fatalf("SaveGLB count=%d want 1", n)
	}
	bakes := find(off, "BakeTextureFromViews")
	if len(bakes) != 1 {
		t.Fatalf("BakeTextureFromViews count=%d", len(bakes))
	}
	_, bake := node(off, bakes[0])
	_, cams := node(off, ref(bake["camera_info"]))
	if len(cams) != 4 {
		t.Fatalf("baked cameras=%d want 4 (front, side, back, mirrored side)", len(cams))
	}
	_, mirrorCam := node(off, ref(cams["cameras.camera_info3"]))
	if mirrorCam["mode.position_x"] != "1.7" {
		t.Fatalf("mirror camera default x=%v want 1.7", mirrorCam["mode.position_x"])
	}
	// 第四张图是侧面 LoadImage 的水平翻转，而不是新上传的视图。
	_, images := node(off, ref(bake["images"]))
	flipClass, flip := node(off, ref(images["image2"]))
	if flipClass != "ImageFlip" || flip["flip_method"] != "y-axis: horizontally" {
		t.Fatalf("fourth view comes from %s %v, want horizontal ImageFlip", flipClass, flip)
	}
	if _, side := node(off, ref(flip["image"])); side["image"] != "task-1/side.png" {
		t.Fatalf("flipped view source=%v want the side view", side["image"])
	}
	// 掩膜 = 剪影×前景内缩 × 每视图可用区；前三视图可用区 = 1 − LoadImage 透明度掩膜（前端标出的排除区），
	// 镜像视图 = 翻转后的侧面可用区 × 开关（默认 0）。
	_, gate := node(off, ref(bake["mask"]))
	_, switches := node(off, ref(gate["source"]))
	for k, view := range map[string]string{"masks.mask0": "task-1/front.png", "masks.mask1": "task-1/side.png", "masks.mask2": "task-1/back.png"} {
		class, sub := node(off, ref(switches[k]))
		if class != "MaskComposite" || sub["operation"] != "subtract" {
			t.Fatalf("%s comes from %s %v, want 1 − alpha subtract", k, class, sub)
		}
		if _, solid := node(off, ref(sub["destination"])); solid["value"] != 1.0 {
			t.Fatalf("%s base value=%v want 1", k, solid["value"])
		}
		alpha, _ := sub["source"].([]any)
		if len(alpha) != 2 || alpha[1] != 1.0 {
			t.Fatalf("%s source=%v want LoadImage output 1 (alpha mask)", k, sub["source"])
		}
		if _, load := node(off, ref(alpha)); load["image"] != view {
			t.Fatalf("%s alpha from %v want %s", k, load["image"], view)
		}
	}
	mirrorClass, mirrorGate := node(off, ref(switches["masks.mask3"]))
	if mirrorClass != "MaskComposite" || mirrorGate["operation"] != "multiply" {
		t.Fatalf("mirror view mask from %s %v", mirrorClass, mirrorGate)
	}
	if _, sw := node(off, ref(mirrorGate["source"])); sw["value"] != "0" {
		t.Fatalf("mirror view switch value=%v want 0 by default", sw["value"])
	}
	_, toMask := node(off, ref(mirrorGate["destination"]))
	flipClass, flipMask := node(off, ref(toMask["image"]))
	if flipClass != "ImageFlip" || flipMask["flip_method"] != "y-axis: horizontally" {
		t.Fatalf("mirror usable area from %s %v, want the flipped side usable area", flipClass, flipMask)
	}
	_, sideImage := node(off, ref(flipMask["image"]))
	if ref(sideImage["mask"]) != ref(switches["masks.mask1"]) {
		t.Fatalf("mirror usable area flips %v, want the side view's", sideImage["mask"])
	}

	// 源 GLB 的法线贴图（TRELLIS.2 模板已烘焙）要原样带到投影结果里，不能在重新贴图时丢掉。
	for _, id := range find(off, "ApplyTextureToMesh") {
		_, apply := node(off, id)
		arr, _ := apply["normal_map"].([]any)
		if len(arr) != 2 || arr[1] != 4.0 {
			t.Fatalf("ApplyTextureToMesh normal_map=%v want MeshTextureToImage output 4", apply["normal_map"])
		}
		if class, _ := node(off, ref(arr)); class != "MeshTextureToImage" {
			t.Fatalf("normal_map comes from %q", class)
		}
	}

	on := render(map[string]any{"mirror_side": 1.0, "mirror_x": 1.7, "mirror_y": 0.0, "mirror_z": 0.0})
	_, bake = node(on, find(on, "BakeTextureFromViews")[0])
	_, gate = node(on, ref(bake["mask"]))
	_, switches = node(on, ref(gate["source"]))
	_, mirrorGate = node(on, ref(switches["masks.mask3"]))
	if _, sw := node(on, ref(mirrorGate["source"])); sw["value"] != "1" {
		t.Fatalf("mirror view mask value=%v want 1 when enabled", sw["value"])
	}
}

// TRELLIS.2 减面后的低模要带上从重拓扑网格烘焙的法线贴图（ADR-0054），且仍只有一个 SaveGLB 输出。
// 不能用解码出的稠密网格：实测其内壳与碎片把法线烘成脸颈上的黑点。
func TestTrellis2BakesNormalMapFromRemeshedMesh(t *testing.T) {
	data, err := os.ReadFile("templates/image_to_3d_trellis2.json")
	if err != nil {
		t.Fatal(err)
	}
	var tf templateFile
	if err := json.Unmarshal(data, &tf); err != nil {
		t.Fatal(err)
	}
	inputsJSON, _ := json.Marshal(tf.Inputs)
	workflowJSON, _ := json.Marshal(tf.Workflow)
	rendered, err := (&TaskService{}).RenderWorkflow(&models.Template{Code: tf.Code, InputsJSON: string(inputsJSON), WorkflowJSON: string(workflowJSON)},
		map[string]any{"image": map[string]any{"task_id": "task-1", "name": "character.png"}, "_task_id": "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	node := func(id string) (string, map[string]any) {
		n, _ := rendered[id].(map[string]any)
		class, _ := n["class_type"].(string)
		inputs, _ := n["inputs"].(map[string]any)
		return class, inputs
	}
	ref := func(v any) string {
		arr, _ := v.([]any)
		if len(arr) != 2 {
			return ""
		}
		id, _ := arr[0].(string)
		return id
	}
	bakeID := ""
	saves := 0
	for id := range rendered {
		class, _ := node(id)
		if class == "BakeNormalMapFromMesh" {
			bakeID = id
		}
		if class == "SaveGLB" {
			saves++
		}
	}
	if saves != 1 {
		t.Fatalf("SaveGLB count=%d want 1", saves)
	}
	if bakeID == "" {
		t.Fatal("no BakeNormalMapFromMesh node")
	}
	_, bake := node(bakeID)
	if class, _ := node(ref(bake["low_poly"])); class != "UnwrapMesh" {
		t.Fatalf("normal bake low_poly comes from %q, want the UV-unwrapped mesh", class)
	}
	if class, _ := node(ref(bake["high_poly"])); class != "RemeshMesh" {
		t.Fatalf("normal bake high_poly comes from %q, want the remeshed (pre-decimation) mesh", class)
	}
	if bake["resolution"] != "2048" {
		t.Fatalf("normal map resolution=%v want default 2048", bake["resolution"])
	}
	// 级联默认 1024：4 个 seed 实测 1536 的脸都更扁、眼窝发黑，其中一个还在背后多出一只手（ADR-0054）。
	for id := range rendered {
		if class, inputs := node(id); class == "Trellis2UpsampleStage" && inputs["target_resolution"] != "1024" {
			t.Fatalf("cascade target_resolution=%v want default 1024", inputs["target_resolution"])
		}
	}
	for id := range rendered {
		class, inputs := node(id)
		if class != "ApplyTextureToMesh" {
			continue
		}
		if ref(inputs["normal_map"]) != bakeID {
			t.Fatalf("ApplyTextureToMesh normal_map=%v want [%s 0]", inputs["normal_map"], bakeID)
		}
		if ref(inputs["mesh"]) != ref(bake["low_poly"]) {
			t.Fatal("normal map must be applied to the same unwrapped mesh it was baked for")
		}
	}
}
