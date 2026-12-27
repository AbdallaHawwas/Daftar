FROM golang:1.25-alpine AS builder

ENV GO111MODULE=on \
    CGO_ENABLED=0

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build --ldflags "-s -w" -o /out/daftar ./cmd/server

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata
WORKDIR /www
COPY --from=builder /out/daftar /www/daftar

EXPOSE 8080
ENTRYPOINT ["/www/daftar"]
