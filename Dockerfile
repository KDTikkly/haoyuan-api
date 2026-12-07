# ── Stage 1: Build ────────────────────────────────────────────────────────────
FROM golang:1.26-alpine AS builder

WORKDIR /app

# Cache dependencies
COPY go.mod go.sum ./
RUN go mod download

# Build static pure-Go binary (CGO_ENABLED=0 with modernc.org/sqlite)
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app/server ./cmd/server

# ── Stage 2: Run ──────────────────────────────────────────────────────────────
FROM alpine:3.20

WORKDIR /app

# CA certificates for outbound HTTPS calls (Gemini, Steam, etc.)
RUN apk --no-cache add ca-certificates tzdata

# Copy compiled server binary
COPY --from=builder /app/server /app/server

# Fly.io injects PORT automatically; default to 8080
ENV PORT=8080
ENV GIN_MODE=release
EXPOSE 8080

ENTRYPOINT ["/app/server"]
