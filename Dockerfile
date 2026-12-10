# h3-go v4 is pure Go, so the binary is static and the final image has no OS.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /server ./cmd/server

FROM gcr.io/distroless/static-debian12
COPY --from=build /server /server
COPY data/naps.json /data/naps.json
USER nonroot
ENTRYPOINT ["/server", "-data", "/data/naps.json"]
