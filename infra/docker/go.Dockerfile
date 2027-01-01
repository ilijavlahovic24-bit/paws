# One file for all Go services, selected with --build-arg SERVICE=name
ARG GO_VERSION=1.27

FROM golang:${GO_VERSION}-alpine AS build
ARG SERVICE
WORKDIR /src
# go.work requires every module it lists to be present
COPY go.work go.work.sum ./
COPY libs ./libs
COPY services/aggregator ./services/aggregator
COPY services/control-plane ./services/control-plane
COPY services/ingestion ./services/ingestion
COPY tools/loadgen ./tools/loadgen
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app ./services/${SERVICE}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
ENTRYPOINT ["/app"]