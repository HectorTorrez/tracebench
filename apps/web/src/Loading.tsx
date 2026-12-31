import { tr } from "./i18n";

export function Loading({ label, rows = 5 }: { label?: string; rows?: number }) {
  return (
    <div className="loading">
      <p className="sr-only" role="status">{label ?? tr("Loading…")}</p>
      <i className="title" />
      <div>{Array.from({ length: rows }, (_, i) => <i key={i} />)}</div>
    </div>
  );
}
