FROM nginx:1.27-alpine

RUN apk add --no-cache nginx-mod-http-geoip2
RUN set -e; \
    mkdir -p /etc/nginx/modules; \
    mod_path=""; \
    for p in /usr/lib/nginx/modules/ngx_http_geoip2_module.so /usr/lib/nginx/modules/ngx_stream_geoip2_module.so; do \
      if [ -f "$p" ]; then mod_path="$p"; break; fi; \
    done; \
    if [ -n "$mod_path" ]; then \
      printf 'load_module %s;\n' "$mod_path" > /etc/nginx/modules/50-geoip2.conf; \
    fi
