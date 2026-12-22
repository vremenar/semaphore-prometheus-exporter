# --- Build stage ---
FROM golang:1.27-alpine AS builder

# Version is injected by Docker Buildx from the workflow (git tag or manual value)
ARG APP_VERSION=dev

WORKDIR /build

# Copy everything at once so go mod tidy can see all imports
COPY go.mod *.go ./
COPY static/ ./static/

# Fetch dependencies based on actual imports, then verify
RUN go mod tidy && go mod download && go mod verify

# Build — override the Version constant via ldflags
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -v -trimpath \
    -ldflags="-s -w -X main.Version=${APP_VERSION}" \
    -o semaphore-prometheus-exporter .

# --- Runtime stage ---
FROM alpine:3.25

LABEL org.opencontainers.image.title="semaphore-prometheus-exporter" \
      org.opencontainers.image.description="Prometheus exporter for Semaphore UI" \
      org.opencontainers.image.source="https://github.com/vremenar/semaphore-prometheus-exporter"

RUN apk add --no-cache wget && \
    addgroup -g 10001 -S exporter && \
    adduser -u 10001 -S -G exporter -H exporter && \
    mkdir -p /opt/semaphore-prometheus-exporter/data && \
    chown -R exporter:exporter /opt/semaphore-prometheus-exporter

COPY --from=builder /build/semaphore-prometheus-exporter /semaphore-prometheus-exporter

USER exporter

VOLUME ["/opt/semaphore-prometheus-exporter/data"]

EXPOSE 9090

ENTRYPOINT ["/semaphore-prometheus-exporter"]