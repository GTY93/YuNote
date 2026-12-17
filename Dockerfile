# syntax=docker/dockerfile:1
# Multi-stage build: Vue 3 + Vite frontend, Go backend with embedded assets,
# final image is a slim Debian runtime running as non-root 1000:1000.

ARG NODE_IMAGE=node:22-alpine
ARG GO_IMAGE=golang:1.22-alpine
ARG RUNTIME_IMAGE=debian:bookworm-slim

FROM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM ${GO_IMAGE} AS build
WORKDIR /src/server
ENV CGO_ENABLED=0
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=web /src/web/dist ./web/dist
RUN go build -trimpath -ldflags "-s -w" -o /out/yunote .

FROM ${RUNTIME_IMAGE}
ARG VERSION=1.0.0-alpha.2
LABEL org.opencontainers.image.title="YuNote" \
      org.opencontainers.image.description="YuNote · 宇见便签 — 一个链接一张纯文本便签" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.source="https://github.com/GTY93/YuNote"

RUN groupadd -g 1000 yunote \
 && useradd -u 1000 -g 1000 -M -s /usr/sbin/nologin yunote \
 && mkdir -p /app/data \
 && chown -R 1000:1000 /app

COPY --from=build /out/yunote /app/yunote
WORKDIR /app
USER 1000:1000
ENV YN_ADDR=0.0.0.0:8098 \
    YN_DATA_DIR=/app/data
VOLUME ["/app/data"]
EXPOSE 8098
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD ["/app/yunote", "-healthcheck"]
ENTRYPOINT ["/app/yunote"]
