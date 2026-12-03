# syntax=docker/dockerfile:1
# Hub API (migrates, runs the jobs and serves) and the calls signalling service, in one small image without a shell.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hub-api . && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hub-calls ./cmd/calls && \
    mkdir -p /out/data/blobs

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/hub-api /out/hub-calls /app/
COPY --from=build --chown=nonroot:nonroot /out/data /var/lib/hub
ENV HUB_BLOB_DIR=/var/lib/hub/blobs
USER nonroot:nonroot
EXPOSE 8080 8090
ENTRYPOINT ["/app/hub-api"]
