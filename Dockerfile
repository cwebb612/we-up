# syntax=docker/dockerfile:1

# 1. Build the web UI. Runs on the build machine's CPU for any target.
FROM --platform=$BUILDPLATFORM node:22-alpine AS ui
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci
COPY ui/ ./
RUN npm run build

# 2. Build the Go binary. Cross-compiles for the target CPU (no CGO needed).
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /src/ui/dist ./ui/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/we-up . \
 && mkdir -p /out/data

# 3. Runtime: no shell, no package manager, runs as uid 65532.
FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/we-up /we-up
# /data is owned by the runtime user, so a new named volume is writable.
COPY --from=build --chown=65532:65532 /out/data /data
ENV WEUP_DATA_DIR=/data \
    WEUP_PORT=3001
EXPOSE 3001
VOLUME /data
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/we-up", "healthcheck"]
ENTRYPOINT ["/we-up"]
