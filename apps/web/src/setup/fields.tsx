import { type ReactNode, useEffect, useRef, useState } from "react";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { tr } from "../i18n";

export const CODE = "font-mono md:text-[13px]";

/** Looks like the h3 it would be, but follows the page's h1. */
export const Subhead = ({ children }: { children: ReactNode }) => <h2 className="mt-2.5 text-sm in-[.heading]:mt-0">{children}</h2>;

/** Renames after a pause or when the field is left, because responses and checks refer to the name. */
export function NameInput({ id, value, taken, onCommit, autoFocus }: { id?: string; value: string; taken: string[]; onCommit: (name: string) => void; autoFocus?: boolean }) {
  const [text, setText] = useState(value);
  const problem = !/^[a-zA-Z0-9_-]{1,64}$/.test(text) ? tr("Use letters, numbers, _ or -, without spaces.") : taken.includes(text) ? tr("This name is already used.") : "";
  const commit = () => {
    if (!problem && text !== value) onCommit(text);
  };
  useEffect(() => {
    if (problem || text === value) return;
    const t = setTimeout(() => onCommit(text), 600);
    return () => clearTimeout(t);
  }, [text, value, problem, onCommit]);
  return (
    <>
      <Input
        id={id}
        className={CODE}
        spellCheck={false}
        autoFocus={autoFocus}
        value={text}
        ref={(el) => el?.setCustomValidity(problem)}
        aria-invalid={problem !== ""}
        aria-describedby={problem ? `${id}-problem` : undefined}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key !== "Enter") return;
          e.preventDefault();
          commit();
        }}
      />
      {problem && <span id={`${id}-problem`} className="error">{problem}</span>}
    </>
  );
}

/**
 * A section that new entries start open. Typing in it must not close it. What is inside is drawn
 * the first time it opens, because hundreds of closed forms take a second. Those hold what the
 * server already took, so the form has nothing to check in them.
 */
export function Item({ startOpen, summary, children }: { startOpen: boolean; summary: ReactNode; children: ReactNode }) {
  const [open, setOpen] = useState(startOpen);
  const seen = useRef(false);
  seen.current ||= open;
  return (
    <details className="item" open={open} onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>{summary}</summary>
      {seen.current && children}
    </details>
  );
}

export function Check({ label, checked, onChange }: { label: string; checked: boolean; onChange: (v: boolean) => void }) {
  return <label className="tick"><Checkbox checked={checked} onCheckedChange={(v) => onChange(v === true)} /> {label}</label>;
}
