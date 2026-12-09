# The SPA is platform-independent: build it once, natively.
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY brand/ /src/brand/
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# The real web UI replaces the committed placeholder before go:embed runs.
RUN rm -rf internal/web/dist
COPY --from=web /src/web/dist internal/web/dist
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
