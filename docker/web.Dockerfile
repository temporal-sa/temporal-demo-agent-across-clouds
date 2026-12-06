FROM node:22.14-alpine AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26.10-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/web ./cmd/web
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/web ./cmd/web

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=backend /out/web /web
COPY --from=frontend /src/web/dist /srv/web
ENV PORT=8080
ENV STATIC_DIR=/srv/web
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/web"]
