ARG GOLANG_VERSION=1.23

FROM golang:${GOLANG_VERSION}-alpine AS build
LABEL authors="Dave Hornigan<dave@hornigan.com>"

WORKDIR /app

COPY go.mod go.sum /app/
RUN go mod download

COPY . /app/
RUN go generate .

# Release tag baked into the binary (main.version), exposed on /version.
ARG APP_VERSION=dev

RUN go build -trimpath -ldflags="-s -w -X main.version=${APP_VERSION}" \
    -o /app/build/api /app/cmd/api/main.go

FROM alpine AS api

RUN apk add --no-cache ca-certificates

WORKDIR /app
COPY --from=build /app/build/ /app/

CMD ["/app/api"]