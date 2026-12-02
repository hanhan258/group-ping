# group-ping server: builds all agent binaries and serves them under /download/
FROM golang:1.26-alpine AS build
WORKDIR /src
RUN apk add --no-cache make git
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN make VERSION=$VERSION all

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata iputils-tracepath
WORKDIR /app
COPY --from=build /src/dist /app/dist
ENV GP_DATA=/app/data GP_DIST=/app/dist GP_LISTEN=:28473
VOLUME /app/data
EXPOSE 28473
ENTRYPOINT ["/app/dist/group-ping-server"]
