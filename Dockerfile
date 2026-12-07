FROM golang:1.27.1-alpine@sha256:8a5910f31396cd4d89662f56c68b3ae31d374308270a1c3bd96672ee5ed43414 AS builder

WORKDIR /app
RUN apk add --no-cache git
COPY go.mod go.sum ./
# При сетевой ошибке зеркала используется исходный репозиторий с проверкой контрольных сумм
RUN GOPROXY='https://proxy.golang.org|direct' go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o main ./cmd/server
RUN CGO_ENABLED=0 GOOS=linux go build -o migrate ./cmd/migrate
RUN CGO_ENABLED=0 GOOS=linux go build -o manage ./cmd/manage

FROM alpine@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
RUN apk --no-cache add ca-certificates
WORKDIR /app

# Создаем папку для загрузок
RUN addgroup -S tourgor && adduser -S -G tourgor tourgor \
    && mkdir -p /data/documents /data/operations && chown tourgor:tourgor /data/documents /data/operations

# Копируем файлы
COPY --from=builder /app/main .
COPY --from=builder /app/migrate .
COPY --from=builder /app/manage .
COPY --from=builder /app/web ./web
COPY --from=builder /app/configs ./configs

EXPOSE 8080
ENV STORAGE_ROOT=/data/documents OPERATIONS_ROOT=/data/operations
USER tourgor
CMD ["./main"]
