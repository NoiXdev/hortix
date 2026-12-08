FROM golang:1.27-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/noixdev/hortix/internal/buildinfo.Version=${VERSION}" \
    -o /out/hortix ./cmd/hortix

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /out/hortix /usr/local/bin/hortix
VOLUME /var/lib/hortix
# 8080: web UI and API; 8443: gRPC gateway agents connect to.
EXPOSE 8080 8443
ENTRYPOINT ["/usr/local/bin/hortix"]
