FROM golang:1.26-alpine AS build

ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=amd64

WORKDIR /app

COPY go.mod go.sum ./

RUN go mod tidy

COPY . .

ARG VERSION=dev

RUN go build -ldflags="-s -w -X main.version=${VERSION}" -o /app/runecs .

FROM alpine:latest

WORKDIR /app/

RUN apk --no-cache add ca-certificates

COPY --from=build /app/runecs .

RUN adduser -D appuser
USER appuser

ENTRYPOINT ["./runecs"]
