FROM golang:1.20-alpine AS build
RUN apk add --no-cache git
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# VERSION/COMMIT can be passed as build args; otherwise they come from the
# git checkout (.git is part of the build context).
ARG VERSION
ARG COMMIT
RUN v="${VERSION:-$(git describe --tags --dirty 2>/dev/null || echo dev)}" && \
    c="${COMMIT:-$(git rev-parse HEAD 2>/dev/null || echo unknown)}" && \
    echo "building apa $v ($c)" && \
    CGO_ENABLED=0 go build -buildvcs=false -ldflags "-s -w -X main.version=$v -X main.commit=$c" -o /apa .

FROM alpine:3.18
COPY --from=build /apa /apa
VOLUME /data
ENV APA_DB=/data/apa.db APA_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/apa"]
