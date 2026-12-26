import { Link } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import type { Suggestion } from "../api";
import { useConfig } from "../data/account";
import { useSuggestTests } from "../data/projects";
import { plural, tr } from "../i18n";
import { Modal, ModalClose } from "../ui";
import { checkText } from "./CheckEditor";
import type { ToolDraft } from "./draft";

/**
 * Tests that a model proposes. Nothing is added until the person chooses it. `saved` is false
 * while the server has an older project than the page, because it reads its own.
 */
export function SuggestTests({ projectId, tools, external, saved, onAdd, onClose }: {
  projectId: string; tools: ToolDraft[]; external: boolean; saved: boolean; onAdd: (list: Suggestion[]) => void; onClose: () => void;
}) {
  const config = useConfig();
  const suggest = useSuggestTests(projectId);
  const [left, setLeft] = useState<ReadonlySet<string>>(new Set());
  // Closing stops the request, which costs money.
  const stop = useRef<AbortController>(null);
  useEffect(() => () => stop.current?.abort(), []);
  const ask = () => {
    stop.current = new AbortController();
    suggest.mutate(stop.current.signal, {
      // What needs an answer first isn't chosen for them.
      onSuccess: (list) => setLeft(new Set(list.filter((s) => s.question).map((s) => s.case.id))),
    });
  };
  const list = suggest.data;
  const chosen = list?.filter((s) => !left.has(s.case.id)) ?? [];
  const effects = external ? tools.filter((t) => t.effect).map((t) => t.name) : [];
  const toggle = (id: string, on: boolean) => setLeft((was) => {
    const next = new Set(was);
    if (on) next.delete(id);
    else next.add(id);
    return next;
  });

  return (
    <Modal title={tr("Suggest tests")} wide={!!list?.length} onClose={onClose}>
      {/* Not a form: this opens from inside the project's one. */}
      <div className="form" onInput={(e) => e.stopPropagation()}>
        {!list && <p>{tr("A model proposes the tests that are missing. You choose which to add.")}</p>}
        {config?.simulated ? (
          <p className="callout">
            {tr("The simulated model can't suggest tests: this needs a real one.")}{" "}
            {config.accounts ? <Link to="/account" className="underline">{tr("Account")}</Link> : tr("Restart TraceBench with MODEL set, such as MODEL=claude-opus-5-6, or MODEL=claude-code/claude-opus-5-6 to use your Claude Code session without a key.")}
          </p>
        ) : !list && <p className="fine">{tr("It makes one request to {0}, which may cost money. No test runs.", config?.model ?? "")}</p>}
        {!saved && !list && !suggest.isPending && <p className="callout">{tr("Your last changes aren't saved yet. Fill in the required fields first.")}</p>}
        {external && !!list?.length && (
          <p className="callout">{effects.length > 0
            ? tr("Your agent's own tools run for real when you run these tests. These change something: {0}.", effects.join(", "))
            : tr("Your agent's own tools run for real when you run these tests.")}</p>
        )}
        {suggest.error && <p className="error" role="alert">{suggest.error.message}</p>}
        <div role="status">
          {suggest.isPending && <p className="fine">{tr("Looking for what is missing… This can take a minute.")}</p>}
          {list?.length === 0 && <p>{tr("The model found nothing to add.")}</p>}
        </div>
        {!!list?.length && (
          <ul className="suggestions" aria-label={tr("Suggested tests")}>
            {list.map(({ case: c, responses, why, rule, question }) => (
              <li key={c.id}>
                <Checkbox id={c.id} checked={!left.has(c.id)} onCheckedChange={(on) => toggle(c.id, on === true)} />
                <div>
                  <label htmlFor={c.id}>{c.title}</label>
                  {why && <p className="fine">{why}</p>}
                  {c.history?.map((h, i) => <p className="said" key={i}><b>{h.role === "user" ? tr("User") : tr("Assistant")}:</b> {h.content}</p>)}
                  <p className="said">{c.message}</p>
                  {c.expect && <p>{c.expect}</p>}
                  <ul className="fine">{c.checks.map((k, i) => <li key={i}>{checkText(k)}</li>)}</ul>
                  {rule && <p className="fine">{tr("From the prompt: “{0}”", rule)}</p>}
                  {responses.map((r, i) => (
                    <p className="fine" key={i}>{tr("Adds a mock response to {0}:", r.tool)} <code>{Object.entries(r.when).map(([k, v]) => `${k}=${v}`).join(", ")} → {r.result}</code></p>
                  ))}
                  {question && <p className="callout"><strong>{tr("You decide:")}</strong> {question}</p>}
                </div>
              </li>
            ))}
          </ul>
        )}
        {chosen.some((s) => s.responses.length > 0) && <p className="fine">{tr("Changing the project's tools marks its earlier results as outdated.")}</p>}
        <footer>
          <ModalClose variant="outline">{tr("Cancel")}</ModalClose>
          {list?.length
            ? <ModalClose disabled={chosen.length === 0} onClick={() => onAdd(chosen)}>{tr("Add {0}", plural(chosen.length, "test"))}</ModalClose>
            : <Button type="button" disabled={!config || config.simulated || !saved || suggest.isPending} onClick={ask}>{suggest.isPending ? tr("Thinking…") : suggest.error || list ? tr("Try again") : tr("Suggest")}</Button>}
        </footer>
      </div>
    </Modal>
  );
}
