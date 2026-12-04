# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS adapter
ARG TARGETOS TARGETARCH WECOM_VERSION
WORKDIR /src
COPY go.mod main.go http.go bridge.go ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$WECOM_VERSION" -o /out/wecom-cli-mcp .

FROM --platform=$BUILDPLATFORM alpine:3.23 AS upstream
RUN apk add --no-cache ca-certificates curl jq openssl
ARG TARGETARCH WECOM_VERSION
COPY scripts/fetch-cli.sh /fetch-cli.sh
RUN sh /fetch-cli.sh "$TARGETARCH" "$WECOM_VERSION" /out && \
    mkdir -p /state /scratch && chmod 0700 /state /scratch && touch /state/.keep /scratch/.keep

FROM scratch
ARG WECOM_VERSION
LABEL org.opencontainers.image.source="https://github.com/tellok/wecom-cli-mcp" \
      org.opencontainers.image.version="$WECOM_VERSION" \
      org.opencontainers.image.licenses="MIT"
COPY --from=upstream /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=upstream /out/LICENSE /licenses/wecom-cli-LICENSE
COPY LICENSE /licenses/adapter-LICENSE
COPY --from=adapter /out/wecom-cli-mcp /usr/local/bin/wecom-cli-mcp
COPY --from=upstream /out/wecom-cli /usr/local/bin/wecom-cli
COPY --from=upstream --chown=65532:65532 /state /data
COPY --from=upstream --chown=65532:65532 /scratch /tmp
ENV HOME=/data WECOM_CLI_CONFIG_DIR=/data TMPDIR=/tmp SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt
EXPOSE 8080
USER 65532:65532
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/wecom-cli-mcp"]
