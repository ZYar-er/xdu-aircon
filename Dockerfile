FROM golang:1.24-alpine AS builder

WORKDIR /src
RUN apk add --no-cache ca-certificates

COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal

ARG VERSION=docker
ARG COMMIT=none

RUN go generate ./internal/web/static && \
    CGO_ENABLED=0 go build -tags embedgzip -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/xdu-aircon ./cmd/xdu-aircon

FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=builder /out/xdu-aircon /xdu-aircon

ENV AIRCON_LISTEN=:8080 \
    AIRCON_DATA_DIR=/data \
    AIRCON_TZ=Asia/Shanghai

EXPOSE 8080
VOLUME ["/data"]

ENTRYPOINT ["/xdu-aircon"]
