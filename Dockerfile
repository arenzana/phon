# Phon server. Build: docker build -t ghcr.io/arenzana/phon .
# Multi-arch: docker buildx build --platform linux/amd64,linux/arm64 .
# The web app and the Go binary are built on the build machine's own platform
# and cross-compiled (no emulation); only the final stage is per platform.

# node:26-alpine
FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS webbuild
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web ./
RUN npm run build

# golang:1.27-alpine
FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/embed.go
COPY --from=webbuild /web/dist ./web/dist
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG COMMIT=
ARG DATE=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.Version=${VERSION} -X main.Commit=${COMMIT} -X main.Date=${DATE}" \
    -o /phon ./cmd/phon

# alpine:3.23
FROM alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
ARG VERSION=dev
LABEL org.opencontainers.image.title="Phon" \
      org.opencontainers.image.description="Self-hosted podcast server with a web app: sync, transcripts, chapters and sharing" \
      org.opencontainers.image.source="https://github.com/arenzana/phon" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.version="${VERSION}"
RUN apk add --no-cache ffmpeg ca-certificates tzdata && adduser -D -u 10001 phon && mkdir /data && chown phon /data
COPY --from=build /phon /usr/local/bin/phon
USER phon
ENV PHON_DATA=/data PHON_ADDR=:8080
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["phon"]
