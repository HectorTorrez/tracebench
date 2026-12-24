import {
  BoxGeometry, CanvasTexture, CatmullRomCurve3, Color, CylinderGeometry, DirectionalLight, Group, HemisphereLight, InstancedMesh, LatheGeometry, MathUtils, Matrix4, Mesh,
  MeshStandardMaterial, NeutralToneMapping, type Object3D, PCFShadowMap, Plane, PerspectiveCamera, PlaneGeometry, PMREMGenerator, Quaternion, Scene, ShadowMaterial, SphereGeometry, SRGBColorSpace, TorusGeometry,
  TubeGeometry, Vector2, Vector3, WebGLRenderer,
} from "three";
import { RoomEnvironment } from "three/addons/environments/RoomEnvironment.js";
import { RoundedBoxGeometry } from "three/addons/geometries/RoundedBoxGeometry.js";
import { BALL, CUP, FORK, GROUND, home, lost } from "./track";

/** The scroll, in screens, at which each part of the story starts. */
export const BEATS = { run: 0.7, fell: 3.3, rewind: 4, change: 5.1, again: 5.7, won: 7.4, tests: 9.1, v2: 10.2, v3: 11.3, end: 12.4 };

/** What the Refund store example gives with the simulated model, by version of its prompt. */
export const PASSES = [
  [true, false, true], [true, true, true], [false, true, true], [false, true, true],
  [false, true, true], [false, false, false], [false, false, false], [false, false, false],
];

const { clamp, lerp, smoothstep } = MathUtils;
const part = (x: number, from: number, to: number) => clamp((x - from) / (to - from), 0, 1);
const inOut = (x: number) => x * x * x * (x * (x * 6 - 15) + 10);
/** Goes a little too far and comes back. */
const spring = (x: number) => (x <= 0 ? 0 : x >= 1 ? 1 : 1 - Math.exp(-6 * x) * Math.cos(9 * x) * (1 - x));

const WORLDS: [number, string][] = [
  [0, "#ffbe0b"], [BEATS.fell - 0.35, "#ffbe0b"], [BEATS.fell, "#df2414"], [BEATS.rewind + 0.1, "#df2414"], [BEATS.rewind + 0.6, "#2a36e8"],
  [BEATS.won - 0.35, "#2a36e8"], [BEATS.won, "#12b76a"], [BEATS.tests - 0.5, "#12b76a"], [BEATS.tests, "#ff9ec4"], [BEATS.end, "#ff9ec4"],
];

/** `real` is the second of the example's own run. */
export type Frame = { q: number; real: number; run: "lost" | "home"; back: boolean };
export type Options = {
  canvas: HTMLCanvasElement;
  /** Where the story is, in screens. */
  read: () => number;
  labels?: HTMLElement[];
  pistons?: HTMLElement[];
  onFrame?: (f: Frame) => void;
  still?: boolean;
};

const white = new MeshStandardMaterial({ color: "#fffaf0", roughness: 0.32 });
const ink = new MeshStandardMaterial({ color: "#15120c", roughness: 0.38 });
const steel = new MeshStandardMaterial({ color: "#f4f6fa", metalness: 1, roughness: 0.06, envMapIntensity: 1.5 });

