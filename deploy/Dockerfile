# Stage 1: Build Vue 3 + TypeScript frontend
FROM node:20-alpine AS frontend-builder
WORKDIR /src
COPY frontend/package.json frontend/package-lock.json* ./
RUN npm install --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

# Stage 2: Build Go backend binary
FROM golang:1.23-alpine AS backend-builder
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/android-web-debugger ./cmd/server

# Stage 3: Minimal runtime image with adb and scrcpy-server v5.0.1
FROM alpine:3.20
RUN apk add --no-cache android-tools ca-certificates curl tzdata && \
    mkdir -p /app /root/.android

ARG SCRCPY_VERSION=v5.0.1
RUN curl -fsSL -o /app/scrcpy-server.jar \
    "https://github.com/Genymobile/scrcpy/releases/download/${SCRCPY_VERSION}/scrcpy-server-${SCRCPY_VERSION}" && \
    test -s /app/scrcpy-server.jar

COPY --from=backend-builder /out/android-web-debugger /app/android-web-debugger
COPY --from=frontend-builder /src/dist /app/dist

ENV PORT=8080 \
    SCRCPY_SERVER_PATH=/app/scrcpy-server.jar \
    STATIC_DIR=/app/dist

EXPOSE 8080
ENTRYPOINT ["/app/android-web-debugger"]

