/**
 * The live hadron: the conversation orb drawn in WebGL as three quark cores in a fluid bag, joined
 * by gluon strands. It breathes while idle, your voice stretches it, the fluid churns while Hadron
 * thinks, and it pulses with Hadron's voice. Now and then a spark, a ripple or a flare surprises.
 *
 * It stays light: one shader pass on a small canvas, at most 30 frames a second, and nothing while
 * the window is hidden or the orb is off screen. Without WebGL it draws a 2D orb with the same
 * states. With reduced motion it holds still.
 */
import { useEffect, useRef, useState } from "react";

export type OrbMode = "idle" | "listening" | "thinking" | "speaking";
const MODES: OrbMode[] = ["idle", "listening", "thinking", "speaking"];

const VS = "attribute vec2 a;varying vec2 p;void main(){p=a;gl_Position=vec4(a,0.,1.);}";
const FS = `#ifdef GL_FRAGMENT_PRECISION_HIGH
precision highp float;
#else
precision mediump float;
#endif
varying vec2 p;
uniform float t, lv;
uniform vec4 w;    // idle, listening, thinking, speaking
uniform vec4 ev;   // a surprise: kind (1 spark, 2 ripple, 3 flare), age in s, which strand or quark, angle
uniform vec3 acc;
uniform float dark;
float h(vec2 q){return fract(sin(dot(q, vec2(127.1, 311.7)))*43758.5453);}
float n2(vec2 q){vec2 i=floor(q), f=fract(q); f=f*f*(3.-2.*f);
  return mix(mix(h(i), h(i+vec2(1,0)), f.x), mix(h(i+vec2(0,1)), h(i+vec2(1,1)), f.x), f.y);}
float fbm(vec2 q){return .5*n2(q) + .25*n2(q*2.03+1.7) + .125*n2(q*4.01+3.1);}
mat2 rot(float a){float c=cos(a), s=sin(a); return mat2(c,-s,s,c);}
// A quark's place: an orbit plus a wander from sines at unrelated rates, so its path never repeats.
vec2 quark(float i, float r, float spin, float think){
  float a = t*spin + i*2.0944 + 0.45*sin(t*0.71 + i*1.9);
  vec2 wd = vec2(sin(t*0.53+i*1.7) + 0.6*sin(t*1.37+i*4.1) + 0.3*sin(t*2.71+i),
                 cos(t*0.47+i*2.3) + 0.6*sin(t*1.13+i*0.7) + 0.3*cos(t*2.39+i*3.));
  float rr = r*(1.0 + 0.15*sin(t*1.31 + i*2.4));
  return vec2(cos(a), sin(a))*rr + wd*(0.024 + think*0.03);
}
float seg(vec2 q, vec2 a, vec2 b, float amp, float k, float ph, out float u){
  vec2 d = b - a; float L = length(d); vec2 n = d / L;
  u = clamp(dot(q - a, n) / L, 0., 1.);
  float off = dot(q - a, vec2(-n.y, n.x));
  return off - sin(u*3.14159*k - ph) * amp * sin(u*3.14159);
}
void main(){
  float r = length(p); float ang = atan(p.y, p.x);
  vec2 dir = p / max(r, 1e-4);
  float idle = w.x, listen = w.y, think = w.z, speak = w.w;
  float voiced = lv*(listen + speak);
  float life = ev.x > 0. ? exp(-ev.y*2.4)*smoothstep(0., 0.06, ev.y) : 0.;
  // The bag breathes all the time; your voice stretches it, Hadron's swells it with each word.
  float breath = 0.55*sin(t*1.05) + 0.45*sin(t*0.41 + 1.3);
  float B = 0.6 + 0.026*breath*(1.0 - 0.5*think) + speak*0.14*lv + listen*0.05*lv - think*0.06;
  float e1 = fbm(dir*1.4 + vec2(t*0.21, -t*0.17)) - 0.5;
  float e2 = fbm(dir*3.2 + vec2(-t*0.6, t*0.45)*(1.0 + 1.5*think + 2.0*voiced)) - 0.5;
  float edgeAmp = 0.07 + listen*(0.04 + 0.26*lv) + think*0.06 + speak*0.1*lv;
  float bump = 0.;
  if (ev.x == 2.) { float da = acos(clamp(dot(dir, vec2(cos(ev.w), sin(ev.w))), -1., 1.));
    bump = 0.09*life*exp(-da*da/0.12)*cos(ev.y*10.); }
  float d = r - (B + e1*edgeAmp + e2*edgeAmp*0.32 + bump);
  float bag = smoothstep(0.016, -0.016, d);
  // The fluid inside: it flows slowly, churns into a vortex while thinking, and stirs with a voice.
  vec2 fp = rot(think*2.6*(0.75 - r) + t*(0.06 + think*0.9)) * p;
  vec2 warp = vec2(fbm(fp*2.0 + t*0.13), fbm(fp*2.0 + vec2(5.2, 1.3) - t*0.11));
  float flow = fbm(fp*2.6 + warp*(1.1 + think*1.8 + voiced*1.4) + vec2(0., -t*(0.18 + 0.5*voiced)));
  // Quarks: wider apart while listening, close and quick while thinking.
  float qr = 0.26 + listen*(0.03 + 0.09*lv) - think*0.1 + speak*0.04*lv;
  float spin = 0.3 + think*1.9 + listen*0.2 + speak*0.35*lv;
  vec2 q0 = quark(0., qr, spin, think), q1 = quark(1., qr, spin, think), q2 = quark(2., qr, spin, think);
  float fl = ev.x == 3. ? life : 0.;
  float f0 = ev.z == 0. ? fl : 0., f1 = ev.z == 1. ? fl : 0., f2 = ev.z == 2. ? fl : 0.;
  float qs = 0.010 + 0.011*voiced - think*0.002;
  float g0 = exp(-dot(p-q0, p-q0)/(qs*(1.+2.*f0))), g1 = exp(-dot(p-q1, p-q1)/(qs*(1.+2.*f1))), g2 = exp(-dot(p-q2, p-q2)/(qs*(1.+2.*f2)));
  // Gluon strands: pulses run along them, faster with a voice; they braid while thinking.
  float sAmp = 0.035 + listen*0.07*lv + speak*0.05*lv + think*0.03 + 0.01*sin(t*0.9);
  float sPh = t*(2.0 + think*3.2 + voiced*2.5);
  float sw = 0.0045 + 0.005*lv;
  float run = t*(1.6 + 4.0*voiced + 2.0*think);
  float sp = ev.x == 1. ? smoothstep(0., .08, ev.y)*(1. - smoothstep(.75, 1.05, ev.y)) : 0.;
  float prog = clamp(ev.y/0.95, 0., 1.);
  float u, o, st = 0., spark = 0., ln;
  o = seg(p, q0, q1, sAmp, 2.0, sPh, u);      ln = exp(-o*o/sw*40.)*sin(u*3.14159);
  st += ln*(0.6 + 0.4*sin(u*12.57 - run));     spark += (ev.z == 0. ? sp : 0.)*exp(-pow((u-prog)/0.07, 2.))*exp(-o*o/sw*14.);
  o = seg(p, q1, q2, sAmp, 2.0, sPh+2.1, u);  ln = exp(-o*o/sw*40.)*sin(u*3.14159);
  st += ln*(0.6 + 0.4*sin(u*12.57 - run+2.)); spark += (ev.z == 1. ? sp : 0.)*exp(-pow((u-prog)/0.07, 2.))*exp(-o*o/sw*14.);
  o = seg(p, q2, q0, sAmp, 2.0, sPh+4.2, u);  ln = exp(-o*o/sw*40.)*sin(u*3.14159);
  st += ln*(0.6 + 0.4*sin(u*12.57 - run+4.)); spark += (ev.z == 2. ? sp : 0.)*exp(-pow((u-prog)/0.07, 2.))*exp(-o*o/sw*14.);
  if (think > 0.02) {
    o = seg(p, q0, q1, -sAmp, 3.0, -sPh, u);     st += think*0.8*exp(-o*o/sw*40.)*sin(u*3.14159);
    o = seg(p, q1, q2, -sAmp, 3.0, -sPh+2.1, u); st += think*0.8*exp(-o*o/sw*40.)*sin(u*3.14159);
    o = seg(p, q2, q0, -sAmp, 3.0, -sPh+4.2, u); st += think*0.8*exp(-o*o/sw*40.)*sin(u*3.14159);
  }
  float strandI = 0.32 + idle*0.08 + 1.15*voiced + think*0.35 + fl*0.9;
  // Colours: a deep glassy bag of the accent, bright cores and strands, a rim of light.
  vec3 deep = mix(acc, vec3(0.02, 0.03, 0.07), 0.62 - dark*0.04);
  vec3 lite = mix(acc, vec3(1.0), 0.78);
  float shade = smoothstep(0.75, 0.0, length(p - vec2(-0.18, -0.22)));
  vec3 col = mix(deep, mix(deep, acc, 0.55), shade*0.8);
  col = mix(col, deep*0.7, (1. - smoothstep(0.25, 0.5, flow))*0.35);                      // hollows
  col += mix(acc, lite, 0.5) * smoothstep(0.5, 0.82, flow) * (0.17 + 0.16*think + 0.25*voiced); // currents
  col = mix(col, mix(acc, vec3(1.), 0.25), smoothstep(-0.10, 0.0, d)*0.6);                 // rim
  vec3 tint0 = mix(lite, vec3(1.0, 0.86, 0.86), 0.22), tint1 = mix(lite, vec3(0.86, 1.0, 0.9), 0.22), tint2 = mix(lite, vec3(0.86, 0.9, 1.0), 0.22);
  float coreI = 0.85 + 0.12*sin(t*2.3) + 0.9*voiced;
  col += (g0*tint0*(1.+1.5*f0) + g1*tint1*(1.+1.5*f1) + g2*tint2*(1.+1.5*f2)) * coreI;
  col += lite * st * strandI * 0.8;
  col += vec3(1.) * spark * 1.6;
  col = mix(col, col*0.85 + deep*0.15, think*0.25);
  col *= 1.0 + speak*0.22*lv;
  // Outside the bag: a halo that grows with your voice, and ripples sent out while Hadron speaks.
  float halo = exp(-max(d, 0.)*(14.0 - listen*7.0*lv)) * (0.09 + 0.03*breath + listen*0.4*lv + speak*0.12);
  float ring = 0.;
  for (int k = 0; k < 3; k++) {
    float ph = fract(t*(0.45 + 0.35*lv) + float(k)/3.);
    float rr = B + 0.04 + ph*0.32;
    ring += exp(-pow((r - rr)/0.012, 2.0)) * (1.0 - ph) * speak * (0.2 + 0.8*lv);
  }
  float aOut = clamp(halo + ring*0.8, 0., 1.) * (1.0 - bag);
  vec3 outCol = mix(acc, lite, 0.3);
  float a = bag + aOut;
  vec3 c = (col*bag + outCol*aOut) / max(a, 1e-4);
  gl_FragColor = vec4(c*a, a);
}`;

