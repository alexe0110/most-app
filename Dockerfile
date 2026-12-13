FROM golang:1.27 AS build
# BOT is the command to build: docsbot (Most Files) or stickerbot (Most Stickers).
ARG BOT=docsbot
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /app ./cmd/${BOT}

FROM gcr.io/distroless/static-debian12
COPY --from=build /app /app
ENTRYPOINT ["/app"]
