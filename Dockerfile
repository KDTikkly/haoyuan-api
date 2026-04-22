# ── Stage 1: Build ────────────────────────────────────────────────────────────
FROM golang:1.22-alpine AS builder

WORKDIR /app

# Cache dependencies
COPY go.mod go.sum ./
RUN go mod download

# Build binary
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o portfolio-server .

# ── Stage 2: Run ──────────────────────────────────────────────────────────────
FROM alpine:3.20

WORKDIR /app

# CA certificates for any outbound HTTPS calls
RUN apk --no-cache add ca-certificates tzdata

# Copy binary + data directory
COPY --from=builder /app/portfolio-server .
COPY --from=builder /app/data ./data

# Fly.io injects PORT automatically; default to 8080
ENV PORT=8080
EXPOSE 8080

ENTRYPOINT ["./portfolio-server"]
