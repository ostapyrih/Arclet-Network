FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.* ./
RUN --mount=type=secret,id=ca if [ -f /run/secrets/ca ]; then export SSL_CERT_FILE=/run/secrets/ca; fi; go mod download
COPY server ./server
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -o /arclet ./server
FROM scratch
COPY --from=build /arclet /arclet
COPY --chown=65532:65532 migrations /migrations
USER 65532:65532
ENTRYPOINT ["/arclet"]
