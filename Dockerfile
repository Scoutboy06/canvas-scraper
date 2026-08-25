FROM golang:1.25-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /canvas-scraper ./cmd/canvas-scraper

FROM alpine:3.22

RUN apk add --no-cache ca-certificates git
COPY --from=build /canvas-scraper /usr/local/bin/canvas-scraper

ENTRYPOINT ["canvas-scraper"]
