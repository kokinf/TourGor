# Конфигурация

Конфигурация читается из `configs/config.yaml` либо пути `CONFIG_PATH`. После YAML применяются поддерживаемые переменные окружения, затем выполняется валидация. Приложение само не читает `.env`: этот файл читает Docker Compose.

## Переменные приложения

| Переменная | Назначение |
| --- | --- |
| `CONFIG_PATH` | Путь к YAML конфигурации. |
| `SERVER_HOST`, `PORT` | Адрес и порт HTTP внутри процесса. |
| `WEB_DIR` | Каталог шаблонов и статических ресурсов. |
| `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME`, `DB_SSLMODE` | Подключение PostgreSQL; пароль обязателен. |
| `APP_ENV` | `development` или `production`; демоданные доступны только в development. |
| `APP_ORIGIN` | Точный origin без пути, query и завершающего `/`, например `http://localhost:8080`. |
| `AUTH_LOCAL_HTTP` | Локальный HTTP-режим; запрещён при production. |
| `TRUSTED_PROXIES` | Точные IP/CIDR через запятую; пустое значение сбрасывает доверие proxy. |
| `STORAGE_ROOT` | Абсолютный приватный каталог документов. |
| `OPERATIONS_ROOT` | Отдельный приватный каталог отчётов и журналов. |

Compose задаёт собственные значения внутри контейнера. Host-порт `PORT` из `.env` отображается на HTTP-порт 8080 контейнера; вместе с host-портом необходимо менять `APP_ORIGIN`. `PGADMIN_PASSWORD` относится к необязательному Compose-сервису, не к приложению.

Относительные `server.web_dir`, `storage.root` и `operations.root` разрешаются относительно YAML. Документы и operations должны находиться вне web-root и не пересекаться. В Compose используются volumes `/data/documents` и `/data/operations`.

## YAML-параметры

| Раздел | Параметры и исходные значения |
| --- | --- |
| `auth` | `bcrypt_cost: 12`, environment/origin/local_http. |
| `server` | read_header_timeout 5s, read_timeout 30s, write_timeout 30s, idle_timeout 60s, shutdown_timeout 15s; trusted_proxies и allowlist изображений. |
| `database` | connect_timeout 5s, query_timeout 5s по умолчанию, max_open_conns 10, max_idle_conns 5, conn_max_lifetime 30m. |
| `storage` | max_file_bytes 10485760, max_documents 10. Размер не превышает 10 МиБ; количество настраивается до 100. |
| `operations` | request_log_days 14, audit_days 90, root. |

Для этих настроек нет неявных env-аналогов: используйте реально поддерживаемые поля YAML. Версии Go и зависимостей берутся из manifests; версия Go в Docker соответствует `go.mod`.

## Локальный запуск без Compose

Нужны Go 1.27.1 и отдельная PostgreSQL. Из корня репозитория в PowerShell:

```powershell
$env:DB_HOST = '127.0.0.1'
$env:DB_USER = 'tourgor'
$env:DB_NAME = 'tourgor'
# Задайте DB_PASSWORD через окружение своего терминала.
go run ./cmd/migrate
go run ./cmd/server
```

Настройте БД до запуска. Для существующей старой схемы порядок отличается — [MAINTENANCE.md](MAINTENANCE.md). Неверные настройки, недоступная БД или неподходящий ledger останавливают запуск; запасного фиктивного хранилища нет.

Для production нужны HTTPS, соответствующий `APP_ORIGIN` и отключённый локальный HTTP-режим (`AUTH_LOCAL_HTTP=false`). Подробности защиты — [SECURITY.md](SECURITY.md).
