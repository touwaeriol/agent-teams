# Image of the browser service: Chrome for the browser containers, and atctl for all three roles
# (browserd, browser-egress, browser-shim). Build from the repository root:
#   docker build -f deploy/browser/Dockerfile -t agent-teams-browser .
FROM golang:1.26-bookworm AS go
WORKDIR /src/server
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY protocol/gen/go/ /src/protocol/gen/go/
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN go build -ldflags="-s -w" -o /out/atctl ./cmd/atctl

FROM debian:bookworm-slim
# curl is for verify.sh.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates chromium curl fonts-noto-cjk fonts-noto-color-emoji tzdata \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 10001 --user-group --create-home chrome
COPY --from=go /out/atctl /atctl
USER chrome
ENTRYPOINT ["/atctl"]
CMD ["browser-shim"]
