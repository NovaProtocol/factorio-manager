# syntax=docker/dockerfile:1

# Web UI bundle (webpack + tailwind), output lands in app/.
FROM node:20-alpine AS ui
WORKDIR /build
COPY package.json package-lock.json ./
RUN npm ci
COPY tailwind.config.js webpack.config.js ./
COPY app ./app
COPY ui ./ui
RUN npm run build

# Server binary, cross-compiled for the deployment target.
FROM golang:1.24-alpine AS gobuild
WORKDIR /build/src
COPY src/go.mod src/go.sum ./
RUN go mod download
COPY src ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /build/factorio-server-manager .

# Runtime.
#
# No Factorio here, and no glibc for one: this manager runs no game. Every server it
# manages is a node in its own container, and the manager reaches them over HTTP.
FROM ubuntu:24.04

VOLUME /opt/fsm-data

EXPOSE 80/tcp

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl jq xz-utils zip \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /opt

COPY --from=gobuild /build/factorio-server-manager /opt/fsm/factorio-server-manager
COPY --from=ui /build/app /opt/fsm/app
COPY conf.json.example /opt/fsm/conf.json
# The private converter mod. Its source lives in this repository; the image packs it, so a
# plain install/deploy has the asset without anybody building a zip by hand. The committed
# zip is copied too: a stale Docker layer or a build-context change must not leave a running
# manager without its conversion engine.
COPY assets/converter-mod/server-connector-converter_0.1.2.zip /opt/fsm/assets/server-connector-converter_0.1.2.zip
COPY converter-mod /tmp/converter-mod
RUN mkdir -p /opt/fsm/assets \
    && cd /tmp/converter-mod \
    && rm -f *.zip \
    && zip -qr /opt/fsm/assets/server-connector-converter_0.1.2.zip . \
    && rm -rf /tmp/converter-mod \
    && test -f /opt/fsm/assets/server-connector-converter_0.1.2.zip
COPY docker-entrypoint.sh /opt/docker-entrypoint.sh
RUN chmod 0755 /opt/docker-entrypoint.sh

# The manager runs the conversion in its own Factorio, so the nodes are never started for
# one. Fetched at build time so a conversion starts with everything it needs already there.
ARG FACTORIO_VERSION=2.1.22
RUN mkdir -p /opt/fsm/factorio \
    && curl -fsSL "https://www.factorio.com/get-download/${FACTORIO_VERSION}/headless/linux64" \
       -o /tmp/factorio.tar.xz \
    && tar -xJf /tmp/factorio.tar.xz -C /opt/fsm/factorio --strip-components=1 \
    && rm /tmp/factorio.tar.xz \
    && /opt/fsm/factorio/bin/x64/factorio --version

ENTRYPOINT ["/opt/docker-entrypoint.sh"]
