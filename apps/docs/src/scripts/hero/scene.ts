// The landing hero: data points fly in and build the company's wordmark as a solid
// that turns to face the reader and lands exactly on the page's own wordmark. Each
// letter then pours out into its word of the tagline (E → Empowering, L → Life, …),
// and the scene settles into a slowly drifting constellation of connected nodes.
//
// The solid and the particles are both made from one picture of the wordmark as the
// page shows it (./mark), so they line up with it without knowing its letter shapes.
//
// The DOM text is always the real content (selectable, read by screen readers, the
// page's largest paint); the canvas only decorates it. Reduced motion, no WebGL or a
// failure here leave the static text, and the inline script in Hero.astro reveals it
// after three seconds if this module never starts.
import {
  AdditiveBlending,
  BufferAttribute,
  BufferGeometry,
  CanvasTexture,
  ColorManagement,
  Group,
  LinearFilter,
  LinearSRGBColorSpace,
  LineBasicMaterial,
  LineSegments,
  Mesh,
  NormalBlending,
  PerspectiveCamera,
  Points,
  Scene,
  ShaderMaterial,
  WebGLRenderer,
} from 'three'
import { readPalette, type Palette, type RGB } from './colors'
import { buildMark, sampleMark } from './mark'
import { pick, sampleElement } from './sample'

// Colours come straight from CSS in sRGB; draw them as they are.
ColorManagement.enabled = false

// Points keep their size on the page's plane (z = 0) and shrink with distance behind it.
const VERTEX = /* glsl */ `
  attribute vec3 tint;
  attribute float size;
  attribute float alpha;
  uniform float pixelRatio;
  uniform float distance;
  varying vec3 vTint;
  varying float vAlpha;
  void main() {
    vTint = tint;
    vAlpha = alpha;
    vec4 viewPosition = modelViewMatrix * vec4(position, 1.0);
    gl_PointSize = size * pixelRatio * clamp(distance / -viewPosition.z, 0.3, 2.5);
    gl_Position = projectionMatrix * viewPosition;
  }
`
const FRAGMENT = /* glsl */ `
  varying vec3 vTint;
  varying float vAlpha;
  void main() {
    float distance = length(gl_PointCoord - vec2(0.5));
    float alpha = smoothstep(0.5, 0.08, distance) * vAlpha;
    if (alpha < 0.01) discard;
    gl_FragColor = vec4(vTint, alpha);
  }
`

// The solid wordmark: the picture stacked in layers from back (layer 0) to front (1).
// The front layer is the picture itself; the ones behind are shaded to read as its sides.
const SOLID_VERTEX = /* glsl */ `
  attribute float layer;
  varying vec2 vUv;
  varying float vLayer;
  void main() {
    vUv = uv;
    vLayer = layer;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`
const SOLID_FRAGMENT = /* glsl */ `
  uniform sampler2D map;
  uniform float opacity;
  uniform float sweep;
  uniform float glint;
  varying vec2 vUv;
  varying float vLayer;
  void main() {
    vec4 picture = texture2D(map, vUv);
    float front = step(0.999, vLayer);
    float cover = mix(smoothstep(0.35, 0.6, picture.a), picture.a, front);
    vec3 color = mix(picture.rgb * mix(0.3, 0.66, vLayer), picture.rgb, front);
    // A band of light that crosses the face once as it lands.
    float band = 1.0 - smoothstep(0.0, 0.07, abs(vUv.x + (vUv.y - 0.5) * 0.1 - sweep));
    color += front * band * glint;
    if (cover * opacity < 0.01) discard;
    gl_FragColor = vec4(color, cover * opacity);
  }
`
const LAYERS = 26

// Timeline, in milliseconds from the start of the intro.
const BUILD = 800
const BUILD_SPREAD = 450
const SOLID_IN = 500
const SOLID_FADE = 650
const TURN_START = 150
const TURN = 2000
const FLATTEN = 550
const HAND_OVER = 750
const SOLID_OUT = 350
const SWEEP_START = 1500
const SWEEP = 1000
const POUR = 1250
const STAGGER = 120
const SETTLE = 900

