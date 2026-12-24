# Base images are pinned by digest, so a rebuild of the same commit gets the same
# toolchain and runtime; Dependabot (.github/dependabot.yml) proposes the updates.
FROM golang:1.27@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
# BOT is the command to build: docsbot (Most Files), stickerbot (Most Stickers) or
# toolsbot (Most Tools).
# No default on purpose: a service that forgot its BOT would silently build
# another bot and run it with its own token.
ARG BOT
RUN test -n "$BOT" || { echo "set the build arg BOT: docsbot, stickerbot or toolsbot" >&2; exit 1; }
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# REVISION is the deployed commit, written by CI before railway up; a build
# without it keeps the binary's own "unknown".
RUN ldflags=""; \
    if [ -f REVISION ]; then ldflags="-X main.revision=$(tr -cd '0-9a-f' < REVISION)"; fi; \
    CGO_ENABLED=0 go build -ldflags "$ldflags" -o /app ./cmd/${BOT}

# The nonroot variant runs as uid 65532; it ships CA certificates and a
# world-writable /tmp.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /app /app
USER nonroot:nonroot
ENTRYPOINT ["/app"]
