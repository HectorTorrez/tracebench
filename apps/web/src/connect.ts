/** Complete programs that send a trace here, to run as they are or to take the setup from. */
export type Example = { id: string; label: string; install: string; env: string[]; file: string; run: string; code: string };

const python = (imports: string, setup: string, call: string) => `${imports}
from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor

provider = TracerProvider()
provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
trace.set_tracer_provider(provider)
${setup}
with trace.get_tracer("my-agent").start_as_current_span("my-agent"):
${call}
`;

export const EXAMPLES: Example[] = [
  {
    id: "openai",
    label: "OpenAI (Python)",
    install: "pip install openai openinference-instrumentation-openai opentelemetry-sdk opentelemetry-exporter-otlp-proto-http",
    env: ["OPENAI_API_KEY=sk-..."],
    file: "agent.py",
    run: "python agent.py",
    code: python(
      "from openai import OpenAI\nfrom openinference.instrumentation.openai import OpenAIInstrumentor",
      "OpenAIInstrumentor().instrument(tracer_provider=provider)\n\nclient = OpenAI()\n",
      `    response = client.chat.completions.create(
        model="gpt-4.1-mini",
        messages=[
            {"role": "system", "content": "You are a weather assistant."},
            {"role": "user", "content": "Does it rain much in Lima?"},
        ],
    )
    print(response.choices[0].message.content)`,
    ),
  },
  {
    id: "anthropic",
    label: "Anthropic (Python)",
    install: "pip install --upgrade anthropic opentelemetry-sdk opentelemetry-exporter-otlp-proto-http",
    // The SDK makes its own spans, without the messages unless it is asked for them.
    env: ["ANTHROPIC_API_KEY=sk-ant-...", "ANTHROPIC_OPEN_TELEMETRY_TRACES_CONTENT_MODE=content"],
    file: "agent.py",
    run: "python agent.py",
    code: python(
      "from anthropic import Anthropic",
      "\nclient = Anthropic()\n",
      `    message = client.messages.create(
        model="claude-opus-5-6",
        max_tokens=16000,
        system="You are a weather assistant.",
        messages=[{"role": "user", "content": "Does it rain much in Lima?"}],
    )
    print("".join(block.text for block in message.content if block.type == "text"))`,
    ),
  },
  {
    id: "vercel",
    label: "Vercel AI SDK",
    install: "npm install ai@7 @ai-sdk/openai @ai-sdk/otel @opentelemetry/sdk-node @opentelemetry/exporter-trace-otlp-proto",
    env: ["OPENAI_API_KEY=sk-..."],
    file: "agent.mjs",
    run: "node agent.mjs",
    code: `import { openai } from "@ai-sdk/openai";
import { OpenTelemetry } from "@ai-sdk/otel";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-proto";
import { NodeSDK } from "@opentelemetry/sdk-node";
import { generateText, registerTelemetry } from "ai";

const sdk = new NodeSDK({ traceExporter: new OTLPTraceExporter() });
sdk.start();
registerTelemetry(new OpenTelemetry());

const { text } = await generateText({
  model: openai("gpt-4.1-mini"),
  instructions: "You are a weather assistant.",
  prompt: "Does it rain much in Lima?",
});
console.log(text);

await sdk.shutdown();
`,
  },
];

const exported = (lines: string[]) => lines.map((line) => {
  const at = line.indexOf("=") + 1;
  return `export ${line.slice(0, at)}"${line.slice(at)}"`;
});

/** What to paste in a terminal before the program: its packages and its variables. */
export const terminal = (example: Example, env: string) => [example.install, ...exported([...env.split("\n"), ...example.env])].join("\n");

/** Claude Code sends its own traces, with the session of a plan and no API key. It leaves
 * out what was said and done unless it is asked for them. */
export const claudeCode = (env: string) => exported([
  "CLAUDE_CODE_ENABLE_TELEMETRY=1", "CLAUDE_CODE_ENHANCED_TELEMETRY_BETA=1", "OTEL_TRACES_EXPORTER=otlp",
  ...env.split("\n"),
  "OTEL_LOG_USER_PROMPTS=1", "OTEL_LOG_TOOL_DETAILS=1", "OTEL_LOG_TOOL_CONTENT=1",
]).join("\n");
