# syntax=docker/dockerfile:1
# The Laravel Go build of the API (spec 041, ADR-057). A release carries it only when
# release.json says "api_build": "go", refused until the switch record is complete
# (tooling/release/api_build.py, deploy/release/compose.api-go.yml).
# Build context: the repository root, so the pre-build step can read the public
# contract and the PHP migrations.

# The pre-build step: what the application embeds about the rest of the repository.
FROM node:22-alpine AS prebuild
WORKDIR /src
COPY tooling/api-go/prebuild.mjs tooling/api-go/operation-hash.mjs tooling/api-go/
# The contract refers to schemas in other contract folders, and they are part of an
# operation's hash.
COPY contracts contracts
COPY apps/api/database/migrations apps/api/database/migrations
COPY apps/api/resources/help apps/api/resources/help
COPY apps/api/composer.lock apps/api/composer.lock
RUN node tooling/api-go/prebuild.mjs

FROM golang:1.27.5-bookworm AS build
# Its own module, outside the repository's go.work (research R2).
ENV GOWORK=off CGO_ENABLED=0
WORKDIR /src/apps/api-go
COPY apps/api-go/go.mod apps/api-go/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download && go mod verify
COPY apps/api-go/ ./
COPY --from=prebuild /src/apps/api-go/internal/buildinfo/buildinfo.json internal/buildinfo/buildinfo.json
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -o /out/api .

FROM debian:bookworm-slim
# curl is for the stack's health check, which is the PHP image's, unchanged. file and
# poppler-utils (pdfinfo) read the assistant's sources as the PHP image does.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl tzdata file poppler-utils \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --uid 65532 --home-dir /app --shell /usr/sbin/nologin app

WORKDIR /app
COPY --from=build /out/api /app/api
# The firmware starters and kits read the SDK, the starter templates and the contracts
# at run time, as the PHP image does (IOT_FIRMWARE_PATH, IOT_CONTRACTS_PATH).
COPY contracts /var/contracts
COPY firmware/sdk /var/firmware/sdk
COPY firmware/starters /var/firmware/starters
RUN mkdir -p storage/app storage/logs && chown -R app:app /app
USER app

ENV APP_BASE_PATH=/app \
    SERVER_HOST=0.0.0.0 \
    SERVER_PORT=8000

EXPOSE 8000

# As the PHP image does: bring the application's own tables up to date, then serve.
# These are the housekeeping tables in the schema `api_go` only; the PHP migrations
# (the api-migrate service) own everything else.
CMD ["sh", "-c", "/app/api migrate --force && exec /app/api serve"]
