FROM golang:1.27.2-alpine AS build
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/geolook ./cmd/geolook

# CI runs the same PostgreSQL-backed Go regressions on each native architecture.
FROM golang:1.27.2-alpine AS test
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}
RUN apk add --no-cache gcc musl-dev bash
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY scripts/run_go_tests.sh ./scripts/run_go_tests.sh
ENTRYPOINT ["bash", "/src/scripts/run_go_tests.sh"]

FROM alpine:3.23 AS runtime
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 1000 application \
    && adduser -S -D -u 1000 -G application application \
    && mkdir -p /app/work /app/.jobs \
    && chown -R application:application /app
WORKDIR /app
COPY --from=build /out/geolook /usr/local/bin/geolook
COPY LICENSE ./
COPY references ./references
ENV TZ=Asia/Shanghai GEOLOOK_ROOT=/app GEOLOOK_HOST=0.0.0.0
USER application
EXPOSE 8765
VOLUME ["/app/work"]
ENTRYPOINT ["geolook"]
CMD ["ui", "--no-open", "--port", "8765"]
