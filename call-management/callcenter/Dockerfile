# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/callcenter ./cmd/callcenter && mkdir -p /out/recordings

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/callcenter /callcenter
COPY --from=build --chown=nonroot:nonroot /out/recordings /var/lib/callcenter/recordings
ENV CC_RECORDINGS_DIR=/var/lib/callcenter/recordings
USER nonroot:nonroot
EXPOSE 8090 8091
ENTRYPOINT ["/callcenter"]
