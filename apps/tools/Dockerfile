FROM golang:1.26.5 AS builder

ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY pkg/ ./pkg/

RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -o /out/homelab-backup ./cmd/homelab-backup

# pg_dump must match the server's major version (Postgres 17); Debian bookworm
# only packages 15, while Alpine ships postgresql17-client.
FROM alpine:3.24
RUN apk add --no-cache ca-certificates postgresql17-client \
    && addgroup -S appgroup && adduser -S appuser -G appgroup
COPY --from=builder /out/homelab-backup /usr/local/bin/homelab-backup

USER appuser

ENTRYPOINT ["/usr/local/bin/homelab-backup"]
