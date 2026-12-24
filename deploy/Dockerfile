# Stage 1: Build Vue 3 + TypeScript frontend natively on build host
FROM --platform=$BUILDPLATFORM node:20-alpine AS frontend-builder
WORKDIR /src
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

# Stage 2: Cross-compile Go backend binary with embedded frontend assets
FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS backend-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN rm -rf ./internal/webui/dist && mkdir -p ./internal/webui/dist
COPY --from=frontend-builder /src/dist ./internal/webui/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/android-web-debugger ./cmd/server

# Stage 3: Minimal non-root target-arch runtime image with adb and SHA-256 verified scrcpy-server v5.0.1
FROM alpine:3.20
RUN apk add --no-cache android-tools ca-certificates curl tzdata && \
    adduser -D -u 1000 -G root debugger && \
    mkdir -p /app /home/debugger/.android /home/debugger/data && \
    chmod 700 /home/debugger/.android /home/debugger/data

ARG SCRCPY_VERSION=v5.0.1
ARG SCRCPY_SHA256=764eb6f79811d5211fe9df341120882ba9994c7a61b897d7bf3fb662e53bc536
RUN curl -fsSL -o /app/scrcpy-server.jar \
    "https://github.com/Genymobile/scrcpy/releases/download/${SCRCPY_VERSION}/scrcpy-server-${SCRCPY_VERSION}" && \
    echo "${SCRCPY_SHA256}  /app/scrcpy-server.jar" | sha256sum -c -

COPY --from=backend-builder /out/android-web-debugger /app/android-web-debugger
RUN chown -R 1000:0 /app /home/debugger && \
    chmod 755 /app/android-web-debugger && \
    chmod 644 /app/scrcpy-server.jar

ENV HOME=/home/debugger \
    ANDROID_USER_HOME=/home/debugger/.android \
    DATA_DIR=/home/debugger/data \
    PORT=8080 \
    SCRCPY_SERVER_PATH=/app/scrcpy-server.jar

USER 1000:0
EXPOSE 8080
ENTRYPOINT ["/app/android-web-debugger"]
