FROM golang:1.24-alpine AS builder
WORKDIR /app

COPY go.mod ./
COPY go.sum ./
COPY cmd ./cmd
COPY internal ./internal
RUN go build -o /bin/kalyx-main-agent ./cmd/main-agent

FROM alpine:3.20
RUN adduser -D -u 10001 appuser
USER appuser
COPY --from=builder /bin/kalyx-main-agent /usr/local/bin/kalyx-main-agent
ENTRYPOINT ["/usr/local/bin/kalyx-main-agent"]
