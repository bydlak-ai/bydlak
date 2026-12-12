# Build the Go services, then copy the binary into a small runtime image.
FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/harbor ./cmd/harbor

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/harbor /harbor
COPY config/ /etc/harbor/
EXPOSE 8080
ENTRYPOINT ["/harbor", "--config", "/etc/harbor/app.toml"]
