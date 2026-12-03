# syntax=docker/dockerfile:1

# One container, one process: the manager binary starts the node master package inside
# itself. The node master spawns every Factorio instance; the manager reaches it on loopback
# and the games' stdout/UDP is local to this process tree.

# Web UI bundle (webpack + tailwind), output lands in app/.
FROM node:22-alpine AS ui
WORKDIR /build
COPY package.json package-lock.json ./
RUN npm ci
COPY tailwind.config.js webpack.config.js ./
COPY app ./app
COPY ui ./ui
RUN npm run build

# Manager server binary.
FROM golang:1.24-alpine AS gobuild
WORKDIR /build/src
COPY src/go.mod src/go.sum ./
RUN go mod download
COPY src ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /build/factorio-server-manager .

FROM ubuntu:24.04

VOLUME /opt/fsm-data

EXPOSE 80/tcp 8080/tcp 34200-34299/udp

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl jq xz-utils tar zip \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /opt

COPY --from=gobuild /build/factorio-server-manager /opt/fsm/factorio-server-manager
COPY --from=ui /build/app /opt/fsm/app
COPY conf.json.example /opt/fsm/conf.json
COPY assets/converter-mod/server-connector-converter_0.1.2.zip /opt/fsm/assets/server-connector-converter_0.1.2.zip
# The connector build this manager pins, kept in the image as the fallback for a host that
# cannot reach its release. Without it a fleet on such a host comes up without the mod that
# routes players, which looks exactly like a broken manager.
COPY assets/server-connector-mod_0.41.3.zip /opt/fsm/assets/server-connector-mod_0.41.3.zip
COPY docker-entrypoint.sh /opt/docker-entrypoint.sh
COPY src/node/docker/fetch.sh /opt/fetch.sh

RUN chmod 0755 /opt/docker-entrypoint.sh /opt/fetch.sh \
    && mkdir -p /opt/node-state /fleet /data/profile

# The manager runs the conversion in its own Factorio, so a conversion starts with
# everything it needs already there.
ARG FACTORIO_VERSION=2.1.22
RUN mkdir -p /opt/fsm/factorio \
    && curl -fsSL "https://www.factorio.com/get-download/${FACTORIO_VERSION}/headless/linux64" \
       -o /tmp/factorio.tar.xz \
    && tar -xJf /tmp/factorio.tar.xz -C /opt/fsm/factorio --strip-components=1 \
    && rm /tmp/factorio.tar.xz \
    && /opt/fsm/factorio/bin/x64/factorio --version

ENTRYPOINT ["/opt/docker-entrypoint.sh"]