type RGB = [number, number, number];
function parseColor(v: string): RGB | null {
  v = v.trim();
  const m = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(v);
  if (m) {
    let h = m[1];
    if (h.length === 3) h = [...h].map((c) => c + c).join("");
    return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255) as RGB;
  }
  const r = /rgba?\(\s*([\d.]+)[ ,]+([\d.]+)[ ,]+([\d.]+)/i.exec(v);
  return r ? ([+r[1] / 255, +r[2] / 255, +r[3] / 255] as RGB) : null;
}

/** The theme's accent and whether the surface is dark, read again now and then. */
const theme = { acc: [0.14, 0.25, 0.56] as RGB, dark: 0, at: -1 };
function readTheme(now: number) {
  if (now - theme.at < 1000) return;
  theme.at = now;
  const cs = getComputedStyle(document.documentElement);
  theme.acc = parseColor(cs.getPropertyValue("--acc")) ?? theme.acc;
  const bg = parseColor(cs.getPropertyValue("--bg"));
  if (bg) theme.dark = (bg[0] + bg[1] + bg[2]) / 3 < 0.5 ? 1 : 0;
}

const reduceQuery = typeof matchMedia === "function" ? matchMedia("(prefers-reduced-motion: reduce)") : null;

interface Drawer {
  draw(t: number, w: number[], lv: number, ev: number[], px: number): void;
}

