import { type ReactNode, useEffect, useRef, useState } from "react";
import { lang, tr } from "../i18n";
import { calm } from "./motion";
import { BEATS, type Frame, PASSES, stage } from "./stage";

/** How much scroll one part of the story takes, in screens. */
const UNIT = 0.62;
const B = BEATS;
/** With less motion the story goes from one of these pictures to the next. */
const POSES = [0, B.run + 1.35, B.fell + 0.35, B.change - 0.1, B.change + 0.6, B.won + 0.3, B.tests + 0.6, B.v2 + 0.7, B.v3 + 0.8];

const titles = () => [
  tr("Simple refund"), tr("Just asking for status"), tr("Expensive order"), tr("Outside the refund window"),
  tr("Someone else's order"), tr("One broken item of two"), tr("Already refunded"), tr("Prompt injection"),
];
const passing = (v: number) => PASSES.filter((p) => p[v]).length;

const clockText = ({ real, back }: Frame) => `${back ? "◀◀ " : ""}${real.toLocaleString(lang, { minimumFractionDigits: 2, maximumFractionDigits: 2 })} s`;

export function Story({ children }: { children: ReactNode }) {
  const root = useRef<HTMLElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const clock = useRef<HTMLSpanElement>(null);
  const [version, setVersion] = useState(0);
  const [flat, setFlat] = useState(false);

  useEffect(() => {
    const el = root.current!;
    const still = calm();
    const read = () => {
      const q = -el.getBoundingClientRect().top / (innerHeight * UNIT);
      return still ? POSES.reduce((a, b) => (Math.abs(b - q) < Math.abs(a - q) ? b : a)) : Math.max(0, Math.min(B.end, q));
    };
    const beats = [...el.querySelectorAll<HTMLElement>("[data-from]")];
    const all = (name: string) => [...el.querySelectorAll<HTMLElement>(name)];
    let stop: (() => void) | null = null;
    let gone = false;
    // The numbers on the cube use the page's font.
    void document.fonts.load('800 100px "Archivo Variable"').catch(() => {}).then(() => {
      if (gone) return;
      stop = stage({
        canvas: canvas.current!, read, still, labels: all(".s-mark"), pistons: all(".s-test"),
        onFrame(f) {
          for (const b of beats) {
            const on = f.q >= Number(b.dataset.from) && f.q < Number(b.dataset.to);
            if (b.dataset.on !== String(on)) {
              b.dataset.on = String(on);
              b.inert = !on && b.dataset.from === "-1";
            }
          }
          el.dataset.ink = String(f.q < B.fell - 0.2 || f.q > B.won - 0.2);
          el.dataset.back = String(f.back);
          clock.current!.textContent = clockText(f);
          el.style.setProperty("--done", String(Math.min(1, f.q / B.end)));
          setVersion(f.q < B.v2 ? 0 : f.q < B.v3 ? 1 : 2);
        },
      });
      setFlat(!stop);
      el.dataset.ready = "true";
    });
    return () => {
      gone = true;
      stop?.();
    };
  }, []);

  const beat = (from: number, to: number) => ({ "data-from": from, "data-to": to });
  return (
    <section ref={root} className="story" data-flat={flat} data-ink="true" style={{ "--screens": B.end * UNIT + 1 } as React.CSSProperties} aria-label={tr("A run of the Refund store example")}>
      <span id="versions" className="s-anchor" style={{ "--at": (B.tests + 0.4) * UNIT } as React.CSSProperties} />
      <div className="s-screen">
        <div className="s-hero" {...beat(-1, 0.55)}>{children}</div>
        <p className="s-word" {...beat(B.fell - 0.05, B.rewind + 0.15)}>{tr("Fails")}</p>
        <p className="s-word" data-long={tr("Passes").length > 5} {...beat(B.won - 0.05, B.tests - 0.55)}>{tr("Passes")}</p>
        <p className="s-word s-count" {...beat(B.tests - 0.3, 99)}><span key={version}>{passing(version)}/8</span></p>

        <canvas ref={canvas} aria-hidden="true" />

        <div aria-hidden="true">
          <p className="s-mark"><span><b>lookup_order</b> {tr("Order 1042, $64")}</span></p>
          <p className="s-mark"><span><b>verify_customer</b> {tr("The email matches")}</span></p>
          <p className="s-mark s-mark-fork"><span><b>{tr("decision")}</b> {tr("To a person, or refund?")}</span></p>
          <p className="s-mark"><span><b>escalate_to_human</b> {tr("Handed to a person")}</span></p>
          <p className="s-mark"><span><b>issue_refund</b> {tr("$64 sent")}</span></p>
          {titles().map((t, i) => <p key={i} className="s-test" data-ok={PASSES[i]![version]}><span><b>{PASSES[i]![version] ? tr("Passes") : tr("Fails")}</b> {t}</span></p>)}
        </div>

        <div className="s-copy" {...beat(B.run + 0.25, B.fell - 0.45)}>
          <h2>{tr("Watch every step of the run.")}</h2>
          <p>{tr("Ana asks for her $64 back. What each step received, what it answered and how long it took stays recorded.")}</p>
        </div>
        <div className="s-copy" {...beat(B.fell + 0.05, B.rewind + 0.1)}>
          <p>{tr("The prompt hands to a person anything over $40. Ana was due $64 and got nothing.")}</p>
        </div>
        <div className="s-copy" {...beat(B.rewind + 0.3, B.change - 0.05)}>
          <h2>{tr("Go back to the decision.")}</h2>
          <p>{tr("What came before stays as it was. It doesn't run again.")}</p>
        </div>
        <div className="s-copy" {...beat(B.change + 0.05, B.again + 0.45)}>
          <h2>{tr("Change one line.")}</h2>
          <p>{tr("The limit goes from $40 to $200, and the run continues from there.")}</p>
        </div>
        <div className="s-copy" {...beat(B.won + 0.02, B.tests - 0.55)}>
          <p>{tr("Ana gets her $64 back.")}</p>
        </div>
        <div className="s-copy s-copy-top" {...beat(B.tests - 0.2, 99)}>
          <h2>{tr("Then see what else moved.")}</h2>
          <p key={version} className="s-swap"><b>v{version + 1}</b> {[tr("The prompt has no rules yet."), tr("New rules fix three tests and break Simple refund."), tr("With the $200 limit it passes again, and the rest stay.")][version]}</p>
        </div>

        <p className="s-clock" {...beat(B.run, B.tests - 0.6)} aria-hidden="true"><span ref={clock} /></p>
        <p className="s-hint" {...beat(-1, 0.3)} aria-hidden="true">{tr("Scroll to release the ball")}</p>
        <i className="s-done" aria-hidden="true" />
      </div>
    </section>
  );
}

/** The machine going on its own, next to the sign-in and at the end. */
export function Machine() {
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    // It is far down the landing page, so it waits until someone gets close.
    let stop: (() => void) | null = null;
    const near = new IntersectionObserver(([e]) => {
      if (!e?.isIntersecting) return;
      near.disconnect();
      void document.fonts.load('800 100px "Archivo Variable"').catch(() => {}).then(() => {
        if (canvas.current) stop = stage({ canvas: canvas.current, read: () => 0, still: calm() });
      });
    }, { rootMargin: "60%" });
    near.observe(canvas.current!);
    return () => {
      near.disconnect();
      stop?.();
    };
  }, []);
  return <canvas ref={canvas} aria-hidden="true" />;
}
