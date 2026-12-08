# Builds the Observe server from a source checkout, so `docker build -t observe .`
# keeps working. Released multi-architecture images are built by GoReleaser from
# Dockerfile.goreleaser, which copies the already cross-compiled binaries instead.

FROM golang:1.26.12-alpine AS builder
WORKDIR /src
COPY server/go.mod server/go.sum ./server/
RUN cd server && GOWORK=off go mod download
COPY server ./server
RUN cd server && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/observe-server ./cmd/observe-server
# A private (0700) data directory owned by the nonroot uid, so a fresh named volume
# mounted at /var/lib/observe inherits writable ownership and restrictive permissions.
RUN install -d -m 0700 -o 65532 -g 65532 /out/data

FROM gcr.io/distroless/static:nonroot

LABEL org.opencontainers.image.title="observe" \
      org.opencontainers.image.description="Minimal Sentry-compatible observability server" \
      org.opencontainers.image.source="https://github.com/cafecito-games/observe" \
      org.opencontainers.image.licenses="MIT"

COPY --from=builder /out/observe-server /usr/local/bin/observe-server
COPY --from=builder --chown=65532:65532 /out/data /var/lib/observe

USER nonroot:nonroot
WORKDIR /var/lib/observe
VOLUME ["/var/lib/observe"]
EXPOSE 8080 8081

ENTRYPOINT ["/usr/local/bin/observe-server"]
CMD ["serve", "--config", "/etc/observe/observe.yaml"]
