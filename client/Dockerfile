# Build stage
FROM golang:1.21-alpine AS builder

WORKDIR /build

# Install build dependencies
RUN apk add --no-cache git

# Copy go module files
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download && go mod verify

# Copy source code
COPY client/client.go ./

# Build the application
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -a -installsuffix cgo \
    -ldflags="-w -s" \
    -o client \
    client.go

# Runtime stage
FROM alpine:latest

# Install runtime dependencies
RUN apk --no-cache add \
    ca-certificates \
    wget \
    && rm -rf /var/cache/apk/*

WORKDIR /app

# Copy binary from builder
COPY --from=builder /build/client .

# Create directories for files
RUN mkdir -p /home/files

# Create health check endpoint script
RUN echo '#!/bin/sh' > /usr/local/bin/healthcheck.sh && \
    echo 'wget --spider --quiet http://localhost:${METRICS_PORT:-9090}/health || exit 1' >> /usr/local/bin/healthcheck.sh && \
    chmod +x /usr/local/bin/healthcheck.sh

# Health check
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD /usr/local/bin/healthcheck.sh

# Expose metrics port
EXPOSE 9090

# Run as non-root user (security best practice)
RUN adduser -D -u 1000 appuser && \
    chown -R appuser:appuser /app /home/files
USER appuser

# Use ENTRYPOINT for the binary, CMD for default args
ENTRYPOINT ["./client"]
CMD ["-nats", "nats://localhost:4222", "-tenant", "tenant-1", "-id", "client-1"]