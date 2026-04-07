FROM alpine:3.20

RUN set -eux; \
    apk add --no-cache nginx nginx-mod-http-geoip2; \
    mod_path="$(find /usr/lib/nginx/modules -maxdepth 1 -type f -name '*geoip2*.so' | head -n1)"; \
    test -n "$mod_path"; \
    mkdir -p /etc/nginx/modules /run/nginx /var/lib/nginx/tmp/client_body; \
    existing_refs="$(grep -Rhs 'geoip2' /etc/nginx/modules /etc/nginx/nginx.conf 2>/dev/null || true)"; \
    if ! printf '%s\n' "$existing_refs" | grep -q "$mod_path"; then \
      printf 'load_module %s;\n' "$mod_path" > /etc/nginx/modules/50-geoip2.conf; \
    fi; \
    nginx -t

STOPSIGNAL SIGQUIT
CMD ["nginx", "-g", "daemon off;"]
