# Build the Linux binaries and stage the CA bundle with scripts/build.sh first.
FROM scratch
ARG TARGETARCH
COPY --chmod=0555 bin/mcp-tunnel-linux-${TARGETARCH} /mcp-tunnel
COPY --chmod=0444 bin/ca-certificates.crt /ca-certificates.crt
COPY --chmod=0750 --chown=65532:65532 deploy/data/ /data/
COPY --chmod=0444 deploy/relay.yaml /relay.yaml
ENV SSL_CERT_FILE=/ca-certificates.crt
USER 65532:65532
EXPOSE 3000
ENTRYPOINT ["/mcp-tunnel"]
CMD ["relay","-config","/relay.yaml"]
