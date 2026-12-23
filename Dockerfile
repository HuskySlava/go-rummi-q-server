# syntax=docker/dockerfile:1

# The build runs on the host's platform and cross-compiles for the target. The Go
# version is the one in go.mod.
FROM --platform=$BUILDPLATFORM golang:1.25.14-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
# BuildKit sets these two. A default here would override its values.
ARG TARGETOS
ARG TARGETARCH
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/rummi-q ./cmd

# Nothing but the binary: it makes no TLS connections and uses no time zones.
FROM scratch
COPY --from=build /out/rummi-q /rummi-q
# A number, because there is no /etc/passwd to look a name up in.
USER 65532:65532
EXPOSE 3000
# The image has no shell, so the binary checks itself.
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=3 CMD ["/rummi-q", "-healthcheck"]
ENTRYPOINT ["/rummi-q"]
