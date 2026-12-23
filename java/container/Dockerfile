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
# A request can hold several copies of its file, so two at once of at most 64 MiB fit in
# this soft limit. Raise all three together. Set the container's own limit a little above it.
ENV GOMEMLIMIT=1GiB
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/mediaclean-serve", "-addr", ":8080", "-max-concurrent", "2", "-max-bytes", "67108864"]
