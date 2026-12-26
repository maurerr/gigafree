# syntax=docker/dockerfile:1

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /gigafree ./cmd/gigafree

FROM alpine:3.21
# ca-certificates: TLS verification for gateway connections.
# su-exec: drop from root to the gigafree user after fixing volume ownership
# (Fly volumes mount root-owned, so a plain USER would fail to write state).
RUN apk add --no-cache ca-certificates su-exec \
 && adduser -D -H gigafree \
 && mkdir -p /data \
 && chown gigafree:gigafree /data
COPY --from=build /gigafree /usr/local/bin/gigafree
WORKDIR /data
ENV GIGAFREE_ADDR=:8080 \
    GIGAFREE_DEFAULT_MODEL=deepseek-v4.1-flash \
    GIGAFREE_GATEWAY_STATE=/data/gateway
EXPOSE 8080
ENTRYPOINT ["/bin/sh", "-c", "mkdir -p /data/gateway && chown -R gigafree:gigafree /data && exec su-exec gigafree /usr/local/bin/gigafree"]
