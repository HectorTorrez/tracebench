import { CatmullRomCurve3, Vector3 } from "three";

/** The marble run: where the track goes, and where the ball is at each moment. Everything is
 * worked out before drawing, so the time can go backwards as well as forwards. */

export const GROUND = -4;
export const BALL = 0.34;
const v = (x: number, y: number, z: number) => new Vector3(x, y, z);

const HELIX = { x: -2, z: 1, r: 1.5, turns: 2.5, top: 4.75, drop: 2.75 };
const helix = Array.from({ length: 21 }, (_, i) => {
  const a = (i / 20) * HELIX.turns * 2 * Math.PI;
  return v(HELIX.x - HELIX.r * Math.sin(a), HELIX.top - (HELIX.drop * i) / 20, HELIX.z + HELIX.r * Math.cos(a));
});
const SHARED = [v(-6.6, 8.3, 0), v(-5, 8.05, 0), v(-1, 7.4, 0), v(3, 6.75, 0), v(5.2, 6.35, 0), v(6.5, 6.05, 1.25), v(5.2, 5.75, 2.5), v(2.5, 5.3, 2.5), v(0, 4.95, 2.5), ...helix, v(-0.6, 1.8, -0.5), v(0.7, 1.62, -0.45), v(1.7, 1.48, -0.4)];
export const FORK = SHARED.at(-1)!;
/** To a person: the track ends in the air. */
const LOST = [v(3, 1.24, 0.1), v(4.4, 0.95, 0.8), v(5.7, 0.8, 1.2)];
/** To the refund: around the back and into the cup. */
const HOME = [v(2.9, 1.2, -0.95), v(3.5, 0.9, -2.1), v(2.5, 0.6, -3.1), v(0, 0.1, -3.2), v(-3.2, -0.5, -2.9), v(-5.3, -0.95, -1.5), v(-5.6, -1.3, 0.5), v(-4.1, -1.7, 2.1), v(-2.2, -2.05, 2.5)];
export const CUP = v(-0.35, GROUND, 2.6);

export type Baked = { length: number; at: (time: number, out: Vector3) => number; line: CatmullRomCurve3; fork: number };

const GRAVITY = 9;
function bake(points: Vector3[], end: (put: (dt: number, p: Vector3, rolled: number) => void, last: Vector3, speed: Vector3, rolled: number) => void): Baked {
  const line = new CatmullRomCurve3(points, false, "centripetal");
  line.arcLengthDivisions = 1200;
  const times: number[] = [0];
  const places: Vector3[] = [line.getPointAt(0)];
  const rolls: number[] = [0];
  const N = 900;
  const step = line.getLength() / N;
  let speed = 0;
  let fork = 0;
  let nearest = Infinity;
  for (let i = 1; i <= N; i++) {
    const p = line.getPointAt(i / N);
    // It speeds up as it falls, but the rails hold it back.
    speed = Math.min(8.5, Math.sqrt(1.6 + 0.55 * 2 * GRAVITY * (places[0]!.y - p.y)));
    times.push(times.at(-1)! + step / speed);
    places.push(p);
    rolls.push(i * step);
    const far = p.distanceTo(FORK);
    if (far < nearest) [nearest, fork] = [far, times.at(-1)!];
  }
  end((dt, p, rolled) => {
    times.push(times.at(-1)! + dt);
    places.push(p.clone());
    rolls.push(rolled);
  }, places.at(-1)!, line.getTangentAt(1).multiplyScalar(speed), N * step);
  return {
    line,
    fork,
    length: times.at(-1)!,
    at(time, out) {
      let lo = 0;
      let hi = times.length - 1;
      while (hi - lo > 1) {
        const mid = (lo + hi) >> 1;
        if (times[mid]! <= time) lo = mid;
        else hi = mid;
      }
      const x = Math.max(0, Math.min(1, (time - times[lo]!) / (times[hi]! - times[lo]! || 1)));
      out.lerpVectors(places[lo]!, places[hi]!, x);
      return rolls[lo]! + (rolls[hi]! - rolls[lo]!) * x;
    },
  };
}

/** It leaves the track, bounces on the floor and rolls to a stop. */
export const lost = bake([...SHARED, ...LOST], (put, last, speed, rolled) => {
  const p = last.clone();
  const u = speed.clone().multiplyScalar(0.62);
  const dt = 1 / 120;
  for (let i = 0; i < 340; i++) {
    u.y -= GRAVITY * 1.5 * dt;
    p.addScaledVector(u, dt);
    if (p.y < GROUND + BALL) {
      p.y = GROUND + BALL;
      u.y = Math.abs(u.y) > 1 ? -u.y * 0.52 : 0;
      u.x *= 0.72;
      u.z *= 0.72;
      if (u.y === 0) u.multiplyScalar(0.97);
    }
    rolled += Math.hypot(u.x, u.z) * dt;
    put(dt, p, rolled);
  }
});

/** It drops into the cup and settles. */
export const home = bake([...SHARED, ...HOME], (put, last, _, rolled) => {
  const p = new Vector3();
  const floor = GROUND + 0.16 + BALL;
  const hop = (from: Vector3, to: Vector3, up: number, time: number) => {
    for (let i = 1; i <= 40; i++) {
      const x = i / 40;
      p.lerpVectors(from, to, x);
      p.y += up * 4 * x * (1 - x);
      put(time / 40, p, rolled + x);
    }
    rolled += 1;
  };
  const a = v(CUP.x + 0.12, floor, CUP.z);
  const b = v(CUP.x - 0.1, floor, CUP.z + 0.06);
  hop(last, a, 0.35, 0.55);
  hop(a, b, 0.5, 0.42);
  hop(b, CUP.clone().setY(floor), 0.12, 0.24);
});
