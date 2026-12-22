#!/bin/sh
# Sends one small agent trace the way an OpenTelemetry exporter would.
set -eu
url="${1:-http://127.0.0.1:4680}/v1/traces"
now=$(date +%s)
id=$(openssl rand -hex 16)
at() { printf '%s%03d000000' "$now" "$1"; }
# The answer, then its status and the address of a redirect on a last line.
answer=$(curl -sS "$url" -H 'Content-Type: application/json' -w '\n%{http_code} %{redirect_url}' -d @- <<JSON
{"resourceSpans":[{"scopeSpans":[{"spans":[
 {"traceId":"$id","spanId":"a000000000000001","name":"weather-agent","startTimeUnixNano":"$(at 0)","endTimeUnixNano":"$(at 940)",
  "attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"invoke_agent"}}]},
 {"traceId":"$id","spanId":"a000000000000002","parentSpanId":"a000000000000001","name":"chat example-model","startTimeUnixNano":"$(at 10)","endTimeUnixNano":"$(at 420)",
  "attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"chat"}},{"key":"gen_ai.usage.input_tokens","value":{"intValue":"212"}},{"key":"gen_ai.usage.output_tokens","value":{"intValue":"31"}},
   {"key":"gen_ai.input.messages","value":{"stringValue":"[{\"role\":\"user\",\"content\":\"Will it rain in San Salvador?\"}]"}}]},
 {"traceId":"$id","spanId":"a000000000000003","parentSpanId":"a000000000000001","name":"get_forecast","startTimeUnixNano":"$(at 430)","endTimeUnixNano":"$(at 930)","status":{"code":2,"message":"upstream timed out"},
  "attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"execute_tool"}},{"key":"gen_ai.tool.name","value":{"stringValue":"get_forecast"}},{"key":"gen_ai.tool.call.arguments","value":{"stringValue":"{\"city\":\"San Salvador\"}"}}]}
]}]}]}
JSON
) || exit 1
status=$(printf '%s\n' "$answer" | tail -n 1)
body=$(printf '%s\n' "$answer" | sed '$d')
case "$status" in
  2*) echo "Sent $id" ;;
  3*) to=${status#* }; echo "Not sent: $url redirects. Try again with ${to%/v1/traces}" >&2; exit 1 ;;
  *) echo "Not sent: $url answered $status$body" >&2; exit 1 ;;
esac
