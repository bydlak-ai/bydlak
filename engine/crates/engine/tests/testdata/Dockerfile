# Build stage
FROM golang:1.22 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build \
    -trimpath \
    -o /out/server ./cmd/server

# Runtime stage
FROM gcr.io/distroless/static AS runtime
COPY --from=build /out/server /server
EXPOSE 8080
ENTRYPOINT ["/server"]
