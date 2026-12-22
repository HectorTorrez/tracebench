import { Link } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";
import { tr } from "./i18n";

/** A screen that couldn't open. */
export function Failed({ title, error, retry }: { title: string; error: Error; retry: () => void }) {
  return (
    <div className="grid justify-items-start gap-3 py-8" role="alert">
      <h1>{title}</h1>
      <p className="muted">{error.message.charAt(0).toUpperCase() + error.message.slice(1)}</p>
      <div className="row">
        <Button type="button" variant="outline" onClick={retry}>{tr("Try again")}</Button>
        <Link to="/">{tr("See all projects")}</Link>
      </div>
    </div>
  );
}
