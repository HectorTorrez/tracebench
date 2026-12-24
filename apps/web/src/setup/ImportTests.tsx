import { useMemo, useState } from "react";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { parseCsv } from "../csv";
import { plural, tr } from "../i18n";
import { Copy, Field, Modal, ModalClose } from "../ui";
import type { CaseDraft } from "./draft";
import { casesFrom } from "./import";

const example = () => `title,message,contains,excludes,expect
${tr("Refund window")},${tr("Can I return this after 40 days?")},30|${tr("receipt")},${tr("of course")},${tr("Explains the 30-day limit")}`;

/** Tests from a CSV file, or pasted from a spreadsheet. `room` is how many more the project takes. */
export function ImportTests({ room, onImport, onClose }: { room: number; onImport: (cases: CaseDraft[]) => void; onClose: () => void }) {
  const [text, setText] = useState("");
  const { cases, skipped } = useMemo(() => casesFrom(parseCsv(text)), [text]);
  const some = cases.slice(0, room);
  return (
    <Modal title={tr("Import tests")} onClose={onClose}>
      {/* Not a form: this opens from inside the project's one, and React would send that too. */}
      <div className="form" onInput={(e) => e.stopPropagation()}>
        <p>{tr("Choose a CSV file, or copy the rows from a spreadsheet and paste them here. Only the message column is needed.")}</p>
        <Field label={tr("CSV file")}>
          <Input type="file" accept=".csv,.tsv,.txt,text/csv" onChange={async (e) => {
            const file = e.target.files?.[0];
            if (file) setText(await file.text());
          }} />
        </Field>
        <Field label={tr("Rows")}>
          <Textarea className="max-h-52 min-h-28 font-mono md:text-[13px]" spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} />
        </Field>
        <details>
          <summary>{tr("Columns it understands")}</summary>
          <p className="fine my-2">{tr("Each text in contains and excludes becomes a check, separated by |. A judge column has criteria for an LLM judge. Without any, the test checks that the agent replies.")}</p>
          <Copy text={example()} />
        </details>
        <div role="status" className="grid gap-2">
          {cases.length > 0 && <p><strong>{tr("{0} to add", plural(some.length, "test"))}</strong></p>}
          {skipped > 0 && <p className="fine">{tr("Rows without a message, left out: {0}.", skipped)}</p>}
          {cases.length > room && <p className="callout">{tr("The project has room for {0} more, so the rest are left out.", plural(room, "test"))}</p>}
          {text.trim() !== "" && cases.length === 0 && <p className="error">{tr("There is no message in those rows.")}</p>}
        </div>
        {some.length > 0 && (
          <ul className="preview" tabIndex={0} aria-label={tr("Tests to add")}>
            {some.slice(0, 50).map((c) => <li key={c.id}><strong>{c.title}</strong><span>{plural(c.checks.length, "check")} · {c.message}</span></li>)}
            {some.length > 50 && <li><span>{tr("and {0} more", some.length - 50)}</span></li>}
          </ul>
        )}
        <footer>
          <ModalClose variant="outline">{tr("Cancel")}</ModalClose>
          <ModalClose disabled={some.length === 0} onClick={() => onImport(some)}>{tr("Add {0}", plural(some.length, "test"))}</ModalClose>
        </footer>
      </div>
    </Modal>
  );
}
