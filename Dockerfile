FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /brokerage ./cmd/brokerage

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=builder /brokerage /usr/local/bin/brokerage
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/brokerage"]