function webgl(c: HTMLCanvasElement): Drawer | null {
  let gl: WebGLRenderingContext | null = null;
  try {
    gl = c.getContext("webgl", { premultipliedAlpha: true, alpha: true, antialias: true });
  } catch {
    return null;
  }
  if (!gl) return null;
  const g = gl;
  const sh = (type: number, src: string) => {
    const s = g.createShader(type);
    if (!s) return null;
    g.shaderSource(s, src);
    g.compileShader(s);
    return g.getShaderParameter(s, g.COMPILE_STATUS) ? s : null;
  };
  const vs = sh(g.VERTEX_SHADER, VS), fs = sh(g.FRAGMENT_SHADER, FS);
  const pr = g.createProgram();
  if (!vs || !fs || !pr) return null;
  g.attachShader(pr, vs);
  g.attachShader(pr, fs);
  g.linkProgram(pr);
  if (!g.getProgramParameter(pr, g.LINK_STATUS)) return null;
  g.useProgram(pr);
  g.bindBuffer(g.ARRAY_BUFFER, g.createBuffer());
  g.bufferData(g.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]), g.STATIC_DRAW);
  const loc = g.getAttribLocation(pr, "a");
  g.enableVertexAttribArray(loc);
  g.vertexAttribPointer(loc, 2, g.FLOAT, false, 0, 0);
  const u = Object.fromEntries(["t", "lv", "w", "ev", "acc", "dark"].map((n) => [n, g.getUniformLocation(pr, n)]));
  g.enable(g.BLEND);
  g.blendFunc(g.ONE, g.ONE_MINUS_SRC_ALPHA);
  return {
    draw(t, w, lv, ev, px) {
      g.viewport(0, 0, px, px);
      g.clearColor(0, 0, 0, 0);
      g.clear(g.COLOR_BUFFER_BIT);
      g.uniform1f(u.t, t);
      g.uniform1f(u.lv, lv);
      g.uniform4fv(u.w, w);
      g.uniform4fv(u.ev, ev);
      g.uniform3fv(u.acc, theme.acc);
      g.uniform1f(u.dark, theme.dark);
      g.drawArrays(g.TRIANGLE_STRIP, 0, 4);
    },
  };
}

