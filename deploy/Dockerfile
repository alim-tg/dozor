FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H -u 10001 dozor && mkdir -p /data && chown dozor /data
COPY dozor /usr/local/bin/dozor
RUN chmod 755 /usr/local/bin/dozor
USER 10001
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["dozor", "server", "-config", "/etc/dozor/dozor.yaml"]
