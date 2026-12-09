# syntax=docker/dockerfile:1

# ---- build: compile di arsitektur builder, cross-compile ke target (cepat, tanpa emulasi) ----
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/cashflow .

# ---- runtime: alpine + poppler (pdftotext) untuk membaca PDF mutasi ----
FROM alpine:3.22
RUN apk add --no-cache poppler-utils tzdata ca-certificates \
    && adduser -D -H -u 10001 app
COPY --from=build /out/cashflow /usr/local/bin/cashflow
USER app
ENV ADDR=0.0.0.0:8080 TZ=Asia/Jakarta
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 \
    CMD ["/usr/local/bin/cashflow", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/cashflow"]
