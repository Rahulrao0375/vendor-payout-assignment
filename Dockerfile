# syntax=docker/dockerfile:1

FROM node:22-alpine AS frontend-builder
ARG VITE_DEMO_PREVIEW=false
ENV VITE_DEMO_PREVIEW=${VITE_DEMO_PREVIEW}
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27.4-alpine AS backend-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:3.23 AS runtime
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S payout \
    && adduser -S -G payout payout
WORKDIR /app
COPY --from=backend-builder --chown=payout:payout /out/server /app/server
COPY --from=frontend-builder --chown=payout:payout /src/web/dist /app/web
ENV APP_ADDR=:8080 \
    STATIC_DIR=/app/web
USER payout:payout
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=20s --retries=3 \
    CMD ["/app/server", "-healthcheck"]
ENTRYPOINT ["/app/server"]
