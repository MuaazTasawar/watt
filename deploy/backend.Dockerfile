# syntax=docker/dockerfile:1
# Watt API server. Build context: ./backend
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

FROM alpine:3.22
# HTTPS to the weather service needs root certificates.
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 watt
COPY --from=build /out/api /usr/local/bin/api
USER watt
EXPOSE 8080
# /readyz also checks the database and the MQTT broker.
HEALTHCHECK --interval=10s --timeout=3s --start-period=90s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/readyz || exit 1
ENTRYPOINT ["api"]
