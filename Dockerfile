# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG REVISION=unknown
ARG BRANCH=unknown
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w \
      -X github.com/prometheus/common/version.Version=${VERSION} \
      -X github.com/prometheus/common/version.Revision=${REVISION} \
      -X github.com/prometheus/common/version.Branch=${BRANCH}" \
    -o /out/rtlplayground-exporter .

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="rtlplayground-exporter" \
      org.opencontainers.image.description="Prometheus exporter for RTLPlayground switch firmware" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/rtlplayground-exporter /usr/local/bin/rtlplayground-exporter
USER nonroot:nonroot
EXPOSE 9877
ENTRYPOINT ["/usr/local/bin/rtlplayground-exporter"]
