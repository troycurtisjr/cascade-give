# Multi-stage Dockerfile for the cascade-give microservice.
#
# Build:
#   docker build -t cascade-give .
#
# Stage 1: builder — compiles Solidity artifacts via solc-static and builds the Go binary.
# Stage 2: runner  — minimal image containing only the binary and CA certificates.

# --- Stage 1: builder ---
FROM golang:1.27.4-bookworm AS builder

WORKDIR /workspace

# Install solc-static 0.8.38 for generating embedded Solidity contract artifacts.
ARG SOLC_VERSION=0.8.38
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates wget xz-utils \
    && wget -q https://github.com/ethereum/solidity/releases/download/v${SOLC_VERSION}/solc-static-linux \
        -O /usr/local/bin/solc-static \
    && chmod +x /usr/local/bin/solc-static \
    && apt-get remove -y wget \
    && apt-get autoremove -y \
    && rm -rf /var/lib/apt/lists/*

# Pin solc-static to the project version.
RUN solc-static --version | head -1

# Cache Go module downloads.
COPY backend/go.mod backend/go.sum ./
RUN go mod download

# Copy source (backend module + Solidity contracts).
COPY backend/ ./backend/
COPY contracts/ ./contracts/

# Generate embedded Solidity artifacts (runs solc-static via //go:generate).
WORKDIR /workspace/backend
RUN go generate ./...

# Build the cascade-give binary (statically linked so it runs on Alpine/musl).
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/cascade-give ./cmd/cascade-give

# --- Stage 2: runner ---
FROM alpine:3.20 AS runner

WORKDIR /app
RUN apk add --no-cache ca-certificates

COPY --from=builder /workspace/backend/bin/cascade-give /usr/local/bin/cascade-give

EXPOSE 8080
ENTRYPOINT ["cascade-give"]
