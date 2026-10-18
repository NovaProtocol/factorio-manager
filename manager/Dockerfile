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
    && apt-get install -y --no-install-recommends ca-certificates curl jq \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /opt

COPY --from=gobuild /build/factorio-server-manager /opt/fsm/factorio-server-manager
COPY --from=ui /build/app /opt/fsm/app
COPY conf.json.example /opt/fsm/conf.json
# The private converter mod. It is not published anywhere -- the manager is the only thing
# that installs it, for the length of a conversion.
COPY assets/converter-mod/server-connector-converter_0.1.0.zip /opt/fsm/assets/server-connector-converter_0.1.0.zip
COPY docker-entrypoint.sh /opt/docker-entrypoint.sh
RUN chmod 0755 /opt/docker-entrypoint.sh

ENTRYPOINT ["/opt/docker-entrypoint.sh"]
