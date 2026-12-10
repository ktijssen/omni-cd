# Frontend build stage. The bundle is the same for every platform, so it is
# built once, natively, on the build machine.
FROM --platform=$BUILDPLATFORM node:26-alpine AS frontend

WORKDIR /frontend
COPY frontend/package.json ./
RUN npm install
COPY frontend/ .
# Bundle only -- type checking runs via `task check`, not in the release build.
RUN npm run build:app

# Go build stage. Runs natively on the build machine and cross-compiles for
# the target platform, instead of building under QEMU emulation.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

RUN apk add --no-cache git

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /internal/web/dist ./internal/web/dist
ARG APP_VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags "-X main.version=${APP_VERSION}" -o /omni-cd ./cmd/omni-cd

# Runtime stage
FROM alpine:3.25

RUN apk add --no-cache \
    git \
    ca-certificates \
    && rm -rf /bin/sh \
    && rm -rf /bin/ash \
    && rm -rf /bin/bash \
    && rm -rf /usr/bin/env

COPY --from=builder /omni-cd /usr/local/bin/omni-cd

ENTRYPOINT ["omni-cd"]