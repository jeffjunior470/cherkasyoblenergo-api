# Build
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.25 AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG AppVersion=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X 'cherkasyoblenergo-api/internal/config.AppVersion=${AppVersion}'" -o cherkasyoblenergo_api ./cmd/server/main.go

# Runtime
FROM alpine:3.25
RUN apk add --no-cache tzdata
ENV TZ=Europe/Kyiv

WORKDIR /app
COPY --from=builder /app/cherkasyoblenergo_api .
COPY static /app/static
# The app requires a .env file and only reads DB_NAME and API_KEY from the
# environment when the file declares them. This one holds no secrets: pass real
# settings at run time (env_file, --env-file or -e), they take precedence.
RUN printf 'DB_NAME=/app/db/cherkasyoblenergo.db\nAPI_KEY=\n' > .env \
    && mkdir -p db && chown 1000:1000 db
EXPOSE 8080
# 127.0.0.1, not localhost: the app listens on IPv4 only. The header keeps
# FORCE_HTTPS=true from redirecting the check.
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -qO- --header "X-Forwarded-Proto: https" "http://127.0.0.1:${SERVER_PORT:-8080}/health" || exit 1
CMD ["./cherkasyoblenergo_api"]
