# The binary is built first (make build-linux, or CI), so this image needs no compiler.
FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f
# The base is pinned; its packages still get the newest fixes at every release.
RUN apk upgrade --no-cache && apk add --no-cache nftables dnsmasq iproute2-tc wireguard-tools-wg
ARG TARGETARCH
COPY bin/linux-${TARGETARCH}/spudrouter /usr/local/bin/spudrouter
VOLUME /data
HEALTHCHECK --interval=15s --timeout=4s --start-period=20s --start-interval=2s CMD ["spudrouter", "health"]
ENTRYPOINT ["spudrouter"]
