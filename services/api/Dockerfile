FROM golang:1.24-alpine AS builder
WORKDIR /app

COPY go.mod ./
COPY go.sum ./
COPY cmd ./cmd
COPY internal ./internal
RUN go build -o /bin/kalyx-api ./cmd/api

FROM alpine:3.20
RUN adduser -D -u 10001 appuser
RUN apk add --no-cache bash openssh-client sshpass git docker-cli docker-cli-compose \
    fontconfig ttf-dejavu freetype fribidi ffmpeg
WORKDIR /app
COPY . /app
COPY --from=builder /bin/kalyx-api /usr/local/bin/kalyx-api
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/kalyx-api"]
