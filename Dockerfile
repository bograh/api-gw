# Multi-stage build for the API gateway.
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/gateway ./cmd/gateway

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=build /out/gateway /gateway
COPY configs/gateway.example.yaml /configs/gateway.yaml
USER nonroot:nonroot
EXPOSE 8080 9090
ENTRYPOINT ["/gateway"]
CMD ["-config", "/configs/gateway.yaml"]
