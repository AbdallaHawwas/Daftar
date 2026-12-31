FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY app ./app
COPY bootstrap ./bootstrap
COPY cmd ./cmd
COPY config ./config
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/daftar ./cmd/server

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=build /out/daftar /usr/local/bin/daftar
USER 65534:65534
EXPOSE 8080
ENTRYPOINT ["/bin/sh", "-ec", "if [ -z \"${APP_KEY:-}\" ]; then APP_KEY=$(head -c 24 /dev/urandom | base64); export APP_KEY; fi; exec /usr/local/bin/daftar"]
