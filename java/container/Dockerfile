# Container image for mediaclean-serve, the service behind the Java package.
# Build from the repository root:
#   docker build -f java/container/Dockerfile -t mediaclean-serve .
# Pin the base images by digest before a release.

FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mediaclean-serve ./cmd/mediaclean-serve

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mediaclean-serve /usr/local/bin/mediaclean-serve
COPY LICENSE /licenses/LICENSE
COPY --from=build /go/pkg/mod/golang.org/x/image@v0.42.0/LICENSE /licenses/golang-x-image-LICENSE
# Soft memory limit for the Go runtime. Set the container memory limit a little above it.
ENV GOMEMLIMIT=1GiB
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/mediaclean-serve", "-addr", ":8080", "-max-concurrent", "4"]
