# syntax=docker/dockerfile:1

# -----------------------------------------------------------------------------
# Stage 1: Build the React/Vite frontend (embedded into the Go binary)
# -----------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM node:24-alpine AS web-builder

WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm \
    npm ci --no-audit --no-fund

COPY web/index.html web/tsconfig.json web/vite.config.ts ./
COPY web/public ./public
COPY web/src ./src

RUN npm run build

# -----------------------------------------------------------------------------
# Stage 2: Build the static Go binary
# -----------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY main.go ./
COPY internal ./internal
COPY --from=web-builder /src/web/dist ./web/dist

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 \
    GOOS=${TARGETOS:-linux} \
    GOARCH=${TARGETARCH:-$(go env GOARCH)} \
    go build -trimpath -ldflags="-s -w -X sprouter/internal/cli.Version=${VERSION} -X sprouter/internal/cli.Commit=${COMMIT} -X sprouter/internal/cli.BuildDate=${BUILD_DATE}" -o /out/sprouter .

# -----------------------------------------------------------------------------
# Stage 3: Minimal hardened production runtime
# -----------------------------------------------------------------------------
FROM alpine:3.23 AS runtime

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 10001 -S sprouter \
    && adduser -u 10001 -S -G sprouter -H -s /sbin/nologin sprouter \
    && mkdir -p /data \
    && chown -R 10001:10001 /data

COPY --from=go-builder /out/sprouter /usr/local/bin/sprouter

USER 10001:10001
WORKDIR /data

ENV SERVER_HOST=0.0.0.0 \
    SERVER_PORT=9091 \
    DB_PATH=/data/sprouter.db \
    TRUST_PROXY=true \
    TMPDIR=/tmp

EXPOSE 9091

VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:${SERVER_PORT:-9091}/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/sprouter"]
