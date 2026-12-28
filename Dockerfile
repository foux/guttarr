# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:26-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
RUN npm install -g "$(node -p 'require("./package.json").packageManager')"
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go-builder
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w -X main.Version=${VERSION}" -o /out/guttarr ./cmd/guttarr

FROM alpine:3.25
RUN apk upgrade --no-cache \
    && apk add --no-cache ca-certificates tzdata 7zip poppler-utils \
    && addgroup -S -g 1000 guttarr \
    && adduser -S -D -H -u 1000 -G guttarr guttarr \
    && mkdir -p /app /config \
    && chown -R 1000:1000 /app /config
WORKDIR /app
COPY --from=go-builder /out/guttarr /usr/local/bin/guttarr
ENV GUTTARR_ADDR=:8787 \
    GUTTARR_DATA_DIR=/config
USER 1000:1000
VOLUME ["/config"]
EXPOSE 8787
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=5 \
    CMD sh -c 'h="${GUTTARR_ADDR%:*}"; p="${GUTTARR_ADDR##*:}"; case "$h" in ""|"0.0.0.0"|"[::]"|"::") h="127.0.0.1" ;; esac; wget -qO- "http://${h}:${p}/api/v1/health" >/dev/null || exit 1'
ENTRYPOINT ["/usr/local/bin/guttarr"]
