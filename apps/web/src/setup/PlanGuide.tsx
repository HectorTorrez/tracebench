import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { useConfig } from "../data/account";
import { tr } from "../i18n";
import { Copy, Segments } from "../ui";

export type Program = "claude" | "codex" | "gemini" | "ollama" | "opencode";

export function Programs({ value, onChange }: { value: Program; onChange: (program: Program) => void }) {
  return (
    <Segments
      label={tr("Provider")}
      value={value}
      onChange={onChange}
      options={[
        { value: "claude", label: "Claude" },
        { value: "codex", label: "ChatGPT" },
        { value: "gemini", label: "Gemini" },
        { value: "ollama", label: "Ollama" },
        { value: "opencode", label: "OpenCode" },
      ]}
    />
  );
}

export function SignedIn({ program }: { program: Program }) {
  switch (program) {
    case "codex":
      return (
        <li>
          <p>{tr("Check that {0} is signed in to your plan:", "Codex")}</p>
          <Copy text="codex login status" />
          <p>{tr("Only if it says there is no session, sign in:")}</p>
          <Copy text="codex login" />
        </li>
      );
    case "gemini":
      return (
        <li>
          <p>{tr("Check that Gemini CLI is installed and signed in to your Google account:")}</p>
          <Copy text="gemini --version" />
          <p>{tr("If you haven't signed in yet, start it once and choose Login with Google:")}</p>
          <Copy text="gemini" />
        </li>
      );
    case "ollama":
      return (
        <li>
          <p>{tr("Check that Ollama is running and has at least one model:")}</p>
          <Copy text="ollama list" />
          <p>{tr("If it isn't running, start it with ollama serve. If you don't have a model yet, download one:")}</p>
          <Copy text="ollama pull llama3.2" />
        </li>
      );
    case "opencode":
      return (
        <li>
          <p>{tr("Check that OpenCode has models ready:")}</p>
          <Copy text="opencode models" />
          <p>{tr("Only if there are none, connect a provider:")}</p>
          <Copy text="opencode auth login" />
        </li>
      );
    default:
      return (
        <li>
          <p>{tr("Check that {0} is signed in to your plan:", "Claude Code")}</p>
          <Copy text="claude auth status" />
          <p>{tr("Only if it says there is no session, sign in:")}</p>
          <Copy text="claude auth login" />
        </li>
      );
  }
}

const modelExamples: Record<Program, string> = {
  claude: "claude-code/claude-opus-5-6",
  codex: "codex/gpt-6-luna",
  gemini: "gemini/gemini-2.5-pro",
  ollama: "ollama/llama3.2",
  opencode: "opencode/<provider/model>",
};

export function ModelWithPlan() {
  const [program, setProgram] = useState<Program>("claude");
  const command = useConfig()?.workspace ? "tracebench dev" : "make start";
  return (
    <div className="grid gap-3">
      <p>{tr("Your subscription or local model is enough: you don't need to create or paste any key. TraceBench uses the program you already have on your computer.")}</p>
      <Programs value={program} onChange={setProgram} />
      <ol className="steps">
        <SignedIn program={program} />
        <li>
          <p>{tr("Stop TraceBench with Ctrl+C in its terminal, and start it again from the same folder with this model:")}</p>
          <Copy text={`MODEL=${modelExamples[program]} ${command}`} />
          {program === "codex" && <p className="fine">{tr("To see the models of your account, run codex debug models.")}</p>}
          {program === "ollama" && <p className="fine">{tr("To see the models on your computer, run ollama list.")}</p>}
          {program === "opencode" && <p className="fine">{tr("To see the models available in OpenCode, run opencode models.")}</p>}
        </li>
        <li><p>{tr("Reload this page and run the tests. They run on your computer or count towards your plan's usage.")}</p></li>
      </ol>
    </div>
  );
}

export function AgentWithPlan() {
  const [program, setProgram] = useState<Program>("claude");
  const accounts = useConfig()?.accounts;
  const start = "node examples/pizzeria-agent/agent.mjs";
  const agentCommand = () => {
    switch (program) {
      case "codex":
        return `codex exec --skip-git-repo-check "${tr("the prompt and the message")}"`;
      case "gemini":
        return `gemini --output-format json -p "${tr("the prompt and the message")}"`;
      case "ollama":
        return `ollama run llama3.2 "${tr("the prompt and the message")}"`;
      case "opencode":
        return `opencode run --format json --model <provider/model> "${tr("the prompt and the message")}"`;
      default:
        return `claude -p "${tr("the message")}" --system-prompt "${tr("the prompt")}" --output-format json`;
    }
  };
  const agentNote = () => {
    switch (program) {
      case "codex":
        return tr("Start it without OPENAI_API_KEY or CODEX_API_KEY in its environment, or it may charge the API instead of your plan.");
      case "gemini":
        return tr("Start it without GEMINI_API_KEY or GOOGLE_API_KEY in its environment, or it may charge the API instead of your plan.");
      case "ollama":
        return tr("Ollama also exposes an OpenAI-compatible API at http://localhost:11434/v1 if you prefer calling it from code.");
      case "opencode":
        return tr("OpenCode uses the providers you connected with opencode auth login.");
      default:
        return tr("Start it without ANTHROPIC_API_KEY in its environment, or it may charge the API instead of your plan.");
    }
  };
  return (
    <details className="plan-guide">
      <summary>{tr("My agent uses my Claude or ChatGPT subscription, not an API")}</summary>
      <div className="grid gap-3 pt-3">
        <p>{tr("Then you don't need an API key. Your agent asks Claude Code, Codex, Gemini CLI, Ollama or OpenCode on your computer, and TraceBench only talks to your agent.")}</p>
        <p className="callout">
          {tr("Don't have an agent program, only a prompt? Choose “A model” above: it's simpler.")}{" "}
          {accounts && <>{tr("Then connect your computer in")} <Link to="/account" className="underline">{tr("Account")}</Link>.</>}
        </p>
        <Programs value={program} onChange={setProgram} />
        <ol className="steps">
          <SignedIn program={program} />
          <li>
            <p>{tr("In your agent's code, where it would call an API, run this program and read its answer:")}</p>
            <Copy text={agentCommand()} />
            <p className="fine">{agentNote()}</p>
          </li>
          <li>
            <p>{tr("Start your agent in a terminal and leave it open. To try it now, TraceBench's folder has a complete one that uses Claude Code:")}</p>
            <Copy text={accounts ? `AGENT_KEY="${tr("a password you make up")}" ${start}` : start} />
          </li>
          {accounts ? (
            <>
              <li>
                <p>{tr("This server can't see your localhost. Give the agent a public https address, such as with a tunnel, in another terminal:")}</p>
                <Copy text="cloudflared tunnel --url http://localhost:4710" />
              </li>
              <li><p>{tr("Put that https address in Agent URL, and in Agent key the same password you made up. Anyone could use your plan without it.")}</p></li>
            </>
          ) : (
            <>
              <li>
                <p>{tr("Put in Agent URL the address it says when it starts. The example's is:")}</p>
                <Copy text="http://localhost:4710" />
              </li>
              <li><p>{tr("Leave Agent key empty. It isn't the key of Claude or ChatGPT: it's a password that you make up, only if you want your agent to refuse others.")}</p></li>
            </>
          )}
          <li><p>{tr("Press Send message below. If it answers, you can run the tests.")}</p></li>
        </ol>
        <p className="fine">{tr("Your plan is for your own use. Check the provider's terms before you offer it to other people.")}</p>
      </div>
    </details>
  );
}
