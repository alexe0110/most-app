FROM golang:1.27 AS build
# BOT is the command to build: docsbot (Most Files) or stickerbot (Most Stickers).
# No default on purpose: a service that forgot its BOT would silently build
# another bot and run it with its own token.
ARG BOT
RUN test -n "$BOT" || { echo "set the build arg BOT: docsbot or stickerbot" >&2; exit 1; }
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /app ./cmd/${BOT}

FROM gcr.io/distroless/static-debian12
COPY --from=build /app /app
ENTRYPOINT ["/app"]
