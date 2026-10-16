# syntax=docker/dockerfile:1

# One binary: the API for one Factorio server.
#
# The manager is not built here. It is its own repository and its own image --
# six nodes run this one, the manager runs once for the whole stack.
FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 go build -o /out/node .

FROM ubuntu:24.04

# tar and xz to unpack a fetched Factorio build (Go's stdlib has no xz reader),
# curl for the one-shot cache warmer.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl tar xz-utils \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/node /opt/node
COPY docker/fetch.sh /opt/fetch.sh
RUN chmod 0755 /opt/node /opt/fetch.sh \
    && mkdir -p /opt/node-state

WORKDIR /opt

# 34197 is the game's default, 27015 its RCON default; both are overridden per
# node. 8080 is the node's own API, which the manager reaches by container name.
EXPOSE 34197/udp 27015/tcp 8080/tcp

ENTRYPOINT ["/opt/node"]
