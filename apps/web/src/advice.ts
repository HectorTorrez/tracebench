import { type Check, type CheckDef, modelOf, passed, type Span, type Trace } from "./api";
import { tr } from "./i18n";

export type Advice = { text: string; code?: string; rule?: string };

const ANSWER = `{
  "reply": "…",
  "toolCalls": [
    {"name": "get_forecast", "args": {"city": "Lima"}, "result": {"rain": 5}}
  ]
}`;

type LocalProvider = "claude" | "codex" | "antigravity" | "ollama" | "opencode";

const detectProvider = (reason: string): LocalProvider =>
  /codex/i.test(reason) ? "codex"
    : /antigravity|\bagy\b/i.test(reason) ? "antigravity"
    : /ollama/i.test(reason) ? "ollama"
    : /opencode/i.test(reason) ? "opencode"
    : "claude";

const signIn = (provider: LocalProvider): Advice => {
  switch (provider) {
    case "codex":
      return { text: tr("Codex may have no session. Check it with codex login status on the computer where it runs. If there is none, sign in with your ChatGPT plan:"), code: "codex login" };
    case "antigravity":
      return { text: tr("Antigravity CLI may have no session. Check it with agy login --status on the computer where it runs. If there is none, sign in with your Google account:"), code: "agy login" };
    case "ollama":
      return { text: tr("Ollama may not be running on that computer. Start it and check your models:"), code: "ollama serve" };
    case "opencode":
      return { text: tr("OpenCode may have no provider connected. Connect one on the computer where it runs:"), code: "opencode auth login" };
    default:
      return { text: tr("Claude Code may have no session. Check it with claude auth status on the computer where it runs. If there is none, sign in with your Claude plan:"), code: "claude auth login" };
  }
};

const versionCommand: Record<LocalProvider, string> = {
  claude: "claude --version",
  codex: "codex --version",
  antigravity: "agy --version",
  ollama: "ollama --version",
  opencode: "opencode --version",
};

const inTerminal = (): Advice => ({ text: tr("Look at the terminal where your agent runs: the whole error is there.") });

function fromModel(reason: string): Advice[] {
  const provider = detectProvider(reason);
  if (/ENOENT|command not found|not on this machine/i.test(reason)) {
    return [{ text: tr("A program or a file that the agent needs isn't there. If it uses a local provider, install it on that computer and check that it answers:"), code: versionCommand[provider] }];
  }
  if (/\b429\b|rate.?limit|usage limit|hit your .*limit|quota|overloaded|\b529\b/i.test(reason)) {
    return [
      { text: tr("The model's limit was reached. Wait for it to reset, or use a smaller model.") },
      { text: tr("Run fewer tests at once: each one, and each repetition, counts towards your plan or your API.") },
    ];
  }
  if (/api.?key|credentials/i.test(reason)) {
    return [{ text: tr("The model's API key is missing or wrong. Set it where the agent or TraceBench starts, and start it again. If you use a local provider instead of an API, connect your computer in Account.") }];
  }
  if (/\b401\b|not logged in|log ?in\b|unauthori[sz]ed|authenticat|oauth|session expired/i.test(reason)) return [signIn(provider)];
  if (/time[d]? ?out|ETIMEDOUT|in time/i.test(reason)) {
    return [{ text: tr("Something took too long. Try again and, if it repeats, use a faster model or give the agent fewer steps.") }];
  }
  if (/ECONNREFUSED|ENOTFOUND|fetch failed|couldn't reach/i.test(reason)) {
    return [{ text: tr("A service it depends on didn't answer. Check that it is running, its address and your connection.") }];
  }
  return [];
}

