# syntax=docker/dockerfile:1.7
# Mikan Protocol 2 bot addon: Go 1.27 worker + official @getmikan/sdk bridge.
# Non-root distroless image (UID 65532), read-only rootfs compatible.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG ADDON_ID=mikan-tg-bot
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.addonID=${ADDON_ID}" \
      -o /out/mikan-tg-bot ./cmd/mikan-tg-bot

FROM node:24-bookworm-slim AS sdk
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund
COPY service/ ./service/
COPY internal/addon/ui/ ./internal/addon/ui/
RUN npm test

FROM gcr.io/distroless/nodejs24-debian13:nonroot
WORKDIR /app
COPY --from=sdk /app/node_modules ./node_modules
COPY package.json ./
COPY --from=sdk /app/service/main.js /app/service/panel.js ./service/
COPY --from=build /out/mikan-tg-bot ./mikan-tg-bot
ENV GOMEMLIMIT=96MiB \
    GOGC=50 \
    NODE_OPTIONS="--max-old-space-size=48 --no-warnings"
USER 65532:65532
CMD ["service/main.js"]
