import { Link } from "@tanstack/react-router";
import { useConfig } from "../data/account";
import { tr } from "../i18n";
import { ModelWithPlan } from "./PlanGuide";

const models = () => `# Claude, ${tr("with")} ANTHROPIC_API_KEY
MODEL=claude-opus-5-6

# OpenAI, ${tr("with")} OPENAI_API_KEY
MODEL=openai/<${tr("model")}>

# OpenRouter, ${tr("with")} OPENROUTER_API_KEY
MODEL=openrouter/<${tr("model")}>

# Google Gemini, ${tr("with")} GOOGLE_API_KEY
MODEL=google/<${tr("model")}>

# ${tr("Another server with OpenAI's API")}
MODEL=openai/<${tr("model")}>
OPENAI_BASE_URL=http://localhost:11434/v1`;

export function HowToRun({ children }: { children?: React.ReactNode }) {
  const config = useConfig();
  if (!config?.simulated) return null;
  return (
    <div className="callout grid gap-1.5">
      {children}
      <p>{config.accounts
        ? <>{tr("The simulated model only knows the two examples. To run this project, connect your Claude or ChatGPT plan, without any key, or add an API key in")} <Link to="/account" className="underline">{tr("Account")}</Link>. {tr("You can also connect your own agent.")}</>
        : tr("The simulated model only knows the two examples. To run this project, start TraceBench with a real model or connect your own agent.")}</p>
      {!config.accounts && (
        <>
          <details className="plan-guide">
            <summary>{tr("With my Claude or ChatGPT subscription, without a key")}</summary>
            <div className="pt-3"><ModelWithPlan /></div>
          </details>
          <details>
            <summary>{tr("With an API key or a local model")}</summary>
            <p className="mt-2">{tr("An API is charged apart from your subscription. Set these variables before you start TraceBench:")}</p>
            <pre>{models()}</pre>
          </details>
        </>
      )}
    </div>
  );
}
