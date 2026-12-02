# The build stage runs on the build machine and cross-compiles, so a
# multi-platform build doesn't run the Go compiler under emulation. golang:1
# is the newest Go, as release.yml builds the binaries with.
FROM --platform=$BUILDPLATFORM golang:1 AS build
ARG TARGETOS TARGETARCH
# Without VERSION, go build reads the version from .git, which is why the
# build context keeps it: a tagged commit gives the tag, any other commit a
# pseudo-version such as v0.1.1-0.20261201182945-7cbab4d5a404.
ARG VERSION
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /lldap-self-service ./cmd/lldap-self-service

# distroless has no shell, so a custom command in this image must be a
# static binary; one written as a shell script needs an image of your own
# built on this one, or the binary run outside a container.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /lldap-self-service /lldap-self-service
EXPOSE 8080
# The image has no shell or curl, so the binary checks itself. It reads
# listen from the same config path as CMD, which must therefore listen on
# an address the container can reach, such as 0.0.0.0:8080.
HEALTHCHECK --interval=30s --timeout=10s --start-period=10s CMD ["/lldap-self-service", "health", "-config", "/config/config.yaml"]
ENTRYPOINT ["/lldap-self-service"]
CMD ["serve", "-config", "/config/config.yaml"]
