# syntax=docker/dockerfile:1
# Edge agent (default target) and inverter simulator. Build context: ./backend
#
# For a 64-bit Raspberry Pi:
#   docker build --platform linux/arm64 -f deploy/edge.Dockerfile -t watt-edge backend
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/edge ./cmd/simulator

# Neither program calls HTTPS services or needs a shell.
FROM scratch AS base
WORKDIR /app
COPY --from=build /src/configs ./configs
USER 10001

FROM base AS simulator
COPY --from=build /out/simulator /simulator
EXPOSE 5020
ENTRYPOINT ["/simulator"]

FROM base AS edge
COPY --from=build /out/edge /edge
ENTRYPOINT ["/edge"]
