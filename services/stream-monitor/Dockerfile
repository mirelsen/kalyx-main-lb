FROM golang:1.24-alpine AS builder
WORKDIR /app

COPY go.mod ./
COPY go.sum ./
COPY bin ./bin
COPY cmd ./cmd
COPY internal ./internal
RUN go build -o /bin/kalyx-stream-monitor ./cmd/stream-monitor

FROM alpine:3.20
RUN adduser -D -u 10001 appuser
COPY --from=builder /app/bin /opt/kalyx/bin
RUN chmod -R a+rx /opt/kalyx/bin
ENV PATH="/opt/kalyx/bin:${PATH}"
USER appuser
COPY --from=builder /bin/kalyx-stream-monitor /usr/local/bin/kalyx-stream-monitor
ENTRYPOINT ["/usr/local/bin/kalyx-stream-monitor"]