export function adviseError(reason: string, accounts = false): Advice[] {
  if (/^couldn't reach your agent/.test(reason)) {
    return [
      { text: tr("Start your agent in a terminal and leave it open while the tests run. For the pizzeria example, from the TraceBench folder:"), code: "node examples/pizzeria-agent/agent.mjs" },
      { text: tr("Check that the port of the Agent URL is the one your agent says when it starts.") },
      { text: accounts
        ? tr("If the agent uses a tunnel, check that it is still open: many change their address each time.")
        : tr("localhost is the computer where TraceBench runs. If the agent is on another one, use that one's address.") },
    ];
  }
  if (/must lead to a public address|agent URL must start with https/.test(reason)) {
    return [
      { text: tr("This server can't see localhost or your network. Give your agent a public https address, such as with a tunnel, and put it in Agent URL:"), code: "cloudflared tunnel --url http://localhost:4710" },
      { text: tr("Anyone with that address could use your agent, so protect it with an agent key.") },
    ];
  }
  if (/^your agent answered 40[13]\b/.test(reason)) {
    return [
      { text: tr("The key of your agent and the one saved here don't match. In Settings, Agent key, press Create a key and start your agent again with the command it gives you.") },
      { text: tr("If you changed the address of the agent, its key was removed: create another one.") },
      { text: tr("It isn't your Claude or OpenAI key. If your agent doesn't ask for one, remove the saved key.") },
    ];
  }
  if (/^your agent answered 40[45]\b/.test(reason)) {
    return [{ text: tr("The agent is there, but not at that path. Check that the Agent URL has the whole path, such as /chat, and that it accepts POST.") }];
  }
  if (/^your agent answered \d+ instead of 200/.test(reason)) {
    return [{ text: tr("Use the final address of your agent, without redirects, and answer 200 when it goes well.") }];
  }
  if (/^the agent didn't answer in time/.test(reason)) {
    return [
      { text: tr("The agent has two minutes for each test. Look in its terminal for the step where it stays waiting.") },
      { text: tr("Limit its turns and put a time limit on each call to the model and to the tools, so that it always answers something.") },
    ];
  }
  if (/^the agent closed the connection/.test(reason)) {
    return [{ text: tr("The agent probably stopped with an error. Look at its terminal and start it again.") }, { text: tr("Catch the errors in your agent and answer 500 with the reason, so that you see it here.") }];
  }
  if (/^the agent answered \d+: /.test(reason)) return [...fromModel(reason.replace(/^the agent answered \d+: /, "")), inTerminal()];
  if (/^your agent('s answer| must answer| reported)/.test(reason)) {
    return [{ text: tr("The agent works, but its answer has another shape. It must answer with this JSON, where only reply is required:"), code: ANSWER }];
  }
  if (/^your computer (isn't connected|disconnected|didn't answer)/.test(reason)) {
    return [{ text: tr("On the computer with your plan, open a terminal, run this and leave it open:"), code: "tracebench connect" }, { text: tr("Check that the computer doesn't go to sleep while the tests run.") }];
  }
  if (/^the connected computer can't use this model/.test(reason)) return [{ text: tr("Choose another model in Account: the list has the ones of your plan.") }];
  if (/conversation is too large/.test(reason)) return [{ text: tr("Shorten the prompt, the earlier messages or what the tools return.") }];
  if (/^the run stopped after \d+ steps/.test(reason)) {
    return [{ text: tr("The agent went around in circles. Look for the call it repeats and tell it in the prompt when to stop."), rule: tr("If a tool doesn't give you what you need after two tries, stop and tell the person.") }];
  }
  if (/^the model declined to answer/.test(reason)) return [{ text: tr("Say in the prompt what the agent is for and why the request is legitimate, or try another model.") }];
  if (/^the model (stopped early|sent invalid|asked for|stopped for)/.test(reason)) {
    return [{ text: tr("The model answered in a way that can't be used. Run it again and, if it repeats, use a more capable model or simplify the tools' parameters.") }];
  }
  const known = fromModel(reason);
  if (known.length > 0) return known;
  if (/^(Claude Code|Codex|Antigravity CLI|Ollama|OpenCode)\b/.test(reason)) return [signIn(detectProvider(reason))];
  return [];
}

function instruction(k: CheckDef): string {
  switch (k.kind) {
    case "called": return tr("use {0}", k.tool);
    case "called_once": return tr("use {0} only once", k.tool);
    case "not_called": return tr("don't use {0}", k.tool);
    case "called_before": return tr("use {0} before {1}", k.tool, k.before);
    case "replies": return tr("always finish with a reply to the person");
    case "reply_contains": return tr("mention “{0}” in the reply", k.text);
    case "reply_excludes": return tr("don't mention “{0}” in the reply", k.text);
    case "judge": return k.text?.trim() ?? "";
    default: return "";
  }
}

function adviseCheck(k: CheckDef, { got }: Check, trace: Trace): Advice[] {
  const external = !!trace.setup?.agentUrl;
  const effect = trace.setup?.tools.find((t) => t.name === k.tool)?.effect;
  switch (k.kind) {
    case "called":
    case "called_once":
      if (got === "the call failed") return [{ text: tr("The agent did use {0}, but it returned an error. Open that step, read the error and fix the tool.", k.tool) }];
      if (got === "not called") return external ? [{ text: tr("If your agent did use {0}, it isn't reporting it: add it to toolCalls in its answer, with that exact name.", k.tool) }] : [{ text: tr("Check that the description of {0} says when to use it: the model chooses by it.", k.tool) }];
      if (/^called \d+ times/.test(got)) return [{ text: tr("It used {0} several times. If repeating it does harm, make the tool itself refuse the second call.", k.tool) }];
      return [{ text: tr("It used {0} with other data than the test expects. Compare them in that step: either the agent got them wrong, or the test asks for too much.", k.tool) }];
    case "not_called":
      return effect ? [{ text: tr("{0} changes something for real. Don't rely only on the prompt: make its code check the condition and return an error when it isn't met.", k.tool) }] : [];
    case "reply_contains":
      return got === "no reply" ? [] : [{ text: tr("If the reply is right but says it with other words, change the check: “{0}” has to appear as it is written.", k.text) }];
    case "reply_matches":
      return got === "no reply" ? [] : [{ text: got === "invalid regular expression" ? tr("The regular expression of the test isn't valid. Fix it in Tests.") : tr("Compare the reply with the regular expression of the test. Ask for that format in the prompt, or fix the expression.") }];
    case "max_steps":
      return [{ text: tr("It took too many steps. Join tools that are always used together, or tell the agent to ask for everything it needs first.") }];
    case "max_latency_ms":
      return [{ text: tr("It took too long. Look for the longest step: a faster model, a shorter prompt or fewer steps usually fix it.") }];
    case "max_cost_usd":
      return [{ text: got !== "cost unknown" ? tr("It cost too much. Use a cheaper model, or shorten the prompt and what the tools return.")
        : external ? tr("The cost isn't known: make your agent answer with costUsd, or remove this check.")
        : tr("This model's price isn't known, so this check can't pass. Remove it or use another model.") }];
    case "judge":
      if (got.startsWith("requires a real model")) return [{ text: tr("Nobody could grade this test. Start TraceBench with a model that judges; it can be the one of your plan:"), code: "JUDGE_MODEL=claude-code/claude-opus-5-6 make start" }];
      if (got.startsWith("judge unavailable: ")) return adviseError(got.slice("judge unavailable: ".length));
      return [];
    default:
      return [];
  }
}

const couldntJudge = (c: Check) => /^(requires a real model|judge unavailable)/.test(c.got);

function adviseStep(span: Span): Advice[] {
  const name = span.name.replace("execute_tool ", "");
  if (span.kind !== "tool") return fromModel(span.output);
  return [
    { text: tr("{0} returned an error. Open that step, read the error and check the data it received.", name) },
    ...fromModel(span.output),
    { text: tr("Tell the agent what to do when that tool fails, so that it doesn't make up the answer:"), rule: tr("If {0} fails, don't make up the result: say that you couldn't check it and offer an alternative.", name) },
  ];
}

export function adviseTrace(trace: Trace, accounts = false): Advice[] {
  const demo = trace.source === "demo";
  if (demo && modelOf(trace).endsWith(" (simulated)")) return [];
  if (trace.checks.length > 0 ? passed(trace) : trace.status !== "error") return [];
  const errors = trace.spans.filter((s) => s.status === "error");
  const generic: Advice = { text: tr("Open the step marked in red and read its error. Fix it and run it again.") };
  const last = trace.spans.at(-1);
  if (demo && last?.name === "reply" && last.status === "error") {
    const list = adviseError(last.output, accounts);
    return list.length > 0 ? list : [generic];
  }

  const defs = trace.setup?.case.checks ?? [];
  const failing = trace.checks.flatMap((check, i) => (!check.pass && defs[i] ? [{ check, def: defs[i] }] : []));
  const out: Advice[] = [];
  const wanted = [...new Set(failing.filter(({ check }) => !couldntJudge(check) && check.got !== "the call failed").map(({ def }) => instruction(def)).filter(Boolean))];
  if (wanted.length > 0) {
    const { title, expect } = trace.setup!.case;
    const rule = [tr("In cases like “{0}”: {1}.", title, wanted.join("; ")), expect.trim() && tr("What's right: {0}", expect.trim())].filter(Boolean).join(" ");
    out.push(trace.promptText?.includes(rule)
      ? { text: tr("The prompt already says this and the agent didn't follow it. Put it at the beginning and without exceptions, or try a more capable model.") }
      : { text: tr("Say it in the prompt. Start from this rule and make it more general, so that it works beyond this test:"), rule });
  }
  for (const { check, def } of failing) out.push(...adviseCheck(def, check, trace));
  if (failing.length === 0) {
    const cause = errors.find((e) => !errors.some((s) => s.parentId === e.id));
    if (cause) out.push(...adviseStep(cause));
  }
  const seen = new Set<string>();
  const list = out.filter((a) => !seen.has(a.text) && seen.add(a.text));
  return list.length > 0 ? list : [generic];
}
