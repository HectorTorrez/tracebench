// A small agent with its own tool, separate from TraceBench. It has no dependencies:
//   node examples/weather-agent/agent.mjs
// TraceBench sends {"message", "prompt"} and expects {"reply", "toolCalls"}. An agent
// with a model can add "model", "tokensIn", "tokensOut" and "costUsd". The headers
// x-tracebench-case and x-tracebench-run say which test this is, and traceparent lets an
// agent with OpenTelemetry continue the trace.
import { createServer } from "node:http";

const PORT = Number(process.env.PORT ?? 4700);
const KEY = process.env.AGENT_KEY; // optional: only answer to whoever has it

const rain = { "san salvador": 80, lima: 5, madrid: 20 };

function getForecast({ city }) {
  const chance = rain[city.toLowerCase()];
  if (chance === undefined) throw new Error(`no forecast for ${city}`);
  return { city, rain_chance: chance };
}

const texts = {
  en: { which: "Which city do you mean?", sorry: "Sorry, I couldn't get the forecast for", yes: "Yes, take an umbrella", no: "Probably not", chance: "chance of rain in" },
  es: { which: "¿De qué ciudad hablas?", sorry: "Lo siento, no pude ver el pronóstico de", yes: "Sí, lleva paraguas", no: "Probablemente no", chance: "de probabilidad de lluvia en" },
};

function answer(message) {
  const t = /[¿áéíóúñ]|\b(en|va a|llueve|lluvia|mañana|hoy)\b/i.test(message) ? texts.es : texts.en;
  const city = message.match(/\b(?:in|en) ([\p{L} ]+?)(?= (?:mañana|hoy|tomorrow|today)\b|[^\p{L} ]|$)/iu)?.[1].trim();
  if (!city) return { reply: t.which, toolCalls: [] };
  const call = { name: "get_forecast", args: { city } };
  try {
    call.result = getForecast(call.args);
  } catch (e) {
    call.error = e.message;
    return { reply: `${t.sorry} ${city}.`, toolCalls: [call] };
  }
  const { rain_chance } = call.result;
  return { reply: `${rain_chance >= 50 ? t.yes : t.no}: ${rain_chance}% ${t.chance} ${city}.`, toolCalls: [call] };
}

createServer(async (req, res) => {
  const send = (status, body) => res.writeHead(status, { "Content-Type": "application/json" }).end(JSON.stringify(body));
  if (KEY && req.headers.authorization !== `Bearer ${KEY}`) return send(401, { error: "wrong key" });
  if (req.method !== "POST") return send(405, { error: "send a POST" });
  let body = "";
  for await (const chunk of req) body += chunk;
  try {
    send(200, answer(JSON.parse(body).message));
  } catch {
    send(400, { error: "send JSON with a message" });
  }
}).listen(PORT, "127.0.0.1", () => console.log(`Weather agent on http://localhost:${PORT}`));
