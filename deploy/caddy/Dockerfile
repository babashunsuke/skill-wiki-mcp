# Multi-stage Dockerfile for skill-wiki-mcp
FROM golang:1.26-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/skill-wiki-mcp ./cmd/skill-wiki-mcp

FROM alpine:3.21
RUN apk add --no-cache git ca-certificates tzdata \
    && adduser -D -u 10001 skillwiki \
    && mkdir -p /data /etc/skill-wiki-mcp \
    && chown -R skillwiki:skillwiki /data /etc/skill-wiki-mcp

COPY --from=builder /out/skill-wiki-mcp /usr/local/bin/skill-wiki-mcp
COPY deploy/config.example.yaml /etc/skill-wiki-mcp/config.yaml

USER skillwiki
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/skill-wiki-mcp"]
CMD ["-config", "/etc/skill-wiki-mcp/config.yaml", "-listen", "0.0.0.0:8080", "-data-dir", "/data"]
