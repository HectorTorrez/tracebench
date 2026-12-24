import { tr } from "./i18n";

/** The shape of a page that is on its way. It waits a moment, so a fast answer never blinks. */
export function Loading({ label, rows = 5 }: { label?: string; rows?: number }) {
  return (
    <div className="loading">
      <p className="sr-only" role="status">{label ?? tr("Loading…")}</p>
      <i className="title" />
      <i className="line" />
      <div>{Array.from({ length: rows }, (_, i) => <i key={i} />)}</div>
    </div>
  );
}
