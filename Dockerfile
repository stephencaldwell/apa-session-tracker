FROM golang:1.20-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /apa .

FROM alpine:3.18
COPY --from=build /apa /apa
VOLUME /data
ENV APA_DB=/data/apa.db APA_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/apa"]
