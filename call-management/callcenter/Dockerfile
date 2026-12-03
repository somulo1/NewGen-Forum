# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/callcenter ./cmd/callcenter

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/callcenter /callcenter
USER nonroot:nonroot
EXPOSE 8090 8091
ENTRYPOINT ["/callcenter"]
