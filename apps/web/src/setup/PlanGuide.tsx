import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { useConfig } from "../data/account";
import { tr } from "../i18n";
import { Copy, Segments } from "../ui";

type Program = "claude" | "codex";

function Programs({ value, onChange }: { value: Program; onChange: (program: Program) => void }) {
  return <Segments label={tr("Your plan")} value={value} onChange={onChange} options={[{ value: "claude", label: "Claude" }, { value: "codex", label: "ChatGPT" }]} />;
}

/** A plan needs no key, but it does need the program signed in to it. */
export function SignedIn({ program }: { program: Program }) {
  const codex = program === "codex";
  return (
    <li>
      <p>{tr("Check that {0} is signed in to your plan:", codex ? "Codex" : "Claude Code")}</p>
      <Copy text={codex ? "codex login status" : "claude auth status"} />
      <p>{tr("Only if it says there is no session, sign in:")}</p>
      <Copy text={codex ? "codex login" : "claude auth login"} />
    </li>
  );
}

/** Starts TraceBench again with the plan as its model. Only for a server without accounts. */
export function ModelWithPlan() {
  const [program, setProgram] = useState<Program>("claude");
  const command = useConfig()?.workspace ? "tracebench dev" : "make start";
  return (
    <div className="grid gap-3">
      <p>{tr("Your subscription is enough: you don't need to create or paste any key. TraceBench uses the program where you are already signed in.")}</p>
      <Programs value={program} onChange={setProgram} />
      <ol className="steps">
        <SignedIn program={program} />
        <li>
          <p>{tr("Stop TraceBench with Ctrl+C in its terminal, and start it again from the same folder with your plan as the model:")}</p>
          <Copy text={`MODEL=${program === "codex" ? "codex/gpt-6-luna" : "claude-code/claude-opus-5-6"} ${command}`} />
          {program === "codex" && <p className="fine">{tr("To see the models of your account, run codex debug models.")}</p>}
        </li>
        <li><p>{tr("Reload this page and run the tests. They count towards your plan's usage.")}</p></li>
      </ol>
    </div>
  );
}

/** How to start an agent of your own that uses a plan, and what goes in each field. */
export function AgentWithPlan() {
  const [program, setProgram] = useState<Program>("claude");
  const accounts = useConfig()?.accounts;
  const start = "node examples/pizzeria-agent/agent.mjs";
  return (
    <details className="plan-guide">
      <summary>{tr("My agent uses my Claude or ChatGPT subscription, not an API")}</summary>
      <div className="grid gap-3 pt-3">
        <p>{tr("Then you don't need an API key. Your agent asks Claude Code or Codex, which are already signed in on your computer, and TraceBench only talks to your agent.")}</p>
        <p className="callout">
          {tr("Don't have an agent program, only a prompt? Choose “A model” above: it's simpler.")}{" "}
          {accounts && <>{tr("Then connect your plan in")} <Link to="/account" className="underline">{tr("Account")}</Link>.</>}
        </p>
        <Programs value={program} onChange={setProgram} />
        <ol className="steps">
          <SignedIn program={program} />
          <li>
            <p>{tr("In your agent's code, where it would call an API, run this program and read its answer:")}</p>
            <Copy text={program === "codex" ? `codex exec --skip-git-repo-check "${tr("the prompt and the message")}"` : `claude -p "${tr("the message")}" --system-prompt "${tr("the prompt")}" --output-format json`} />
            <p className="fine">{program === "codex"
              ? tr("Start it without OPENAI_API_KEY or CODEX_API_KEY in its environment, or it may charge the API instead of your plan.")
              : tr("Start it without ANTHROPIC_API_KEY in its environment, or it may charge the API instead of your plan.")}</p>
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
