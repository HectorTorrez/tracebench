/** The colour field behind the tiles of a mosaic: cool while a test passes, hot when it fails.
 * One canvas draws them all. Without WebGL the tiles keep their flat colours. */

const MAX = 12;
const VERTEX = "attribute vec2 p; void main() { gl_Position = vec4(p, 0.0, 1.0); }";
const FRAGMENT = `
precision highp float;
uniform vec2 size;
uniform float dpr, time;
uniform vec4 tile[${MAX}]; // left, top, right, bottom
uniform vec2 look[${MAX}]; // how much it fails, 1 for the woven texture

float hash(vec2 p) {
  p = fract(p * vec2(123.34, 456.21));
  p += dot(p, p + 45.32);
  return fract(p.x * p.y);
}
float noise(vec2 p) {
  vec2 i = floor(p), f = fract(p);
  f = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash(i), hash(i + vec2(1, 0)), f.x), mix(hash(i + vec2(0, 1)), hash(i + vec2(1, 1)), f.x), f.y);
}
float field(vec2 p) {
  vec2 q = vec2(noise(p + time), noise(p + vec2(5.2, 1.3) - time));
  return noise(p + 1.9 * q) * 0.75 + noise(p * 2.1 + q) * 0.25;
}
vec3 ramp(float v) {
  vec3 teal = vec3(0.29, 0.46, 0.49), sage = vec3(0.80, 0.87, 0.84);
  vec3 lilac = vec3(0.79, 0.66, 1.0), orange = vec3(1.0, 0.43, 0.24);
  vec3 c = mix(teal, sage, smoothstep(0.12, 0.38, v));
  c = mix(c, lilac, smoothstep(0.36, 0.56, v));
  return mix(c, orange, smoothstep(0.70, 0.90, v));
}
void main() {
  vec2 p = vec2(gl_FragCoord.x, size.y - gl_FragCoord.y) / dpr;
  for (int i = 0; i < ${MAX}; i++) {
    vec4 t = tile[i];
    if (p.x < t.x || p.y < t.y || p.x >= t.z || p.y >= t.w) continue;
    float fails = look[i].x;
    vec2 seed = vec2(float(i) * 7.3, float(i) * 3.1);
    if (look[i].y > 0.5) {
      vec2 at = p - t.xy, cell = floor(at / 8.0), in_ = abs(fract(at / 8.0) - 0.5);
      float v = field(cell * 8.0 / 190.0 + seed);
      float bar = v > 0.60 ? 0.17 : 0.07;
      float reach = v > 0.52 ? 0.5 : v > 0.42 ? 0.28 : v > 0.30 ? 0.08 : 0.0;
      float on = max(step(in_.x, bar) * step(in_.y, reach), step(in_.y, bar) * step(in_.x, reach));
      vec3 cool = mix(vec3(0.07), vec3(0.93), on);
      vec3 hot = mix(vec3(0.79, 0.66, 1.0), vec3(1.0, 0.43, 0.24), on);
      gl_FragColor = vec4(mix(cool, hot, fails), 1.0);
      return;
    }
    float v = field(p / 230.0 + seed);
    v = mix((v - 0.12) * 0.82, 0.42 + v * 0.75, fails);
    vec3 c = ramp(v) + (hash(floor(p * 1.5)) - 0.5) * 0.16;
    gl_FragColor = vec4(c, 1.0);
    return;
  }
  gl_FragColor = vec4(0.0);
}`;

/** Draws on the canvas behind every [data-tile] of its parent. data-tile is "pass" or "fail". */
export function paint(canvas: HTMLCanvasElement): () => void {
  const box = canvas.parentElement!;
  const gl = canvas.getContext("webgl", { alpha: true, antialias: false });
  const flat = () => {
    canvas.hidden = true;
    return () => {};
  };
  if (!gl) return flat();
  const program = gl.createProgram();
  for (const [kind, source] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, FRAGMENT]] as const) {
    const shader = gl.createShader(kind)!;
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) return flat();
  gl.useProgram(program);
  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.bindAttribLocation(program, 0, "p");
  gl.vertexAttribPointer(gl.getAttribLocation(program, "p"), 2, gl.FLOAT, false, 0, 0);
  const at = (name: string) => gl.getUniformLocation(program, name);
  const uniforms = { size: at("size"), dpr: at("dpr"), time: at("time"), tile: at("tile"), look: at("look") };

  const still = matchMedia("(prefers-reduced-motion: reduce)");
  const tiles = () => [...box.querySelectorAll<HTMLElement>("[data-tile]")].slice(0, MAX);
  const heat: number[] = [];
  let frame = 0;
  let visible = true;
  let last = 0;
  let time = 3;

  const draw = (now: number) => {
    frame = 0;
    const passed = last ? Math.min(now - last, 60) : 0;
    last = now;
    if (!still.matches) time += passed * 0.00005;
    let moving = false;
    const look = new Float32Array(MAX * 2);
    tiles().forEach((el, i) => {
      const to = el.dataset.tile === "fail" ? 1 : 0;
      const from = heat[i] ?? to;
      const next = still.matches || Math.abs(to - from) < 0.004 ? to : from + (to - from) * (1 - Math.exp(-passed / 220));
      if (next !== to) moving = true;
      heat[i] = next;
      look.set([next, el.dataset.woven === undefined ? 0 : 1], i * 2);
    });
    gl.uniform2fv(uniforms.look, look);
    gl.uniform1f(uniforms.time, time);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    if (visible && (moving || !still.matches)) frame = requestAnimationFrame(draw);
  };
  const ask = () => {
    if (frame || !visible) return;
    last = 0;
    frame = requestAnimationFrame(draw);
  };

  const measure = () => {
    // The texture is soft, so more pixels than this only cost battery.
    const dpr = Math.min(devicePixelRatio, 1.5);
    const area = box.getBoundingClientRect();
    canvas.width = Math.round(area.width * dpr);
    canvas.height = Math.round(area.height * dpr);
    gl.viewport(0, 0, canvas.width, canvas.height);
    const rects = new Float32Array(MAX * 4);
    tiles().forEach((el, i) => {
      const r = el.getBoundingClientRect();
      rects.set([r.left - area.left, r.top - area.top, r.right - area.left, r.bottom - area.top], i * 4);
    });
    gl.uniform4fv(uniforms.tile, rects);
    gl.uniform2f(uniforms.size, canvas.width, canvas.height);
    gl.uniform1f(uniforms.dpr, dpr);
    ask();
  };

  const resized = new ResizeObserver(measure);
  resized.observe(box);
  const seen = new IntersectionObserver(([entry]) => {
    visible = !!entry?.isIntersecting;
    ask();
  });
  seen.observe(box);
  const changed = new MutationObserver(ask);
  changed.observe(box, { subtree: true, attributes: true, attributeFilter: ["data-tile"] });
  still.addEventListener("change", ask);
  return () => {
    cancelAnimationFrame(frame);
    visible = false;
    resized.disconnect();
    seen.disconnect();
    changed.disconnect();
    still.removeEventListener("change", ask);
  };
}
