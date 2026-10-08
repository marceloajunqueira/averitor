# Imagem do Craftero: um binário Go estático com o frontend embutido.
# Build a partir da raiz do repositório: docker build -f deploy/Dockerfile -t craftero:dev .

FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/craftero ./cmd/craftero

FROM alpine:3.21
RUN addgroup -g 10001 craftero && adduser -D -u 10001 -G craftero craftero \
    && mkdir -p /data/gateway && chown -R craftero:craftero /data
COPY --from=build /out/craftero /usr/local/bin/craftero
USER craftero
ENV CRAFTERO_LISTEN_ADDR=:8080 \
    CRAFTERO_DATA_DIR=/data \
    GOMEMLIMIT=400MiB
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=20s CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["craftero"]
