import { Button } from "@/components/ui/button";
import type { Advice } from "./advice";
import { tr } from "./i18n";
import { Copy } from "./ui";

/** What to do about a failure, under it. `onAdd` puts a rule in the project's prompt. */
export function Fixes({ list, onAdd }: { list: Advice[]; onAdd?: (rule: string) => void }) {
  if (list.length === 0) return null;
  return (
    <section className="fixes" aria-label={tr("How to fix it")}>
      <h2>{tr("How to fix it")}</h2>
      <ol className="steps">
        {list.map(({ text, code, rule }) => (
          <li key={text}>
            <p>{text}</p>
            {code && <Copy text={code} />}
            {rule && (onAdd
              ? <><blockquote>{rule}</blockquote><Button type="button" variant="outline" size="sm" onClick={() => onAdd(rule)}>{tr("Add it to the prompt")}</Button></>
              : <Copy text={rule} />)}
          </li>
        ))}
      </ol>
    </section>
  );
}
