FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src
RUN npm install --global pnpm@11.23.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/web/package.json apps/web/
RUN --mount=type=cache,id=pnpm,target=/root/.local/share/pnpm/store \
    pnpm install --frozen-lockfile
COPY apps/web apps/web
RUN pnpm --filter tracebench-web build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS api
WORKDIR /src
COPY apps/api/go.mod apps/api/go.sum ./
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod \
    go mod download
COPY apps/api ./
COPY --from=web /src/apps/web/dist static/dist
ARG TARGETOS TARGETARCH VERSION=dev
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /tracebench .

FROM api AS downloads
COPY scripts/downloads.sh /downloads.sh
ARG TARGETOS TARGETARCH VERSION=dev
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build \
    sh /downloads.sh "$VERSION" /src /downloads /tracebench "$TARGETOS/$TARGETARCH"

FROM alpine:3
RUN adduser -D -H -u 10001 tracebench && install -d -o tracebench -g tracebench -m 700 /data
COPY --from=api /tracebench /usr/local/bin/tracebench
COPY --from=downloads /downloads /usr/local/share/tracebench
USER 10001
ENV ADDR=0.0.0.0:4680 DOWNLOADS=/usr/local/share/tracebench DB_PATH=/data/tracebench.db
WORKDIR /data
VOLUME /data
EXPOSE 4680
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
  CMD wget -q -O /dev/null http://127.0.0.1:4680/healthz || exit 1
ENTRYPOINT ["tracebench"]
