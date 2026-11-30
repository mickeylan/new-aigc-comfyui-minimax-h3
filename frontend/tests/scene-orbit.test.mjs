import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const detail = readFileSync(new URL('../src/views/ProjectDetail.vue', import.meta.url), 'utf8')
const api = readFileSync(new URL('../src/api/index.js', import.meta.url), 'utf8')

test('orbit re-shoot is an optional entry shown only for a storyboard image and installed template', () => {
  assert.match(api, /startSceneOrbit: \(id, sid\) => http\.post\(`\/projects\/\$\{id\}\/scenes\/\$\{sid\}\/orbit`\)/)
  assert.match(api, /listSceneOrbits: \(id, sid\) => http\.get\(`\/projects\/\$\{id\}\/scenes\/\$\{sid\}\/orbits`\)/)
  assert.match(api, /adoptSceneOrbitFrame: \(id, sid, oid, frameIndex\) => http\.post\(`\/projects\/\$\{id\}\/scenes\/\$\{sid\}\/orbits\/\$\{oid\}\/adopt`, \{ frame_index: frameIndex \}\)/)
  assert.match(detail, /v-if="sc\.image_file && hasTemplate\('minimax_h3_orbit_keyframes'\)"[^>]*@click="openSceneOrbit\(sc\)">多角度重选（环绕）<\/button>/)
})

test('orbit tells the user its subject limits and keeps the storyboard aspect ratio', () => {
  const modal = detail.slice(detail.indexOf('scene-orbit-modal'), detail.indexOf('<template v-if="orbitLatest">'))
  assert.match(modal, /仅适合1～3人、站位集中的中近景/)
  assert.match(modal, /多人、人物分散或远景全景时大概率转不起来/)
  assert.match(modal, /画幅保持原图比例（如16:9），不裁切、不拉伸/)
  assert.doesNotMatch(detail, /\.orbit-thumb \{[^}]*aspect-ratio: 1/)
})

test('the user picks the frame and only an explicit adopt replaces the storyboard', () => {
  assert.match(detail, /时间冻结、人物姿势不变，只有机位移动/)
  assert.match(detail, /type="range" min="0" :max="orbitFrameList\.length - 1"/)
  assert.match(detail, /@click="orbitPick = i"/)
  assert.match(detail, /@click="adoptSceneOrbitFrame">采用为分镜图候选<\/button>/)
  const beforeAdopt = detail.slice(detail.indexOf('const orbitScene = ref(null)'), detail.indexOf('async function adoptSceneOrbitFrame'))
  assert.doesNotMatch(beforeAdopt, /adoptSceneOrbitFrame\(|updateScene|uploadSceneImage/)
  const adopt = detail.slice(detail.indexOf('async function adoptSceneOrbitFrame'), detail.indexOf('// Supplement drafts are reviewed'))
  assert.match(adopt, /api\.adoptSceneOrbitFrame\(id\(\), sc\.id, take\.id, orbitPick\.value\)/)
})
