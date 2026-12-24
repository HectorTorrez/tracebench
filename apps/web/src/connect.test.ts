import { expect, test } from "vitest";
import { EXAMPLES, terminal } from "./connect";

test("every variable is exported in quotes, so a key's placeholder doesn't break the shell", () => {
  for (const example of EXAMPLES) {
    const [install, ...lines] = terminal(example, "OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer%20<your trace key>").split("\n");
    expect(install).toBe(example.install);
    expect(lines[0]).toBe('export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer%20<your trace key>"');
    expect(lines).toHaveLength(1 + example.env.length);
    for (const line of lines) expect(line).toMatch(/^export [A-Z_]+="[^"]+"$/);
  }
});
