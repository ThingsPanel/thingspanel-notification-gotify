FROM golang:1.23-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOPROXY=off GOSUMDB=off go build -buildvcs=false -trimpath -o /out/plugin ./cmd/plugin
FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=build /out/plugin /plugin
COPY LICENSE /licenses/LICENSE
USER 10001
EXPOSE 5080
ENTRYPOINT ["/plugin"]