/** Two rails, the ties between them and the pillars that hold them. */
function track(line: CatmullRomCurve3, from = 0) {
  const group = new Group();
  const N = 420;
  const sides: Vector3[][] = [[], []];
  const ties: Matrix4[] = [];
  const posts: Vector3[] = [];
  const up = new Vector3(0, 1, 0);
  const length = line.getLength() * (1 - from);
  let tie = 0;
  let post = 0.6;
  for (let i = 0; i <= N; i++) {
    const x = from + ((1 - from) * i) / N;
    const p = line.getPointAt(x);
    const along = line.getTangentAt(x);
    const side = new Vector3().crossVectors(along, up).normalize();
    const under = p.clone().addScaledVector(up, -BALL * 0.72);
    sides[0]!.push(under.clone().addScaledVector(side, 0.25));
    sides[1]!.push(under.clone().addScaledVector(side, -0.25));
    const s = (i / N) * length;
    if (s >= tie) {
      tie += 0.42;
      ties.push(new Matrix4().compose(under.clone().addScaledVector(up, -0.06), new Quaternion().setFromUnitVectors(new Vector3(1, 0, 0), side), new Vector3(1, 1, 1)));
    }
    if (s >= post && i < N) {
      post += 2.3;
      posts.push(under.clone());
    }
  }
  for (const s of sides) group.add(new Mesh(new TubeGeometry(new CatmullRomCurve3(s), N, 0.065, 8), white));
  const bars = new InstancedMesh(new BoxGeometry(0.62, 0.05, 0.09), white, ties.length);
  ties.forEach((m, i) => bars.setMatrixAt(i, m));
  group.add(bars);
  // A pillar can't go through the track below it.
  const below = [...home.line.getSpacedPoints(300), ...lost.line.getSpacedPoints(300)];
  const free = posts.filter((p) => !below.some((b) => b.y < p.y - 0.5 && Math.hypot(b.x - p.x, b.z - p.z) < 0.55) && !(p.z > FORK.z - 1 && Math.abs(p.x - FORK.x) < 1.4) && !(p.z > 1.8 && p.x < 4.6));
  const pillars = new InstancedMesh(new CylinderGeometry(0.055, 0.055, 1, 10), white, free.length);
  free.forEach((p, i) => pillars.setMatrixAt(i, new Matrix4().compose(new Vector3(p.x, (p.y + GROUND) / 2 - 0.05, p.z), new Quaternion(), new Vector3(1, p.y - GROUND - 0.1, 1))));
  group.add(pillars);
  return group;
}

function sign(text: string, back: string, front: string) {
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = 512;
  const g = canvas.getContext("2d")!;
  g.fillStyle = back;
  g.fillRect(0, 0, 512, 512);
  g.fillStyle = front;
  g.font = `800 ${text.length > 3 ? 205 : 270}px "Archivo Variable", sans-serif`;
  g.textAlign = "center";
  g.textBaseline = "middle";
  g.fillText(text, 256, 274);
  const map = new CanvasTexture(canvas);
  map.colorSpace = SRGBColorSpace;
  map.anisotropy = 8;
  return new MeshStandardMaterial({ map, roughness: 0.4 });
}

