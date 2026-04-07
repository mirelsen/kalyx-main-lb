FROM nginx:1.27-alpine

RUN set -eux; \
    apk add --no-cache nginx-mod-http-geoip2 || apk add --no-cache nginx-module-geoip2; \
    mod_path="$(find /usr/lib/nginx/modules -maxdepth 1 -type f -name '*geoip2*.so' | head -n1)"; \
    test -n "$mod_path"; \
    sed -i "1iload_module ${mod_path};" /etc/nginx/nginx.conf; \
    nginx -t
