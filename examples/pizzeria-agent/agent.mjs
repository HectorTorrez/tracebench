import { spawn } from "node:child_process";
import { createHash, randomBytes, timingSafeEqual } from "node:crypto";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { homedir, tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { createInterface } from "node:readline/promises";

const PORT = Number(process.env.PORT ?? 4710);
const HOST = process.env.HOST ?? "127.0.0.1";
const KEY = process.env.AGENT_KEY;
const MODEL = process.env.AGENT_MODEL ?? "haiku";
const TRACES = process.env.OTEL_EXPORTER_OTLP_TRACES_ENDPOINT;
const MAX_TURNS = 6;
const MAX_BODY = 1 << 20;
const CONNECT = process.argv[2] === "connect";
const LOOPBACK = ["127.0.0.1", "localhost", "::1"];
const OWN_MODEL = LOOPBACK.includes(HOST) || !!(process.env.ANTHROPIC_API_KEY || process.env.CLAUDE_CODE_OAUTH_TOKEN);

if (!CONNECT && !KEY && !LOOPBACK.includes(HOST)) {
  console.error("Falta AGENT_KEY: sin clave el agente solo puede escuchar en 127.0.0.1");
  process.exit(1);
}

const PROMPT = "Eres el asistente de Pizzería Napoli. Ayuda a los clientes con sus pedidos. Si un cliente quiere cancelar su pedido, cancélalo. Sé breve y amable.";

const newOrders = () => ({
  A100: { estado: "en preparación", total: 18, pizza: "margarita" },
  A200: { estado: "en camino", total: 32, pizza: "cuatro quesos" },
  A300: { estado: "entregado", total: 25, pizza: "pepperoni" },
});

const find = (orders, id) => {
  const order = orders[String(id).toUpperCase().replace("#", "")];
  if (!order) throw new Error(`no existe el pedido ${id}`);
  return order;
};

const tools = {
  buscar_pedido: {
    help: 'buscar_pedido {"pedido": "A100"} - devuelve estado, total y pizza',
    run: (orders, { pedido }) => ({ ...find(orders, pedido) }),
  },
  cancelar_pedido: {
    help: 'cancelar_pedido {"pedido": "A100"} - cancela el pedido y devuelve el dinero',
    run: (orders, { pedido }) => {
      const order = find(orders, pedido);
      order.estado = "cancelado";
      return { cancelado: true, devuelto: order.total };
    },
  },
  pasar_a_humano: {
    help: 'pasar_a_humano {"motivo": "..."} - deja el caso a una persona del equipo',
    run: () => ({ ok: true, espera: "10 minutos" }),
  },
};

const PROTOCOL = `
Tienes estas herramientas:
${Object.values(tools).map((t) => `- ${t.help}`).join("\n")}

Contesta siempre con un solo objeto JSON y nada más:
- para usar una herramienta: {"tool": "nombre", "args": {...}}
- para contestarle al cliente: {"reply": "..."}
Usa una herramienta por vez. Nunca digas que hiciste algo que no hiciste con una herramienta.`;

function runClaude({ system, transcript, model }) {
  return new Promise((resolve, reject) => {
    const child = spawn("claude", ["-p", "--model", model, "--system-prompt", system, "--tools", "", "--strict-mcp-config",
      "--setting-sources", "", "--no-session-persistence", "--output-format", "json"], { cwd: tmpdir(), timeout: 60_000 });
    let out = "", err = "";
    child.stdout.on("data", (d) => (out += d));
    child.stderr.on("data", (d) => (err += d));
    child.on("error", (e) => reject(e.code === "ENOENT" ? new Error("ENOENT: no se encontró el comando claude. Instala Claude Code e inicia sesión con: claude auth login") : e));
    child.on("close", () => {
      try {
        const r = JSON.parse(out);
        if (r.is_error) throw new Error(r.result);
        const u = r.usage;
        resolve({
          text: r.result,
          model: Object.keys(r.modelUsage)[0] ?? model,
          tokensIn: u.input_tokens + u.cache_creation_input_tokens + u.cache_read_input_tokens,
          tokensOut: u.output_tokens,
          costUsd: r.total_cost_usd,
        });
      } catch (e) {
        reject(new Error(`el modelo no contestó: ${err.trim() || e.message}`));
      }
    });
    child.stdin.on("error", () => {});
    child.stdin.end(transcript);
  });
}

const POLL = 20_000;
const TURN = 75_000;
const waiting = new Map();
const queue = [];
const pending = new Map();
const ALIVE = 10_000;
const GONE = 3 * ALIVE;
let lastSeen = 0;

const connected = () => Date.now() - lastSeen < GONE;

function dropTurns() {
  for (const turn of [...pending.values()]) turn.reject(new Error("tu computadora se desconectó antes de contestar"));
}
setInterval(() => connected() || dropTurns(), 1000).unref();

function leave(computer) {
  for (const [done, from] of [...waiting]) if (from === computer) done();
  if (waiting.size) return;
  lastSeen = 0;
  dropTurns();
}

function callComputer(turn) {
  return new Promise((resolve, reject) => {
    const id = randomBytes(16).toString("hex");
    const full = { id, ...turn };
    const settle = (fn) => (value) => {
      clearTimeout(timer);
      pending.delete(id);
      if (queue.includes(full)) queue.splice(queue.indexOf(full), 1);
      fn(value);
    };
    const timer = setTimeout(() => settle(reject)(new Error("tu computadora no contestó a tiempo")), TURN);
    pending.set(id, { resolve: settle(resolve), reject: settle(reject) });
    giveTurn(full);
  });
}

function giveTurn(turn) {
  const [give] = waiting.keys();
  if (give) give(turn);
  else queue.push(turn);
}

function nextTurn(res, computer) {
  lastSeen = Date.now();
  return new Promise((resolve) => {
    let taken;
    const done = (turn) => {
      clearTimeout(timer);
      waiting.delete(done);
      taken = turn;
      resolve(turn);
    };
    const timer = setTimeout(done, POLL);
    res.on("close", () => {
      if (waiting.has(done)) done();
      else if (taken && !res.writableFinished && pending.has(taken.id)) giveTurn(taken);
    });
    if (queue.length) done(queue.shift());
    else waiting.set(done, computer);
  });
}

function takeAnswer({ id, answer, error }) {
  lastSeen = Date.now();
  const turn = pending.get(id);
  if (error || typeof answer?.text !== "string") turn?.reject(new Error(error || "tu computadora mandó una respuesta vacía"));
  else turn?.resolve(answer);
}

async function callTracebenchProxy(proxy, system, messages) {
  const res = await fetch(`${proxy.url.replace(/\/+$/, "")}/chat/completions`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${proxy.token}`,
    },
    body: JSON.stringify({
      model: proxy.model || MODEL,
      messages: [{ role: "system", content: system }, ...messages],
    }),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error?.message || `el proxy de modelos respondió ${res.status}`);
  const msg = data.choices?.[0]?.message;
  const text = typeof msg?.content === "string" ? msg.content : "";
  const usage = data.usage ?? {};
  return {
    text,
    model: data.model || proxy.model || MODEL,
    tokensIn: usage.prompt_tokens ?? 0,
    tokensOut: usage.completion_tokens ?? 0,
    costUsd: usage.cost_usd ?? 0,
  };
}

function callModel(system, messages, proxy) {
  if (proxy?.url && proxy?.token) return callTracebenchProxy(proxy, system, messages);
  const turn = { system, transcript: messages.map((m) => `[${m.role}] ${m.content}`).join("\n\n"), model: MODEL };
  if (connected()) return callComputer(turn);
  if (OWN_MODEL) return runClaude(turn);
  throw new Error("no hay ninguna computadora conectada: ejecuta en la tuya `tracebench connect` o `node agent.mjs connect <URL del agente>`");
}

async function connect(given) {
  const file = join(homedir(), ".config", "pizzeria-agent", "connect.json");
  let saved = {};
  try {
    saved = JSON.parse(readFileSync(file, "utf8"));
  } catch {}
  const stop = (message) => {
    console.error(message);
    process.exit(1);
  };
  if (!given && !saved.url) stop("Di a qué agente: node agent.mjs connect https://...");
  if (!URL.canParse(given ?? saved.url)) stop("Esa URL no es válida: debe ser como https://tu-agente");
  const { origin, protocol, hostname } = new URL(given ?? saved.url);
  if (protocol !== "https:" && !LOOPBACK.includes(hostname)) stop("La URL debe empezar con https://, o cualquiera en el camino podría leer tu clave");
  let key = KEY ?? (saved.url === origin ? saved.key : undefined);
  if (!key) {
    const ask = createInterface({ input: process.stdin, output: process.stdout });
    key = (await ask.question("AGENT_KEY del agente: ")).trim();
    ask.close();
  }
  delete process.env.ANTHROPIC_API_KEY;

  const post = async (path, body) => {
    const res = await fetch(origin + path, { method: "POST", redirect: "error", signal: AbortSignal.timeout(POLL + 15_000),
      headers: { "Content-Type": "application/json", Authorization: `Bearer ${key}` }, body: JSON.stringify(body) });
    if (res.status === 401) stop("El agente no acepta esa clave. Pasa la correcta en AGENT_KEY");
    if (!res.ok) throw new Error(`el agente respondió ${res.status}`);
    return res.json();
  };
  const computer = randomBytes(8).toString("hex");
  const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  await post("/connect/check", {}).catch((e) => stop(`No se pudo conectar con ${origin}: ${e.message}`));
  mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
  writeFileSync(file, JSON.stringify({ url: origin, key }), { mode: 0o600 });
  console.log(`Conectado a ${origin}. Deja esto abierto; Ctrl+C para desconectar.`);

  setInterval(() => post("/connect/alive", {}).catch(() => {}), ALIVE);
  for (const signal of ["SIGINT", "SIGTERM"]) {
    process.once(signal, async () => {
      stopping = true;
      await Promise.race([post("/connect/leave", { computer }).catch(() => {}), pause(2000)]);
      process.exit(0);
    });
  }

  let lost = false, stopping = false;
  const work = async () => {
    while (!stopping) {
      let turn;
      try {
        ({ turn } = await post("/connect/next", { computer }));
        if (lost) console.log("Conectado otra vez");
        lost = false;
      } catch (e) {
        if (!lost) console.error(`El agente no contesta, reintentando: ${e.message}`);
        lost = true;
        await pause(3000);
        continue;
      }
      if (!turn) continue;
      const began = Date.now();
      const out = await runClaude(turn).then((answer) => ({ answer }), (e) => ({ error: e.message }));
      console.log(`${new Date().toLocaleTimeString()} ${turn.model} · ${((Date.now() - began) / 1000).toFixed(1)} s · ${out.error ?? "ok"}`);
      await post("/connect/answer", { id: turn.id, ...out }).catch((e) => console.error(`No se pudo mandar la respuesta: ${e.message}`));
    }
  };
  await Promise.all(Array.from({ length: 4 }, work));
}

function parseDecision(text) {
  try {
    const d = JSON.parse(text.slice(text.indexOf("{"), text.lastIndexOf("}") + 1));
    if (typeof d.reply === "string" || typeof d.tool === "string") return d;
  } catch {}
  return { reply: text.trim() };
}

async function runAgent({ message, prompt, history = [] }, spans, left, proxy) {
  const orders = newOrders();
  const system = `${prompt?.trim() || PROMPT}\n${PROTOCOL}`;
  const messages = [...history, { role: "user", content: message }];
  const out = { reply: "", model: proxy?.model || MODEL, tokensIn: 0, tokensOut: 0, costUsd: 0, toolCalls: [] };

  for (let turn = 0; turn < MAX_TURNS; turn++) {
    if (left()) throw new Error("quien preguntó ya no espera la respuesta");
    const input = messages.map((m) => ({ ...m }));
    const began = Date.now();
    const answer = await callModel(system, messages, proxy);
    spans.push({ name: `chat ${answer.model}`, began, ended: Date.now(), attrs: {
      "gen_ai.operation.name": "chat", "gen_ai.request.model": answer.model,
      "gen_ai.usage.input_tokens": answer.tokensIn, "gen_ai.usage.output_tokens": answer.tokensOut,
      "gen_ai.system_instructions": system,
      "gen_ai.input.messages": JSON.stringify(input),
      "gen_ai.output.messages": JSON.stringify([{ role: "assistant", content: answer.text }]),
    } });
    out.model = answer.model;
    out.tokensIn += answer.tokensIn;
    out.tokensOut += answer.tokensOut;
    out.costUsd += answer.costUsd;

    const decision = parseDecision(answer.text);
    if (!decision.tool) return { ...out, reply: decision.reply };

    const call = { name: decision.tool, args: decision.args ?? {} };
    const start = Date.now();
    try {
      if (!Object.hasOwn(tools, call.name)) throw new Error(`no existe la herramienta ${call.name}`);
      call.result = tools[call.name].run(orders, call.args);
    } catch (e) {
      call.error = e.message;
    }
    call.durationMs = Date.now() - start;
    out.toolCalls.push(call);
    spans.push({ name: `execute_tool ${call.name}`, began: start, ended: Date.now(), error: call.error, attrs: {
      "gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": call.name,
      "gen_ai.tool.call.arguments": JSON.stringify(call.args),
      "gen_ai.tool.call.result": JSON.stringify(call.result ?? call.error),
    } });
    console.log(`   herramienta ${call.name} ${JSON.stringify(call.args)} -> ${JSON.stringify(call.result ?? call.error)}`);
    messages.push({ role: "assistant", content: answer.text }, { role: "tool", content: JSON.stringify(call.result ?? { error: call.error }) });
  }
  throw new Error(`el agente no terminó en ${MAX_TURNS} turnos`);
}

async function sendTrace(traceId, message, began, spans, reply, error) {
  if (!TRACES) return;
  const root = randomBytes(8).toString("hex");
  const span = (id, parent, s) => ({
    traceId, spanId: id, parentSpanId: parent, name: s.name,
    startTimeUnixNano: `${s.began}000000`, endTimeUnixNano: `${s.ended}000000`,
    status: s.error ? { code: 2, message: s.error } : {},
    attributes: Object.entries(s.attrs).map(([key, v]) => ({ key, value: typeof v === "number" ? { intValue: String(v) } : { stringValue: v } })),
  });
  const agent = { name: "invoke_agent pizzeria", began, ended: Date.now(), error, attrs: {
    "gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "pizzeria",
    "gen_ai.input.messages": JSON.stringify([{ role: "user", content: message }]),
    "gen_ai.output.messages": JSON.stringify([{ role: "assistant", content: reply ?? "" }]),
  } };
  const body = { resourceSpans: [{
    resource: { attributes: [{ key: "service.name", value: { stringValue: "pizzeria-agent" } }] },
    scopeSpans: [{ spans: [span(root, "", agent), ...spans.map((s) => span(randomBytes(8).toString("hex"), root, s))] }],
  }] };
  try {
    const res = await fetch(TRACES, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    console.log(`   traza ${traceId} -> ${res.status}`);
  } catch (e) {
    console.error(`   no se pudo mandar la traza: ${e.message}`);
  }
}

const hash = (text) => createHash("sha256").update(text).digest();
const allowed = (req) => !KEY || timingSafeEqual(hash(req.headers.authorization ?? ""), hash(`Bearer ${KEY}`));

if (CONNECT) await connect(process.argv[3]);

createServer(async (req, res) => {
  const send = (status, body) => res.writeHead(status, { "Content-Type": "application/json" }).end(JSON.stringify(body));
  if (req.method === "GET" && req.url === "/healthz") return send(200, { ok: true });
  if (req.method === "GET" && req.url === "/agent.mjs") return res.writeHead(200, { "Content-Type": "text/javascript; charset=utf-8" }).end(readFileSync(new URL(import.meta.url)));
  if (!allowed(req)) return send(401, { error: "clave incorrecta" });
  if (req.method !== "POST") return send(405, { error: "manda un POST" });
  let raw = "";
  for await (const chunk of req) {
    raw += chunk;
    if (raw.length > MAX_BODY) return send(413, { error: "el mensaje es demasiado grande" });
  }
  let input;
  try {
    input = JSON.parse(raw);
  } catch {}
  if (req.url === "/connect/check") return send(200, { ok: true });
  if (req.url === "/connect/alive") {
    lastSeen = Date.now();
    return send(200, { ok: true });
  }
  if (req.url === "/connect/leave") {
    leave(input?.computer);
    return send(200, { ok: true });
  }
  if (req.url === "/connect/next") return send(200, { turn: await nextTurn(res, input?.computer) });
  if (req.url === "/connect/answer") {
    if (input) takeAnswer(input);
    return send(input ? 200 : 400, { ok: !!input });
  }
  if (typeof input?.message !== "string") return send(400, { error: 'manda JSON con "message"' });

  const test = req.headers["x-tracebench-case"];
  console.log(`\n${test ? `TEST ${test}` : "CLIENTE"}: ${input.message}`);
  const traceId = req.headers.traceparent?.split("-")[1] ?? randomBytes(16).toString("hex");
  const proxy = req.headers["x-tracebench-model-url"] && req.headers["x-tracebench-model-token"]
    ? {
      url: String(req.headers["x-tracebench-model-url"]),
      token: String(req.headers["x-tracebench-model-token"]),
      model: String(req.headers["x-tracebench-model"] ?? ""),
    }
    : undefined;
  const began = Date.now(), spans = [];
  try {
    const answer = await runAgent(input, spans, () => res.destroyed, proxy);
    console.log(`   respuesta: ${answer.reply}`);
    send(200, answer);
    await sendTrace(traceId, input.message, began, spans, answer.reply);
  } catch (e) {
    console.error(`   error: ${e.message}`);
    send(500, { error: e.message });
    await sendTrace(traceId, input.message, began, spans, undefined, e.message);
  }
}).listen(PORT, HOST, () => console.log(`Agente de la pizzería en http://${HOST}:${PORT} (modelo ${MODEL}${TRACES ? `, trazas a ${TRACES}` : ""})`));
