# syntax=docker/dockerfile:1
FROM node:24-alpine AS frontend
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
RUN apk add --no-cache git
ARG GIT_COMMIT
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /src/gui/webui/dist ./gui/webui/dist
RUN COMMIT="${GIT_COMMIT:-$(git rev-parse HEAD 2>/dev/null || echo dev)}"; \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X unigw2api/internal/buildinfo.Commit=${COMMIT}" -o /out/unigw ./cmd/unigw
RUN set -eu; for tool in login credit signin trial activity; do \
      CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/$tool ./cmd/$tool; \
    done

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata python3 bash docker-cli \
    && adduser -D -u 10001 app \
    && mkdir -p /app/auths /app/data \
    && chown -R app:app /app
WORKDIR /app
COPY --from=build /out/ /app/
COPY scripts/*.py /app/scripts/
COPY LICENSE NOTICE /app/
COPY licenses/ /app/licenses/
COPY --chown=app:app config.example.json /app/config.json
USER app
EXPOSE 7863
ENTRYPOINT ["/app/unigw", "-config", "/app/config.json"]
