# The interface is built with Node; only the Go binary reaches the runtime.

FROM node:26-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS assets
WORKDIR /app
COPY package*.json ./
# Vite, Tailwind and TypeScript are dev dependencies, so the full install. Without
# scripts: the native packages the build uses (rolldown, Tailwind's oxide) arrive as
# prebuilt optional dependencies, and nothing else here needs an install script to
# build the interface.
RUN npm ci --ignore-scripts
# PostCSS (Tailwind) runs inside `vite build` from postcss.config.mjs: a build without
# it still "succeeds" and ships an unstyled page, so it is copied explicitly.
COPY vite.config.mts tsconfig.json postcss.config.mjs ./
COPY public ./public
COPY src ./src
# The build rewrites it from src/i18n/messages.ts; the copy here is only the baseline.
COPY internal/web/messages.json ./internal/web/messages.json
RUN npx vite build

FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
# The interface comes from the stage above and NEVER from the host: internal/web/dist
# is in .dockerignore, so a local `vite build` cannot decide what gets embedded. The
# strings the Go pages use come from the same build as the scripts that replace them.
COPY --from=assets /app/internal/web/dist ./internal/web/dist
COPY --from=assets /app/internal/web/messages.json ./internal/web/messages.json
# Static and reproducible: no cgo (modernc.org/sqlite is pure Go), no build paths in
# the binary. `timetzdata` embeds the zone database, so a TZ other than the default
# below still means what it says without a tzdata package in the image.
RUN CGO_ENABLED=0 go build -trimpath -tags timetzdata -ldflags="-s -w" -o /out/tabup ./cmd/tabup

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS runtime
# NODE_ENV=production is what makes the session cookie Secure, as in the Node image.
# TZ is explicit because the day an expense is filed under follows the process time
# zone; the Node image ran in UTC without saying so.
ENV NODE_ENV=production TZ=UTC HOSTNAME=0.0.0.0 PORT=3457 TABUP_DB=/data/tabup.db TABUP_DATA_DIR=/data
# The Alpine layer's security fixes on every build (measured by the weekly Trivy), and
# CA certificates for the identity provider and the exchange-rate API.
#
# uid/gid 10001, THE SAME as the Node image: the database and the receipts in /data
# are theirs, and another owner would leave them unreadable after the switch.
RUN apk -U upgrade --no-cache \
 && apk add --no-cache ca-certificates \
 && addgroup -S -g 10001 tabup && adduser -S -D -H -u 10001 -G tabup -h /nonexistent tabup \
 && mkdir /data && chmod 0700 /data && chown tabup:tabup /data
# The binary and nothing else: the interface is embedded with go:embed, so there is no
# node, npm or node_modules here.
COPY --from=build /out/tabup /usr/local/bin/tabup
USER tabup
EXPOSE 3457
# The probe lives in the binary because there is no node to ask with. /healthz is 200
# only when the database answers.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["tabup", "health"]
CMD ["tabup"]
