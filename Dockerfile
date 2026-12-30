# syntax=docker/dockerfile:1

# dana is built as a multi-platform image. Build stages run on $BUILDPLATFORM and
# cross-compile Go for $TARGETOS/$TARGETARCH, so amd64 and arm64 images can be
# produced without QEMU emulation.

# Build the web/ Vite workspace (documentation UI + hosted browser modules) first.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Build the static Go binary for the requested target platform.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN mkdir -p /out/data \
    && chown 65532:65532 /out/data \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/dana ./cmd/dana

# Distroless runtime: no shell, nonroot UID/GID 65532.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETOS
ARG TARGETARCH
LABEL org.opencontainers.image.title="dana" \
      org.opencontainers.image.description="Generic, schema-driven analytics service by donix" \
      org.opencontainers.image.source="https://github.com/imdonix/dana" \
      org.opencontainers.image.url="https://hub.docker.com/r/imdonix/dana" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/dana /usr/local/bin/dana
COPY --from=build --chown=65532:65532 /out/data /var/lib/dana
ENV DANA_ADDR=:8080 \
    DANA_DB_PATH=/var/lib/dana/dana.db
EXPOSE 8080
VOLUME ["/var/lib/dana"]
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/dana"]
