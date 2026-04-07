FROM alpine:3.20

RUN set -eux; \
    apk add --no-cache nginx nginx-mod-http-geoip2; \
    mkdir -p /run/nginx /var/lib/nginx/tmp/client_body; \
    nginx -t

STOPSIGNAL SIGQUIT
CMD ["nginx", "-g", "daemon off;"]
