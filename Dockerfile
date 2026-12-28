# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:24-alpine AS web-builder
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
RUN apk add --no-cache ca-certificates tzdata 7zip poppler-utils
WORKDIR /app
COPY --from=go-builder /out/guttarr /usr/local/bin/guttarr
ENV GUTTARR_ADDR=:8787 \
    GUTTARR_DATA_DIR=/config
VOLUME ["/config"]
EXPOSE 8787
ENTRYPOINT ["/usr/local/bin/guttarr"]
