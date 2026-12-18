# The builder runs on the build machine and cross-compiles for the target: no
# emulation, even for arm64.
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/sismo ./cmd/sismo
# The data directory, owned by the user the image runs as: a named volume
# mounted there takes its ownership.
RUN mkdir -p /out/data

# A static wget for the healthcheck: distroless has no shell nor client.
FROM busybox:1.37-musl AS busybox

# Static binary on distroless: CA roots and tzdata, no shell, non-root. No RUN
# here, so every architecture builds without emulation.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/sismo /sismo
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=busybox /bin/busybox /busybox
USER 65532:65532
ENV SISMO_DB=/data/sismo.db SISMO_TRANSPORT=http
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/busybox", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/healthz"]
ENTRYPOINT ["/sismo"]
CMD ["-addr", ":8080"]
