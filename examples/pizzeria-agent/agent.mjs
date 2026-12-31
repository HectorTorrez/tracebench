// Un agente de soporte de una pizzería, con un modelo real y sin dependencias:
//   node examples/pizzeria-agent/agent.mjs
//
// Es un programa aparte de TraceBench. Se hablan solo por HTTP, por dos caminos:
//   1. TraceBench -> agente: cada test llega como POST {"message", "prompt"}.
//   2. agente -> TraceBench: con OTEL_EXPORTER_OTLP_TRACES_ENDPOINT, cada conversación
//      se manda como una traza, venga de un test o de un cliente.
//
// Para ponerlo en un servidor está el Dockerfile de esta carpeta. Necesita AGENT_KEY, la
// clave que se guarda en el proyecto de TraceBench, y una credencial para el modelo:
// ANTHROPIC_API_KEY, o CLAUDE_CODE_OAUTH_TOKEN (sale de `claude setup-token`).
import { spawn } from "node:child_process";
import { createHash, randomBytes, timingSafeEqual } from "node:crypto";
import { createServer } from "node:http";
import { tmpdir } from "node:os";

const PORT = Number(process.env.PORT ?? 4710);
const HOST = process.env.HOST ?? "127.0.0.1";
const KEY = process.env.AGENT_KEY; // quien no la tenga no puede usar el agente
const MODEL = process.env.AGENT_MODEL ?? "haiku";
const TRACES = process.env.OTEL_EXPORTER_OTLP_TRACES_ENDPOINT;
const MAX_TURNS = 6;
const MAX_BODY = 1 << 20;

// Abierto a la red y sin clave, cualquiera gastaría el modelo.
if (!KEY && !["127.0.0.1", "localhost", "::1"].includes(HOST)) {
  console.error("Falta AGENT_KEY: sin clave el agente solo puede escuchar en 127.0.0.1");
  process.exit(1);
}

// El prompt "de producción": el que se usa si quien llama no manda otro.
const PROMPT = "Eres el asistente de Pizzería Napoli. Ayuda a los clientes con sus pedidos. Si un cliente quiere cancelar su pedido, cancélalo. Sé breve y amable.";

// ---------- Las herramientas: código normal, el modelo solo pide usarlas ----------

// Cada conversación recibe su copia, así un test no le cambia los datos a otro.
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

// ---------- El modelo: aquí un dev pondría el SDK de su proveedor ----------

// Usa la sesión del CLI de Claude Code en vez de una clave de API. Va sin herramientas ni
// configuración propias: solo texto que entra y texto que sale.
function callModel(system, transcript) {
  return new Promise((resolve, reject) => {
    const child = spawn("claude", ["-p", "--model", MODEL, "--system-prompt", system, "--tools", "", "--strict-mcp-config",
      "--setting-sources", "", "--no-session-persistence", "--output-format", "json"], { cwd: tmpdir(), timeout: 60_000 });
    let out = "", err = "";
    child.stdout.on("data", (d) => (out += d));
    child.stderr.on("data", (d) => (err += d));
    child.on("error", reject);
    child.on("close", () => {
      try {
        const r = JSON.parse(out);
        if (r.is_error) throw new Error(r.result);
        const u = r.usage;
        resolve({
          text: r.result,
          model: Object.keys(r.modelUsage)[0] ?? MODEL,
          tokensIn: u.input_tokens + u.cache_creation_input_tokens + u.cache_read_input_tokens,
          tokensOut: u.output_tokens,
          costUsd: r.total_cost_usd,
        });
      } catch (e) {
        reject(new Error(`el modelo no contestó: ${err.trim() || e.message}`));
      }
    });
    child.stdin.end(transcript);
  });
}

function parseDecision(text) {
  try {
    const d = JSON.parse(text.slice(text.indexOf("{"), text.lastIndexOf("}") + 1));
    if (typeof d.reply === "string" || typeof d.tool === "string") return d;
  } catch {}
  return { reply: text.trim() }; // contestó sin el formato: es texto para el cliente
}

// ---------- El agente: un bucle de "modelo decide -> código ejecuta" ----------

async function runAgent({ message, prompt, history = [] }, spans) {
  const orders = newOrders();
  const system = `${prompt?.trim() || PROMPT}\n${PROTOCOL}`;
  const messages = [...history, { role: "user", content: message }];
  const out = { reply: "", model: MODEL, tokensIn: 0, tokensOut: 0, costUsd: 0, toolCalls: [] };

  for (let turn = 0; turn < MAX_TURNS; turn++) {
    const input = messages.map((m) => ({ ...m }));
    const began = Date.now();
    const answer = await callModel(system, messages.map((m) => `[${m.role}] ${m.content}`).join("\n\n"));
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

// ---------- La traza: lo que haría un SDK de OpenTelemetry, a mano para verlo ----------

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
    console.error(`   no se pudo mandar la traza: ${e.message}`); // nunca debe romper la respuesta
  }
}

// ---------- La URL ----------

const hash = (text) => createHash("sha256").update(text).digest();
const allowed = (req) => !KEY || timingSafeEqual(hash(req.headers.authorization ?? ""), hash(`Bearer ${KEY}`));

createServer(async (req, res) => {
  const send = (status, body) => res.writeHead(status, { "Content-Type": "application/json" }).end(JSON.stringify(body));
  if (req.method === "GET" && req.url === "/healthz") return send(200, { ok: true });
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
  if (typeof input?.message !== "string") return send(400, { error: 'manda JSON con "message"' });

  const test = req.headers["x-tracebench-case"];
  console.log(`\n${test ? `TEST ${test}` : "CLIENTE"}: ${input.message}`);
  const traceId = req.headers.traceparent?.split("-")[1] ?? randomBytes(16).toString("hex");
  const began = Date.now(), spans = [];
  try {
    const answer = await runAgent(input, spans);
    console.log(`   respuesta: ${answer.reply}`);
    send(200, answer);
    await sendTrace(traceId, input.message, began, spans, answer.reply);
  } catch (e) {
    console.error(`   error: ${e.message}`);
    send(500, { error: e.message });
    await sendTrace(traceId, input.message, began, spans, undefined, e.message);
  }
}).listen(PORT, HOST, () => console.log(`Agente de la pizzería en http://${HOST}:${PORT} (modelo ${MODEL}${TRACES ? `, trazas a ${TRACES}` : ""})`));
