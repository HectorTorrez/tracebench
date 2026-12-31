# El agente de la pizzería en un servidor. Se construye desde esta carpeta:
#   docker build -t pizzeria-agent examples/pizzeria-agent
#   docker run -p 127.0.0.1:4710:4710 -e AGENT_KEY=... pizzeria-agent
#   node agent.mjs connect http://localhost:4710   # el modelo, en tu computadora
FROM node:24-slim
RUN npm install --global @anthropic-ai/claude-code@2.1.358 && claude --version
WORKDIR /app
COPY agent.mjs ./
USER node
ENV HOST=0.0.0.0 PORT=4710 DISABLE_AUTOUPDATER=1
EXPOSE 4710
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
  CMD node -e "fetch('http://127.0.0.1:4710/healthz').then((r) => process.exit(r.ok ? 0 : 1), () => process.exit(1))"
CMD ["node", "agent.mjs"]