/** Builds the scene and draws it for as long as it is on the screen. Null without WebGL. */
export function stage({ canvas, read, labels = [], pistons = [], onFrame, still = false }: Options): (() => void) | null {
  let renderer: WebGLRenderer;
  try {
    renderer = new WebGLRenderer({ canvas, alpha: true, antialias: true, powerPreference: "high-performance" });
  } catch {
    return null;
  }
  renderer.toneMapping = NeutralToneMapping;
  renderer.toneMappingExposure = 1.08;
  renderer.localClippingEnabled = true;
  renderer.shadowMap.enabled = true;
  renderer.shadowMap.type = PCFShadowMap;

  const scene = new Scene();
  const env = new PMREMGenerator(renderer);
  scene.environment = env.fromScene(new RoomEnvironment(), 0.03).texture;
  scene.environmentIntensity = 0.55;
  env.dispose();
  const camera = new PerspectiveCamera(32, 1, 0.1, 120);
  const sky = new HemisphereLight("#ffffff", "#ffbe0b", 1.1);
  const sun = new DirectionalLight("#ffffff", 2.6);
  sun.castShadow = true;
  sun.shadow.mapSize.set(2048, 2048);
  Object.assign(sun.shadow.camera, { left: -13, right: 13, top: 13, bottom: -13, near: 1, far: 50 });
  sun.shadow.bias = -0.0004;
  sun.shadow.normalBias = 0.03;
  sun.shadow.radius = 5;
  scene.add(sky, sun, sun.target);

  // The floor has no colour of its own, only shadows: the page behind is the colour.
  const floor = new Mesh(new PlaneGeometry(400, 400), new ShadowMaterial({ opacity: 0.24 }));
  floor.rotation.x = -Math.PI / 2;
  floor.position.y = GROUND;
  floor.receiveShadow = true;
  scene.add(floor);

  const machine = new Group();
  machine.add(track(lost.line), track(home.line, home.line.getLength() > 0 ? forkOf() : 0));
  scene.add(machine);
  function forkOf() {
    let best = 0;
    let near = Infinity;
    for (let i = 0; i <= 800; i++) {
      const far = home.line.getPointAt(i / 800).distanceTo(FORK);
      if (far < near) [near, best] = [far, i / 800];
    }
    return best;
  }

  const cup = new Mesh(new LatheGeometry([[0, 0], [0.78, 0], [0.98, 0.62], [0.9, 0.62], [0.72, 0.14], [0, 0.14]].map(([x, y]) => new Vector2(x, y)), 48), ink);
  cup.position.copy(CUP);
  machine.add(cup);

  // The gates each step goes through
  const gates = [[lost, 0.128], [lost, 0.325]].map(([, x]) => {
    const gate = new Mesh(new TorusGeometry(0.82, 0.1, 16, 48), ink);
    const at = lost.line.getPointAt(x as number);
    gate.position.copy(at);
    gate.rotation.y = Math.PI / 2;
    machine.add(gate);
    let time = 0;
    const p = new Vector3();
    for (let t = 0, near = Infinity; t < lost.fork; t += 0.02) {
      lost.at(t, p);
      const far = p.distanceTo(at);
      if (far < near) [near, time] = [far, t];
    }
    return { gate, time };
  });

  // The limit of the prompt, on the sides of a cube over the fork
  const side = [sign("$40", "#15120c", "#fffaf0"), sign("$200", "#fffaf0", "#15120c")] as const;
  const cube = new Mesh(new RoundedBoxGeometry(1.55, 1.55, 1.55, 5, 0.1), [ink, ink, side[1], ink, side[0], ink]);
  const post = new Mesh(new CylinderGeometry(0.055, 0.055, 7.4, 12), ink);
  const head = new Group();
  head.position.set(FORK.x + 0.1, FORK.y + 1.9, FORK.z - 1.1);
  post.position.set(FORK.x + 0.1, FORK.y - 1.7, FORK.z - 1.1);
  head.add(cube);
  // The blade that sends the ball one way or the other
  const blade = new Mesh(new RoundedBoxGeometry(1.1, 0.34, 0.09, 3, 0.04).translate(0.5, 0, 0), ink);
  blade.position.copy(FORK).add(new Vector3(0.25, 0.05, 0));
  machine.add(head, post, blade);

  const sphere = new SphereGeometry(BALL, 48, 32);
  const ball = new Mesh(sphere, steel);
  machine.add(ball);
  // While nobody scrolls, others keep the machine going.
  const crowd = Array.from({ length: 7 }, () => new Mesh(sphere, steel));
  machine.add(...crowd);

  // The tests: a ball on each piston, up when it passes
  const FIELD = new Vector3(60, 0, 0);
  const field = new Group();
  field.position.copy(FIELD);
  scene.add(field);
  const columns = PASSES.map((_, i) => {
    const mat = white.clone();
    mat.clippingPlanes = [new Plane(new Vector3(0, 1, 0), -GROUND)];
    const block = new Mesh(new RoundedBoxGeometry(1.36, 7, 1.36, 4, 0.12), mat);
    const top = new Mesh(new SphereGeometry(0.52, 48, 32), steel);
    const narrow = () => camera.aspect < 0.8;
    field.add(block, top);
    return { mat, block, top, place: () => (narrow() ? new Vector3(((i % 4) - 1.5) * 1.75, 0, i < 4 ? -3.8 : 2.4) : new Vector3((i - 3.5) * 1.72, 0, 0)) };
  });
  [machine, field].forEach((g) => g.traverse((o: Object3D) => {
    if (o instanceof Mesh) o.castShadow = o.receiveShadow = true;
  }));
  ball.receiveShadow = false;

  const marks = [lost.line.getPointAt(0.128), lost.line.getPointAt(0.325), FORK.clone().setY(FORK.y + 0.3), new Vector3(5.7, 0.9, 1.2), home.line.getPointAt(0.8)];
  // When the ball is at each step, and when that happened in the run.
  const [first, checked] = gates.map((g) => g.time) as [number, number];
  const seconds = (time: number, second: boolean) => {
    const known: [number, number][] = second
      ? [[0, 0], [first, 0.68], [checked, 1.73], [home.fork, 2.41], [home.length - 1.2, 3.41]]
      : [[0, 0], [first, 0.68], [checked, 1.73], [lost.fork, 2.56], [lost.fork + 1.2, 3.29]];
    let i = 0;
    while (i < known.length - 2 && time > known[i + 1]![0]) i++;
    const [a, b] = [known[i]!, known[i + 1]!];
    return lerp(a[1], b[1], part(time, a[0], b[0]));
  };

  const pointer = new Vector2();
  const eased = new Vector2();
  const onPointer = (e: PointerEvent) => pointer.set((e.clientX / innerWidth) * 2 - 1, (e.clientY / innerHeight) * 2 - 1);

  const eye = new Vector3();
  const look = new Vector3();
  const spot = new Vector3();
  const follow = new Vector3();
  const across = new Vector3();
  const color = new Color();
  const next = new Color();
  const axis = new Vector3();
  const before = new Vector3();
  let q = read();
  let width = 0;
  let height = 0;
  let frame = 0;
  let last = 0;
  let visible = true;

  function roll(mesh: Mesh, run: typeof lost, time: number) {
    const rolled = run.at(time, mesh.position);
    run.at(Math.max(0, time - 0.02), before);
    axis.subVectors(mesh.position, before);
    axis.set(axis.z, 0, -axis.x).normalize();
    if (axis.lengthSq() > 0.5) mesh.quaternion.setFromAxisAngle(axis, rolled / BALL);
  }

  /** The place in the story gives everything that is seen. */
  function draw(now: number) {
    frame = 0;
    const dt = last ? Math.min((now - last) / 1000, 0.05) : 0;
    last = now;
    const goal = read();
    // The scroll of a mouse goes in jumps. This makes them one movement.
    q = still || !dt || Math.abs(goal - q) > 6 ? goal : q + (goal - q) * (1 - Math.exp(-dt * 9));
    eased.lerp(pointer, 1 - Math.exp(-dt * 4));
    const B = BEATS;
    const time = now / 1000;

    // The ball
    const second = q >= B.change;
    const run = second ? home : lost;
    const tall = camera.aspect < 0.8;
    let clock: number;
    if (q < B.rewind) clock = lost.length * part(q, B.run, B.fell + 0.25);
    else if (!second) clock = lerp(lost.length, lost.fork - 0.35, inOut(part(q, B.rewind, B.change - 0.25)));
    else clock = lerp(lost.fork - 0.35, home.length, part(q, B.again, B.won));
    roll(ball, run, clock);
    const idle = still ? 0 : 1 - smoothstep(q, 0.25, 0.75);
    crowd.forEach((c, i) => {
      const which = i % 2 ? home : lost;
      const cycle = 13;
      roll(c, which, ((time + (i * cycle) / crowd.length) % cycle) * 1.02);
      c.scale.setScalar(idle);
      c.visible = idle > 0.01;
    });

    gates.forEach(({ gate, time: at }) => {
      const x = part(clock, at, at + 1.1);
      gate.rotation.x = spring(x) * Math.PI;
      gate.scale.setScalar(1 + 0.35 * Math.sin(Math.PI * part(clock, at - 0.05, at + 0.45)));
    });
    const turn = spring(part(q, B.change + 0.1, B.change + 0.55));
    cube.rotation.x = (turn * Math.PI) / 2;
    cube.scale.setScalar(1 + 0.28 * Math.sin(Math.PI * part(q, B.change, B.change + 0.5)));
    head.rotation.y = Math.sin(time * 0.9) * 0.05 * (still ? 0 : 1);
    blade.rotation.y = lerp(0.42, -0.42, turn);

    // The tests
    const v2 = part(q, B.v2, B.v2 + 0.55);
    const v3 = part(q, B.v3, B.v3 + 0.55);
    const rise = part(q, B.tests - 0.35, B.tests + 0.35);
    columns.forEach((c, i) => {
      const p = PASSES[i]!;
      const late = (x: number) => part(x, (i / 8) * 0.4, (i / 8) * 0.4 + 0.6);
      const level = (ok: boolean) => (ok ? 1 : 0);
      const a = spring(late(rise)) * level(p[0]!);
      const b = lerp(a, level(p[1]!), spring(late(v2)));
      const up = lerp(b, level(p[2]!), spring(late(v3)));
      const at = c.place();
      const top = lerp(-3.1, tall ? 0 : -0.3, up);
      c.block.position.set(at.x, top - 3.5, at.z);
      // What goes up throws its ball, and what goes down leaves it in the air.
      const jump = (x: number, from: boolean, to: boolean) => (from === to ? 0 : Math.sin(Math.PI * part(late(x), 0.12, 0.95)) * (to ? 1.9 : 1.1));
      c.top.position.set(at.x, top + 0.52 + jump(v2, p[0]!, p[1]!) + jump(v3, p[1]!, p[2]!), at.z);
      c.top.rotation.set(up * 5, 0, i);
      c.mat.color.lerpColors(ink.color, white.color, clamp(up, 0, 1));
    });

    // The camera
    const far = tall ? 1.95 : camera.aspect < 1.25 ? 1.35 : 1;
    const toRun = inOut(part(q, 0.25, 1.25));
    follow.copy(ball.position);
    follow.y = Math.max(follow.y, GROUND + 1.7);
    // From the side it lost, across, to the other
    across.set(Math.sin(q * 0.75) * 3.4, 1.5 + Math.sin(q * 0.5) * 0.9, 9.6 * (tall ? 1.4 : 1));
    // From above at the end, to see the ball in the cup
    across.y += 5 * inOut(part(q, B.won - 0.9, B.won));
    look.set(0, 2.1, 0).lerp(follow, toRun);
    eye.set(-1.5, 4.6, 27 * far).lerp(spot.copy(follow).add(across), toRun);
    const near = inOut(part(q, B.rewind + 0.5, B.change - 0.1)) * (1 - inOut(part(q, B.again + 0.05, B.again + 0.6)));
    spot.copy(head.position).y -= 0.75;
    look.lerp(spot, near);
    eye.lerp(spot.add(new Vector3(-1.2, 0.7, tall ? 11 : 7.4)), near);
    const toField = inOut(part(q, B.tests - 0.75, B.tests - 0.1));
    const swing = tall ? 0 : lerp(-3, 3, part(q, B.tests - 0.3, B.end));
    look.lerp(spot.copy(FIELD).setY(tall ? -0.9 : -1.1), toField);
    eye.lerp(spot.copy(FIELD).add(new Vector3(swing, tall ? 13 : 5, tall ? 27 : 23 * far)), toField);
    camera.position.copy(eye);
    camera.position.x += eased.x * 0.7;
    camera.position.y -= eased.y * 0.45;
    camera.lookAt(look);
    // The title has its own room: beside the machine, or above it on a phone.
    const open = 1 - toRun;
    const toFell = Math.max(part(q, B.fell - 0.5, B.fell) * (1 - part(q, B.rewind, B.rewind + 0.5)), part(q, B.won - 0.5, B.won));
    const wide = camera.aspect > 1.25;
    camera.setViewOffset(width, height, wide ? -width * (0.24 * open + 0.13 * (1 - open) * (1 - toFell) * (1 - toField) + 0.1 * toField) : 0, wide ? 0 : -height * (0.2 * open + 0.07 * (1 - open)), width, height);
    camera.updateMatrixWorld();

    // The light goes along, so that the shadows stay sharp.
    spot.lerpVectors(new Vector3(), FIELD, toField > 0.5 ? 1 : 0);
    sun.target.position.copy(spot);
    sun.position.copy(spot).add(new Vector3(-9, 17, 12));

    let i = 0;
    while (i < WORLDS.length - 2 && q > WORLDS[i + 1]![0]) i++;
    const [a, b] = [WORLDS[i]!, WORLDS[i + 1]!];
    color.set(a[1]).lerp(next.set(b[1]), smoothstep(q, a[0], b[0]));
    sky.groundColor.copy(color);
    (canvas.closest<HTMLElement>(".landing") ?? canvas).style.setProperty("--world", `#${color.getHexString()}`);

    const put = (el: HTMLElement | undefined, at: Vector3, on: boolean, room = 0) => {
      if (!el) return;
      spot.copy(at).project(camera);
      el.style.transform = `translate(${clamp(((spot.x + 1) / 2) * width, room, width - room)}px, ${((1 - spot.y) / 2) * height}px)`;
      el.dataset.on = String(on);
    };
    const running = q > B.run && q < B.tests - 0.6;
    marks.forEach((at, i) => {
      const passed = i < 2 ? clock > gates[i]!.time : i === 2 ? clock > lost.fork - 0.4 : i === 3 ? !second && clock > lost.fork + 0.8 : second && clock > home.fork + 2.1;
      const close = spot.copy(at).distanceTo(ball.position) < (i === 3 ? 8 : 5.5);
      put(labels[i], at, running && passed && close && (i !== 2 || q < B.rewind + 0.2 || q > B.again + 0.5), tall ? 145 : 0);
    });
    columns.forEach((c, i) => put(pistons[i], spot.copy(c.place()).add(FIELD).setY(GROUND).add(new Vector3(0, 0, 0.95)).clone(), q > B.tests - 0.05));

    onFrame?.({ q, real: seconds(clock, second), run: second ? "home" : "lost", back: q > B.rewind && !second });
    renderer.render(scene, camera);
    // Without idle balls there is nothing to draw until the next scroll.
    if (visible && !still) frame = requestAnimationFrame(draw);
  }
  const ask = () => {
    if (visible && !frame) frame = requestAnimationFrame(draw);
  };
  const resize = () => {
    width = canvas.clientWidth;
    height = canvas.clientHeight;
    if (!width || !height) return;
    renderer.setPixelRatio(Math.min(devicePixelRatio, width < 700 ? 1.75 : 2));
    renderer.setSize(width, height, false);
    camera.aspect = width / height;
    camera.updateProjectionMatrix();
    ask();
  };
  const sized = new ResizeObserver(resize);
  sized.observe(canvas);
  const seen = new IntersectionObserver(([e]) => {
    visible = !!e?.isIntersecting;
    last = 0;
    ask();
  });
  seen.observe(canvas);
  if (still) addEventListener("scroll", ask, { passive: true });
  else addEventListener("pointermove", onPointer, { passive: true });
  resize();
  return () => {
    visible = false;
    cancelAnimationFrame(frame);
    sized.disconnect();
    seen.disconnect();
    removeEventListener("scroll", ask);
    removeEventListener("pointermove", onPointer);
    scene.traverse((o) => {
      if (o instanceof Mesh) o.geometry.dispose();
    });
    side.forEach((m) => (m.map?.dispose(), m.dispose()));
    scene.environment?.dispose();
    renderer.dispose();
  };
}
