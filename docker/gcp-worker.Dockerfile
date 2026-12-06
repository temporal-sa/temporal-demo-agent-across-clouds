FROM golang:1.26.10-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/gcp-worker ./cmd/gcp-worker
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gcp-worker ./cmd/gcp-worker

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=builder /out/gcp-worker /gcp-worker
USER nonroot:nonroot
ENTRYPOINT ["/gcp-worker"]