/** Without WebGL: a breathing liquid blob with the same states. */
function canvas2d(c: HTMLCanvasElement): Drawer | null {
  let g: CanvasRenderingContext2D | null = null;
  try {
    g = c.getContext("2d");
  } catch {
    return null;
  }
  if (!g) return null;
  const x = g;
  return {
    draw(t, w, lv, _ev, px) {
      x.setTransform(1, 0, 0, 1, 0, 0);
      x.clearRect(0, 0, px, px);
      const acc = theme.acc.map((v) => Math.round(v * 255));
      const cx = px / 2, R = px * 0.3 * (1 + 0.03 * Math.sin(t * 1.05) + 0.14 * lv * (w[1] * 0.4 + w[3]) - 0.05 * w[2]);
      const amp = 0.035 + w[1] * (0.03 + 0.12 * lv) + w[2] * 0.02 + w[3] * 0.03 * lv;
      const rot = t * (0.25 + w[2] * 0.9);
      x.beginPath();
      for (let i = 0; i <= 72; i++) {
        const a = (i / 72) * Math.PI * 2;
        const k = 1 + amp * (Math.sin(2 * a + t * 1.3 + rot) + 0.7 * Math.sin(3 * a - t * 1.7) + 0.4 * Math.sin(5 * a + t * 2.3));
        const px2 = cx + Math.cos(a) * R * k, py = cx + Math.sin(a) * R * k;
        if (i) x.lineTo(px2, py);
        else x.moveTo(px2, py);
      }
      x.closePath();
      const grd = x.createRadialGradient(cx - R * 0.3, cx - R * 0.35, R * 0.1, cx, cx, R * 1.1);
      const light = acc.map((v) => Math.round(v + (255 - v) * 0.3));
      grd.addColorStop(0, `rgba(${light.join(",")},${1 - w[2] * 0.4})`);
      grd.addColorStop(1, `rgba(${acc.join(",")},${1 - w[2] * 0.4})`);
      x.fillStyle = grd;
      x.fill();
    },
  };
}

