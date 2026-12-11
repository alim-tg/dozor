FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/dozor ./cmd/dozor

FROM alpine:3.22
LABEL org.opencontainers.image.source="https://github.com/alim-tg/dozor" org.opencontainers.image.description="Self-hosted monitoring: multi-region checks, servers, SEO, real users, Telegram" org.opencontainers.image.licenses="MIT"
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H -u 10001 dozor && mkdir -p /data && chown dozor /data
COPY --from=build /out/dozor /usr/local/bin/dozor
USER 10001
EXPOSE 8080 8090
VOLUME /data
HEALTHCHECK --interval=30s --timeout=5s CMD wget -qO- http://127.0.0.1:8080/healthz || wget -qO- http://127.0.0.1:8090/healthz || exit 1
ENTRYPOINT ["dozor"]
CMD ["server", "-config", "/etc/dozor/dozor.yaml"]
