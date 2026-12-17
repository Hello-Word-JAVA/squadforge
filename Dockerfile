# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-build
WORKDIR /web
COPY web/package.json web/package-lock.json ./
ENV PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1
RUN npm ci --include=dev --include=optional
COPY web/ ./
ENV NODE_OPTIONS="--max-old-space-size=3072"
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-build
WORKDIR /src
COPY server-go/go.mod server-go/go.sum ./
RUN go mod download
COPY server-go/ ./
COPY --from=web-build /web/dist ./internal/web/dist
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/squadforge-server ./cmd/squadforge-server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata curl && \
    addgroup -S squadforge && adduser -S -G squadforge -h /app squadforge && \
    mkdir -p /app/data && chown -R squadforge:squadforge /app
WORKDIR /app
COPY --from=go-build /out/squadforge-server /app/squadforge-server
USER squadforge
EXPOSE 7001
HEALTHCHECK --interval=10s --timeout=3s --start-period=15s --retries=5 \
  CMD curl -fsS http://127.0.0.1:7001/healthz || exit 1
ENTRYPOINT ["/app/squadforge-server", "--addr", "0.0.0.0:7001"]