/** One orb on screen: its canvas, the state it eases towards, and its own surprises. */
class Live {
  w = [1, 0, 0, 0];
  lv = 0;
  ev: { kind: number; start: number; idx: number; ang: number } | null = null;
  nextEv = 1.5 + Math.random() * 4;
  visible = true;
  constructor(public c: HTMLCanvasElement, public d: Drawer, public read: () => { mode: OrbMode; level: number }) {}
  frame(now: number) {
    if (!this.visible) return;
    const t = now / 1000;
    const reduce = !!reduceQuery?.matches;
    const { mode, level } = this.read();
    const target = MODES.map((m) => (m === mode ? 1 : 0));
    this.w = this.w.map((v, i) => v + (target[i] - v) * (reduce ? 1 : 0.12));
    const raw = reduce ? 0 : mode === "listening" || mode === "speaking" ? Math.min(1, Math.max(0, level)) : 0;
    this.lv += (raw - this.lv) * (raw > this.lv ? 0.55 : 0.14);
    if (!reduce && t >= this.nextEv) {
      this.ev = { kind: 1 + Math.floor(Math.random() * 3), start: t, idx: Math.floor(Math.random() * 3), ang: Math.random() * Math.PI * 2 };
      this.nextEv = t + (mode === "thinking" ? 1.2 + Math.random() * 2.5 : 3 + Math.random() * 7);
    }
    const age = this.ev ? t - this.ev.start : 9;
    const ev = this.ev && age < 2 && !reduce ? [this.ev.kind, age, this.ev.idx, this.ev.ang] : [0, 9, 0, 0];
    const size = this.c.clientWidth;
    if (!size) return;
    const px = Math.round(size * Math.min(2, window.devicePixelRatio || 1));
    if (this.c.width !== px) this.c.width = this.c.height = px;
    // Time wraps every ten minutes to keep the shader's numbers small; reduced motion holds still.
    const tt = reduce ? 1.5 + MODES.indexOf(mode) * 0.4 : t % 600;
    this.d.draw(tt, this.w, this.lv, ev, px);
  }
}

/** All orbs share one loop, capped at 30 frames a second and idle while the window is hidden. */
const live = new Set<Live>();
let raf = 0, last = 0;
function tick(now: number) {
  raf = 0;
  if (!live.size) return;
  if (!document.hidden && now - last >= 1000 / 30 - 1) {
    last = now;
    readTheme(now);
    for (const o of live) o.frame(now);
  }
  raf = requestAnimationFrame(tick);
}

/** The live hadron, drawn at the canvas's CSS size. data-orb says how: gl, 2d, or none (CSS draws it). */
export function HadronOrb({ mode, level, className }: { mode: OrbMode; level: number; className?: string }) {
  const ref = useRef<HTMLCanvasElement>(null);
  const props = useRef({ mode, level });
  props.current = { mode, level };
  const [kind, setKind] = useState<"gl" | "2d" | "none">("gl");
  useEffect(() => {
    const c = ref.current;
    if (!c || typeof requestAnimationFrame !== "function") return;
    const d = webgl(c) ?? canvas2d(c);
    if (!d) {
      setKind("none");
      return;
    }
    const o = new Live(c, d, () => props.current);
    live.add(o);
    let io: IntersectionObserver | undefined;
    if (typeof IntersectionObserver === "function") {
      io = new IntersectionObserver((es) => (o.visible = es[es.length - 1].isIntersecting));
      io.observe(c);
    }
    if (!raf) raf = requestAnimationFrame(tick);
    return () => {
      live.delete(o);
      io?.disconnect();
    };
  }, []);
  return <canvas ref={ref} className={className} data-orb={kind} aria-hidden="true" />;
}