const easeOutCubic = (t: number) => 1 - (1 - t) ** 3
const easeInOutCubic = (t: number) => (t < 0.5 ? 4 * t ** 3 : 1 - (-2 * t + 2) ** 3 / 2)
const clamp01 = (t: number) => Math.min(1, Math.max(0, t))

// Positions are relative to the centre of the wordmark, y up, z towards the reader.
interface Particle {
  x: number
  y: number
  offsetX: number
  offsetY: number
  offsetZ: number
  swirl: number
  wordX: number
  wordY: number
  bendX: number
  bendY: number
  delay: number
  pourDelay: number
  group: number
  color: RGB
}

interface Node {
  x: number
  y: number
  amplitude: number
  speed: number
  phase: number
  depth: number
  hue: number
}

function pointsMaterial(dark: boolean) {
  return new ShaderMaterial({
    vertexShader: VERTEX,
    fragmentShader: FRAGMENT,
    uniforms: { pixelRatio: { value: 1 }, distance: { value: 1 } },
    transparent: true,
    depthWrite: false,
    depthTest: false,
    blending: dark ? AdditiveBlending : NormalBlending,
  })
}

function solidGeometry(width: number, height: number, depth: number) {
  const positions = new Float32Array(LAYERS * 4 * 3)
  const uvs = new Float32Array(LAYERS * 4 * 2)
  const layers = new Float32Array(LAYERS * 4)
  const indices: number[] = []
  for (let layer = 0; layer < LAYERS; layer += 1) {
    const level = layer / (LAYERS - 1)
    const z = -depth * (1 - level)
    const corner = layer * 4
    positions.set([-width / 2, -height / 2, z, width / 2, -height / 2, z, width / 2, height / 2, z, -width / 2, height / 2, z], corner * 3)
    uvs.set([0, 0, 1, 0, 1, 1, 0, 1], corner * 2)
    layers.fill(level, corner, corner + 4)
    indices.push(corner, corner + 1, corner + 2, corner, corner + 2, corner + 3)
  }
  const geometry = new BufferGeometry()
  geometry.setAttribute('position', new BufferAttribute(positions, 3))
  geometry.setAttribute('uv', new BufferAttribute(uvs, 2))
  geometry.setAttribute('layer', new BufferAttribute(layers, 1))
  geometry.setIndex(indices)
  return geometry
}

