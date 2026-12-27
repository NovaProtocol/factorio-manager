# Development

The manager is a Go service in `manager/src` and a React interface in `manager/ui` with
tailwind and webpack in `manager/`. The interface bundle is written to `manager/app/`.

## Repository layout

| Path | Contents |
| --- | --- |
| `manager/src` | Go manager, node master, profile package, converter and API tests |
| `manager/ui` | React application source |
| `manager/app` | Built bundle and `index.html` served by the manager |
| `manager/Dockerfile` | Image build for the interface, Go binary and Factorio fallback |
| `manager/compose.yaml` | Single-service deployment stack |
| `manager/docker-entrypoint.sh` | Environment validation and config writer |
| `documentation/` | MkDocs Material docs source and build config |
| `server-connector-mod/` | Separate connector mod repository, not part of this repo |
| `udp-net/` | Separate UDP transport repository, not part of this repo |
| `multi-manager-debug/` | Separate debug mod repository, not part of this repo |

The three mod directories are separate repositories. Changes to them belong in their own
repositories and releases.

## Build and test

Go tests:

```bash
cd manager/src
go test ./...
go build ./...
```

Interface build:

```bash
cd manager
npm ci
npm run build
```

The Go module target is Go 1.22. The image builds it with `golang:1.24-alpine` and the
interface with `node:22-alpine`.

## Documentation build

```bash
python3 -m pip install -r documentation/requirements.txt
cd documentation
mkdocs build --strict
```

The built site is written to `documentation/site/`. That directory is local build output and
is not tracked.

## Docs workflow

`.github/workflows/docs.yml` runs on push to `main`, the `public` event and manual dispatch.
Both jobs carry the job-level guard `github.event.repository.private == false`, so a private
repository spends no Actions minutes. A public repository builds the MkDocs site with
`mkdocs build --strict`, configures Pages with `enablement: true`, uploads the Pages artifact
and deploys through `actions/deploy-pages`.

The workflow uses only the `GITHUB_TOKEN` permissions `contents: read`, `pages: write` and
`id-token: write`. It carries no PAT or other secret. The Pages concurrency group keeps one
deploy at a time.

## Mod releases

Server Connector, UDP Net and Server Manager Debug Mod are pinned in
`manager/src/api/modset.go`. A version change there must match a published GitHub release.
The Server Connector also needs the matching mod portal release for player clients.
