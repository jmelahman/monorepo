# syntax=docker/dockerfile:1.7

# The homelab's music client: the server, the page and the shared design all
# embedded in one binary (see homelab/docker-compose.yml).

FROM golang:1.27.4@sha256:205c7636d74e0ffbe3d007162df7d74f859f5a8c8322dfb9f907977686c126cf AS go
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN GOWORK=off go build -trimpath -ldflags="-s -w" -o /out/music .

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*
# yt-dlp, pinned to a version that was tested live: it resolves the
# audio behind api/yt/stream. YouTube changes things often enough that
# the pin wants bumping whenever streams stop resolving.
ARG YTDLP_VERSION=2026.10.26
RUN curl -fsSL -o /usr/local/bin/yt-dlp \
      "https://github.com/yt-dlp/yt-dlp/releases/download/${YTDLP_VERSION}/yt-dlp_linux" \
    && chmod +x /usr/local/bin/yt-dlp
COPY --from=go /out/music /usr/local/bin/music
EXPOSE 8095
ENTRYPOINT ["music", "serve", "--addr", ":8095", "--music", "/music", "--state", "/state"]