export async function playHero(hero: HTMLElement): Promise<void> {
  const canvas = hero.querySelector<HTMLCanvasElement>('[data-hero-canvas]')
  const wordmark = hero.querySelector<HTMLElement>('[data-wordmark]')
  const slogan = hero.querySelector<HTMLElement>('[data-slogan]')
  const letters = [...hero.querySelectorAll<HTMLElement>('[data-letter]')]
  const words = [...hero.querySelectorAll<HTMLElement>('[data-word]')]
  const finish = () => {
    hero.dataset.animate = 'done'
    for (const word of words) word.dataset.revealed = ''
  }
  if (!canvas || !wordmark) return finish()

  const intro = hero.dataset.animate === 'pending'
  if (intro) hero.dataset.animate = 'playing'
  await document.fonts.ready
  await wordmark.querySelector<HTMLImageElement>('[data-logo]')?.decode().catch(() => undefined)

  let renderer: WebGLRenderer
  try {
    renderer = new WebGLRenderer({ canvas, alpha: true, antialias: true, powerPreference: 'low-power' })
  } catch {
    return finish()
  }
  renderer.outputColorSpace = LinearSRGBColorSpace
  renderer.setClearColor(0x000000, 0)

  const scene = new Scene()
  // A perspective camera placed so that the plane z = 0 is the page: one unit there
  // is one CSS pixel, with y pointing up from the hero's top edge.
  const camera = new PerspectiveCamera()
  let palette: Palette = readPalette(hero)
  let width = 0
  let height = 0
  let pixelRatio = 1
  let distance = 1

  const measure = () => {
    const rect = hero.getBoundingClientRect()
    width = rect.width
    height = rect.height
    pixelRatio = Math.min(window.devicePixelRatio || 1, 2)
    renderer.setPixelRatio(pixelRatio)
    renderer.setSize(width, height, false)
    distance = Math.max(width, height) * 1.5
    camera.fov = (Math.atan(height / 2 / distance) * 360) / Math.PI
    camera.aspect = width / Math.max(1, height)
    camera.near = distance / 20
    camera.far = distance * 4
    camera.position.set(width / 2, -height / 2, distance)
    camera.updateProjectionMatrix()
  }
  measure()

  // ---------- Intro: the wordmark is built and turned, then pours into the tagline ----------
  const random = Math.random
  const origin = hero.getBoundingClientRect()
  const mark = intro ? buildMark(wordmark, letters, origin, palette, pixelRatio) : null
  const acronym = hero.dataset.acronym === 'true' && !!mark && mark.spans.length > 1 && mark.spans.length === words.length
  const sloganSize = slogan ? parseFloat(getComputedStyle(slogan).fontSize) || 24 : 24
  const wordStep = Math.max(1, Math.round(sloganSize / 13))
  const targets = acronym ? words.map((word) => [word]) : [words.length ? words : slogan ? [slogan] : []]
  const fromPoints = mark ? sampleMark(mark, Math.max(2, Math.round(mark.height / 40)), acronym) : []
  const toPoints = targets.map((group) => group.flatMap((element) => sampleElement(element, origin, wordStep)))
  const centerX = mark ? mark.left + mark.width / 2 : 0
  const centerY = mark ? mark.top + mark.height / 2 : 0

  const budget = width < 640 ? 1500 : 2800
  const totalTo = toPoints.reduce((sum, points) => sum + points.length, 0) || 1
  const particles: Particle[] = []
  let lastPour = 0
  fromPoints.forEach((points, index) => {
    if (!mark || !points.length) return
    const landing = toPoints[index] ?? []
    const count = Math.round((budget / fromPoints.length) * 0.45 + budget * 0.55 * ((landing.length || 1) / totalTo))
    const sources = pick(points, count, random)
    const destinations = pick(landing, count, random)
    for (let item = 0; item < count; item += 1) {
      const source = sources[item]
      const x = source.x - mark.width / 2
      const y = mark.height / 2 - source.y
      const word = destinations[item]
      const wordX = word ? word.x - centerX : x
      const wordY = word ? centerY - word.y : y
      const pourDelay = index * STAGGER + random() * 180
      lastPour = Math.max(lastPour, pourDelay)
      // Each point starts somewhere in a wide shell around the wordmark, mostly behind it.
      const angle = random() * Math.PI * 2
      const reach = mark.width * (0.35 + random() * 0.55)
      particles.push({
        x,
        y,
        offsetX: Math.cos(angle) * reach,
        offsetY: Math.sin(angle) * reach * 0.55,
        offsetZ: -mark.width * (0.15 + random() * 0.9),
        swirl: (random() - 0.5) * 2.4,
        wordX,
        wordY,
        // A control point at the word's height, just under the letter, so particles
        // drop out of the letter and run along into their word.
        bendX: x + (wordX - x) * 0.18,
        bendY: wordY - 14 - random() * 10,
        // The wordmark builds from its first letter to its last.
        delay: (source.x / mark.width) * BUILD_SPREAD + random() * 200,
        pourDelay,
        group: index,
        color: source.color,
      })
    }
  })

  const introStart = performance.now()
  const pourStart = TURN + 450
  const settleStart = pourStart + lastPour + POUR
  const introEnd = settleStart + SETTLE
  const revealed = new Set<number>()

  const stage = new Group()
  stage.position.set(centerX, -centerY, 0)

  const introGeometry = new BufferGeometry()
  const introPositions = new Float32Array(particles.length * 3)
  const introTints = new Float32Array(particles.length * 3)
  const introSizes = new Float32Array(particles.length)
  const introAlphas = new Float32Array(particles.length)
  particles.forEach((particle, index) => {
    introTints.set(particle.color, index * 3)
    introSizes[index] = (palette.dark ? 1.7 : 1.5) + random() * (palette.dark ? 1.3 : 1)
  })
  introGeometry.setAttribute('position', new BufferAttribute(introPositions, 3))
  introGeometry.setAttribute('tint', new BufferAttribute(introTints, 3))
  introGeometry.setAttribute('size', new BufferAttribute(introSizes, 1))
  introGeometry.setAttribute('alpha', new BufferAttribute(introAlphas, 1))
  const introMaterial = pointsMaterial(palette.dark)
  const introPoints = new Points(introGeometry, introMaterial)
  introPoints.frustumCulled = false
  introPoints.renderOrder = 2

  const solidTexture = mark ? new CanvasTexture(mark.canvas) : null
  if (solidTexture) {
    solidTexture.minFilter = LinearFilter
    solidTexture.magFilter = LinearFilter
    solidTexture.generateMipmaps = false
  }
  const solidMaterial = new ShaderMaterial({
    vertexShader: SOLID_VERTEX,
    fragmentShader: SOLID_FRAGMENT,
    uniforms: { map: { value: solidTexture }, opacity: { value: 0 }, sweep: { value: -1 }, glint: { value: 0 } },
    transparent: true,
    depthWrite: false,
    depthTest: false,
  })
  const solidShape = mark ? solidGeometry(mark.width, mark.height, mark.height * 0.24) : new BufferGeometry()
  const solid = new Mesh(solidShape, solidMaterial)
  solid.frustumCulled = false
  solid.renderOrder = 1
  stage.add(solid, introPoints)

  let introRunning = intro && particles.length > 0
  if (introRunning) scene.add(stage)
  else finish()

  const endIntro = () => {
    if (!introRunning) return
    introRunning = false
    scene.remove(stage)
    introGeometry.dispose()
    introMaterial.dispose()
    solidShape.dispose()
    solidMaterial.dispose()
    solidTexture?.dispose()
    finish()
  }

  const updateIntro = (now: number) => {
    const elapsed = now - introStart
    if (elapsed >= TURN && hero.dataset.stage !== 'formed') hero.dataset.stage = 'formed'

    // The wordmark starts turned away and comes round to face the reader. Just before
    // it lands, its depth closes up, so what is left is the flat mark on the page.
    const turn = 1 - easeInOutCubic(clamp01((elapsed - TURN_START) / (TURN - TURN_START)))
    stage.rotation.set(0.3 * turn, -1.15 * turn, 0)
    const size = 1 - 0.16 * turn
    const depth = 1 - easeInOutCubic(clamp01((elapsed - (TURN - FLATTEN)) / FLATTEN))
    stage.scale.set(size, size, Math.max(0.0001, size * depth))
    const solidIn = clamp01((elapsed - SOLID_IN) / SOLID_FADE)
    const solidOut = clamp01((elapsed - TURN - HAND_OVER) / SOLID_OUT)
    solidMaterial.uniforms.opacity.value = easeInOutCubic(solidIn) * (1 - solidOut)
    const sweep = clamp01((elapsed - SWEEP_START) / SWEEP)
    solidMaterial.uniforms.sweep.value = -0.15 + 1.3 * easeInOutCubic(sweep)
    solidMaterial.uniforms.glint.value = (palette.dark ? 0.55 : 0.4) * Math.sin(Math.PI * sweep)

    for (let index = 0; index < particles.length; index += 1) {
      const particle = particles[index]
      let x: number
      let y: number
      let z = 0
      let alpha: number
      if (elapsed < pourStart + particle.pourDelay) {
        const away = 1 - easeOutCubic(clamp01((elapsed - particle.delay) / BUILD))
        const spin = particle.swirl * away
        const cos = Math.cos(spin)
        const sin = Math.sin(spin)
        x = particle.x + (particle.offsetX * cos - particle.offsetY * sin) * away
        y = particle.y + (particle.offsetX * sin + particle.offsetY * cos) * away
        z = particle.offsetZ * away
        // The points give way to the solid as it fills in, and come back to pour.
        const ready = clamp01((elapsed - pourStart - particle.pourDelay + 260) / 260)
        alpha = Math.max((0.3 + 0.65 * (1 - away)) * (1 - 0.92 * solidIn), 0.95 * ready)
      } else {
        const progress = clamp01((elapsed - pourStart - particle.pourDelay) / POUR)
        const t = easeInOutCubic(progress)
        const inverse = 1 - t
        x = inverse * inverse * particle.x + 2 * inverse * t * particle.bendX + t * t * particle.wordX
        y = inverse * inverse * particle.y + 2 * inverse * t * particle.bendY + t * t * particle.wordY
        alpha = 0.95
        if (progress >= 1 && !revealed.has(particle.group)) {
          revealed.add(particle.group)
          for (const word of targets[particle.group] ?? []) word.dataset.revealed = ''
        }
      }
      if (elapsed > settleStart) alpha *= 1 - clamp01((elapsed - settleStart) / SETTLE)
      introPositions[index * 3] = x
      introPositions[index * 3 + 1] = y
      introPositions[index * 3 + 2] = z
      introAlphas[index] = alpha
    }
    introGeometry.attributes.position.needsUpdate = true
    introGeometry.attributes.alpha.needsUpdate = true
    if (elapsed > settleStart && hero.dataset.animate === 'playing') finish()
    if (elapsed >= introEnd) endIntro()
  }

  // ---------- Ambient constellation ----------
  const nodeCount = () => (width < 640 ? 64 : 140)
  let nodes: Node[] = []
  const nodeGeometry = new BufferGeometry()
  const nodeMaterial = pointsMaterial(palette.dark)
  const nodePoints = new Points(nodeGeometry, nodeMaterial)
  nodePoints.frustumCulled = false
  const lineGeometry = new BufferGeometry()
  const lineMaterial = new LineBasicMaterial({ vertexColors: true, transparent: true, depthWrite: false, depthTest: false })
  const lines = new LineSegments(lineGeometry, lineMaterial)
  lines.frustumCulled = false
  let nodePositions = new Float32Array(0)
  let nodeTints = new Float32Array(0)
  let nodeSizes = new Float32Array(0)
  let nodeAlphas = new Float32Array(0)
  let linePositions = new Float32Array(0)
  let lineColors = new Float32Array(0)
  let textBand = { top: 0, bottom: 0 }

  const nodeColor = (hue: number): RGB => (hue < 0.35 ? palette.from : hue < 0.82 ? palette.mid : palette.to)

  const buildNodes = () => {
    const count = nodeCount()
    nodes = Array.from({ length: count }, () => ({
      x: random() * width,
      y: random() * height,
      amplitude: 8 + random() * 28,
      speed: 0.00012 + random() * 0.00022,
      phase: random() * Math.PI * 2,
      depth: 0.35 + random() * 0.65,
      hue: random(),
    }))
    nodePositions = new Float32Array(count * 3)
    nodeTints = new Float32Array(count * 3)
    nodeSizes = new Float32Array(count)
    nodeAlphas = new Float32Array(count)
    nodes.forEach((node, index) => {
      nodeTints.set(nodeColor(node.hue), index * 3)
      nodeSizes[index] = (palette.dark ? 2 : 1.8) + node.depth * 2.2
    })
    nodeGeometry.setAttribute('position', new BufferAttribute(nodePositions, 3))
    nodeGeometry.setAttribute('tint', new BufferAttribute(nodeTints, 3))
    nodeGeometry.setAttribute('size', new BufferAttribute(nodeSizes, 1))
    nodeGeometry.setAttribute('alpha', new BufferAttribute(nodeAlphas, 1))
    const maxSegments = count * 4
    linePositions = new Float32Array(maxSegments * 2 * 3)
    lineColors = new Float32Array(maxSegments * 2 * 4)
    lineGeometry.setAttribute('position', new BufferAttribute(linePositions, 3))
    lineGeometry.setAttribute('color', new BufferAttribute(lineColors, 4))
    const heroTop = hero.getBoundingClientRect().top
    // Dim the constellation behind all the hero's text: name, tagline, lead and actions.
    const textBlock = hero.querySelector<HTMLElement>('.hero-inner')
    const textRects = [textBlock ?? wordmark].map((element) => element.getBoundingClientRect())
    textBand = {
      top: Math.min(...textRects.map((rect) => rect.top)) - heroTop - 20,
      bottom: Math.max(...textRects.map((rect) => rect.bottom)) - heroTop + 20,
    }
  }
  buildNodes()
  scene.add(lines)
  scene.add(nodePoints)

  const pointer = { x: 0, y: 0, targetX: 0, targetY: 0 }
  window.addEventListener(
    'pointermove',
    (event) => {
      pointer.targetX = event.clientX / window.innerWidth - 0.5
      pointer.targetY = event.clientY / window.innerHeight - 0.5
    },
    { passive: true },
  )

  const ambientStart = intro ? introStart + settleStart - 400 : performance.now()
  const updateAmbient = (now: number) => {
    const fade = clamp01((now - ambientStart) / 1400)
    pointer.x += (pointer.targetX - pointer.x) * 0.05
    pointer.y += (pointer.targetY - pointer.y) * 0.05
    const linkDistance = Math.min(170, Math.max(110, width / 8))
    nodes.forEach((node, index) => {
      const x = node.x + Math.sin(now * node.speed + node.phase) * node.amplitude - pointer.x * 26 * node.depth
      const y = node.y + Math.cos(now * node.speed * 0.8 + node.phase) * node.amplitude - pointer.y * 18 * node.depth
      nodePositions[index * 3] = x
      nodePositions[index * 3 + 1] = -y
      const inText = y > textBand.top && y < textBand.bottom
      nodeAlphas[index] = fade * (palette.dark ? 0.75 : 0.6) * node.depth * (inText ? 0.3 : 1)
    })
    let segment = 0
    const maxSegments = linePositions.length / 6
    const [red, green, blue] = palette.mid
    for (let a = 0; a < nodes.length && segment < maxSegments; a += 1) {
      const ax = nodePositions[a * 3]
      const ay = nodePositions[a * 3 + 1]
      for (let b = a + 1; b < nodes.length && segment < maxSegments; b += 1) {
        const dx = nodePositions[b * 3] - ax
        const dy = nodePositions[b * 3 + 1] - ay
        const distance = Math.hypot(dx, dy)
        if (distance > linkDistance) continue
        const midY = -(ay + dy / 2)
        const inText = midY > textBand.top && midY < textBand.bottom
        const strength = (1 - distance / linkDistance) * fade * (palette.dark ? 0.32 : 0.26) * (inText ? 0.25 : 1)
        linePositions.set([ax, ay, 0, ax + dx, ay + dy, 0], segment * 6)
        lineColors.set([red, green, blue, strength, red, green, blue, strength], segment * 8)
        segment += 1
      }
    }
    lineGeometry.setDrawRange(0, segment * 2)
    nodeGeometry.attributes.position.needsUpdate = true
    nodeGeometry.attributes.alpha.needsUpdate = true
    lineGeometry.attributes.position.needsUpdate = true
    lineGeometry.attributes.color.needsUpdate = true
  }

  // ---------- Theme, size and visibility ----------
  const applyPalette = () => {
    palette = readPalette(hero)
    const blending = palette.dark ? AdditiveBlending : NormalBlending
    introMaterial.blending = blending
    nodeMaterial.blending = blending
    lineMaterial.blending = blending
    introMaterial.needsUpdate = true
    nodeMaterial.needsUpdate = true
    lineMaterial.needsUpdate = true
    nodes.forEach((node, index) => nodeTints.set(nodeColor(node.hue), index * 3))
    if (nodeGeometry.attributes.tint) nodeGeometry.attributes.tint.needsUpdate = true
  }
  new MutationObserver(applyPalette).observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })

  let lastWidth = width
  new ResizeObserver(() => {
    measure()
    if (Math.abs(width - lastWidth) < 1) return
    lastWidth = width
    endIntro()
    buildNodes()
  }).observe(hero)

  let visible = true
  let frame = 0
  let lastAmbientFrame = 0
  const loop = (now: number) => {
    frame = 0
    if (!visible || document.hidden) return
    if (introRunning) updateIntro(now)
    // Once the intro is over the constellation only drifts, so 30 frames a second is plenty.
    if (introRunning || now - lastAmbientFrame > 32) {
      lastAmbientFrame = now
      updateAmbient(now)
      for (const material of [introMaterial, nodeMaterial]) {
        material.uniforms.pixelRatio.value = pixelRatio
        material.uniforms.distance.value = distance
      }
      renderer.render(scene, camera)
    }
    frame = requestAnimationFrame(loop)
  }
  const resume = () => {
    if (!frame && visible && !document.hidden) frame = requestAnimationFrame(loop)
  }
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting
    resume()
  }).observe(hero)
  document.addEventListener('visibilitychange', resume)
  hero.dataset.scene = 'running'
  resume()
}
