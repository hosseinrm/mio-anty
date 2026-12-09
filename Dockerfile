# syntax=docker/dockerfile:1

FROM --platform=linux/amd64 golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 AS build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN test "$TARGETOS/$TARGETARCH" = "linux/amd64"
WORKDIR /src
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -buildvcs=false -o /out/tgm ./cmd/tgm && chmod 0555 /out/tgm

FROM --platform=linux/amd64 gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
WORKDIR /app
COPY --from=build --chown=65532:65532 /out/tgm /app/tgm
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app/tgm"]
CMD ["serve"]

