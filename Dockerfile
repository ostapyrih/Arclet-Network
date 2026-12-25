FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /ui
COPY web/package*.json ./
RUN --mount=type=secret,id=ca if [ -f /run/secrets/ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/ca; fi; npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build && cp favicon.svg dist/ && cp -r java dist/
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
WORKDIR /src
COPY go.* ./
RUN --mount=type=secret,id=ca if [ -f /run/secrets/ca ]; then export SSL_CERT_FILE=/run/secrets/ca; fi; go mod download
COPY server ./server
ARG TARGETOS TARGETARCH REVISION=
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -ldflags "-X main.revision=$REVISION" -o /arclet ./server
# The scratch image has no /tmp; Cloud Files stages verified bytes there. A match
# server keeps its key in /data.
RUN mkdir -p /rootfs/tmp /rootfs/data && chmod 1777 /rootfs/tmp
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=web --chown=65532:65532 /ui/dist /web
COPY --from=build /arclet /arclet
COPY --from=build --chown=65532:65532 /rootfs/ /
COPY --chown=65532:65532 migrations /migrations
USER 65532:65532
ENTRYPOINT ["/arclet"]
