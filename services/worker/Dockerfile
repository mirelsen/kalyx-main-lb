FROM golang:1.24-alpine AS builder
WORKDIR /app

COPY go.mod ./
COPY go.sum ./
COPY cmd ./cmd
COPY internal ./internal
RUN go build -o /bin/kalyx-worker ./cmd/worker

FROM alpine:3.20
RUN adduser -D -u 10001 appuser
USER appuser
COPY --from=builder /bin/kalyx-worker /usr/local/bin/kalyx-worker
ENTRYPOINT ["/usr/local/bin/kalyx-worker"]
