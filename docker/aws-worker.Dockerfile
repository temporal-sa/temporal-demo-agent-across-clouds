FROM golang:1.26.10-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/

FROM builder AS test
RUN apk add --no-cache gcc musl-dev
CMD ["go", "test", "-race", "-v", "./..."]

FROM builder AS compile
# Do not pin GOARCH here: AgentCore builds natively on linux/arm64 hosts and
# rejects mismatched architectures.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/aws-worker ./cmd/aws-worker

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=compile /out/aws-worker /aws-worker
ENV PORT=8080
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/aws-worker"]
