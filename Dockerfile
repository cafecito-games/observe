FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/observe ./cmd/observe

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
COPY --from=builder /out/observe /usr/local/bin/observe
WORKDIR /var/lib/observe
VOLUME ["/var/lib/observe"]
EXPOSE 8080 8081
ENTRYPOINT ["observe"]
CMD ["serve", "--config", "/etc/observe/observe.yaml"]
