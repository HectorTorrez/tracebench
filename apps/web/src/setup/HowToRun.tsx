import { Link } from "@tanstack/react-router";
import { useConfig } from "../data/account";
import { tr } from "../i18n";

const models = () => `# Claude, ${tr("with")} ANTHROPIC_API_KEY
MODEL=claude-opus-5-6

# ${tr("Claude Code on this machine, without a key")}
MODEL=claude-code/claude-opus-5-6

# ${tr("Codex on this machine, without a key")}
MODEL=codex/<${tr("model")}>

# OpenAI, ${tr("with")} OPENAI_API_KEY
MODEL=openai/<${tr("model")}>

# ${tr("Another server with OpenAI's API")}
MODEL=openai/<${tr("model")}>
OPENAI_BASE_URL=http://localhost:11434/v1`;

/** Says what a project of your own needs to run. Only the simulated model can't run one. */
export function HowToRun({ children }: { children?: React.ReactNode }) {
  const config = useConfig();
  if (!config?.simulated) return null;
  return (
    <div className="callout grid gap-1.5">
      {children}
      <p>{config.accounts
        ? <>{tr("The simulated model only knows the two examples. Connect your own agent, or add an Anthropic API key in")} <Link to="/account" className="underline">{tr("Account")}</Link>.</>
        : tr("The simulated model only knows the two examples. Connect your own agent, or restart TraceBench with a real model, which costs money.")}</p>
      {!config.accounts && (
        <details>
          <summary>{tr("How to choose a model")}</summary>
          <p className="mt-2">{tr("Set these variables before you start TraceBench:")}</p>
          <pre>{models()}</pre>
        </details>
      )}
    </div>
  );
}
