# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder

ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags "-s -w \
      -X github.com/Justity/uptime-monitor/internal/version.Version=${VERSION} \
      -X github.com/Justity/uptime-monitor/internal/version.Commit=${COMMIT} \
      -X github.com/Justity/uptime-monitor/internal/version.Date=${DATE}" \
    -o /out/uptime-monitor ./cmd/uptime-monitor

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /out/uptime-monitor /uptime-monitor
COPY --from=builder /src/configs/config.yaml /etc/uptime-monitor/config.yaml

EXPOSE 8080
USER nonroot:nonroot

ENTRYPOINT ["/uptime-monitor"]
CMD ["serve", "-config", "/etc/uptime-monitor/config.yaml"]
