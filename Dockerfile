# TraceBench in a container, for the person running it:
#
#   docker build -t tracebench --build-arg VERSION="$(git describe --tags --always)" .
#   docker run --rm -p 127.0.0.1:4680:4680 -e ALLOW_NO_ACCOUNTS=1 -v tracebench:/data tracebench
#
# Without accounts, whoever reaches the port can read every trace and spend your
# credits. A container has to listen on all its addresses, so what protects it is
# publishing the port on 127.0.0.1 only: a plain "-p 4680:4680" opens it to your
# network. That is why the image doesn't set ALLOW_NO_ACCOUNTS itself and won't start
# without it. To open it to other people, set up accounts instead (see README.md).
#
# /data has the database and the key that decrypts its saved secrets: back up both.

FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src
RUN npm install --global pnpm@11.23.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/web/package.json apps/web/
RUN pnpm install --frozen-lockfile
COPY apps/web apps/web
RUN pnpm --filter tracebench-web build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS api
WORKDIR /src
COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download
COPY apps/api ./
COPY --from=web /src/apps/web/dist static/dist
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /tracebench .

# The command that people install from the server to connect their computers.
FROM api AS downloads
COPY scripts/downloads.sh /downloads.sh
RUN sh /downloads.sh "$VERSION" /src /downloads

# Alpine brings the certificates that model providers need and wget for the health check.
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
