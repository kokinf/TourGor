# Обслуживание локального окружения

## Демоданные и сотрудники

Демонстрационные аккаунты и данные добавляются один раз командой `manage seed-dev` — инструкция в [README](../README.md). Повтор не меняет пароли и возвращает конфликт. Seed разрешён только в development.

Менеджеров и администраторов создаёт администратор в кабинете «Пользователи». Для первого администратора без seed используйте CLI:

```powershell
$staffPassword = Read-Host 'Пароль: от 12 символов, до 72 байт UTF-8' -AsSecureString
try {
    [System.Net.NetworkCredential]::new('', $staffPassword).Password |
        docker compose exec -T app ./manage create-staff -email owner@example.org -name 'Администратор' -role admin -password-stdin
} finally {
    $staffPassword.Dispose()
}
```

Для менеджера укажите `-role manager`. Для сброса пароля активного сотрудника передайте пароль тем же способом команде `reset-staff-password -user-id UUID -password-stdin`. Сброс отзывает старые сессии, клиентские аккаунты этой командой не изменяются.

Обычный администратор не читает чужие документы. Отдельное разрешение выдаётся и отзывается CLI:

```text
docker compose exec app ./manage grant-documents -user-id UUID
docker compose exec app ./manage revoke-documents -user-id UUID
```

Чужой download требует причины и аудируется. Уход с роли admin отзывает это разрешение. CLI требует доступа оператора к локальному окружению; пароль не передаётся аргументом процесса.

## Обновление схемы

Compose применяет миграции перед стартом app. Версии и SHA-256 записываются в schema_migrations, каждая версия выполняется в транзакции. Изменять уже применённый SQL нельзя.

Для обновления окружения с сохранением данных сначала сделайте backup и восстановите его в отдельную БД:

```text
docker compose stop app
docker compose build migrate
docker compose run --rm migrate
docker compose up -d --wait app
```

Старая схема без ledger принимается только явным `migrate -baseline-legacy` на отдельной восстановленной копии. Для новой БД флаг не нужен. Историческая неизвестная цена не вычисляется из текущей. Команды `legacy-report`, `reconcile-booking`, `import-legacy-document` служат ручному переносу старых данных и не требуются для обычного запуска с seed.

## Резервная копия и восстановление

Нужны PowerShell 7 и Docker. Имя `-Project` должно совпадать с именем вашего Compose project; пример ниже использует `tourgor`.

```powershell
pwsh -NoProfile -File scripts/backup.ps1 -Project tourgor -BackupRoot C:/private/tourgor-backups
```

Скрипт на время снимка останавливает app, сохраняет PostgreSQL и private storage, проверяет manifest/checksums и возвращает ранее работавшее приложение. Сторонние CLI и ручное изменение данных на это время исключите. Копии приватны и не зашифрованы; они не должны попадать в репозиторий. Ротация по умолчанию — 7 дневных и 4 недельных копии.

Для restore подготовьте отдельный Compose-file с пустыми БД/документами, тем же образом и совместимой PostgreSQL. App target должен быть остановлен:

```powershell
pwsh -File scripts/restore.ps1 -BackupDirectory C:/private/tourgor-backups/BACKUP_ID -TargetProject tourgor-restore -ComposeFile restore-compose.yml
```

Не восстанавливайте поверх исходного проекта. Скрипт проверяет пустой target, hashes, файлы и counts; приложение запускается отдельно после успешного восстановления. При неудаче используйте новый пустой target. Универсального безопасного down для всех версий схемы нет: откат выполняется восстановлением согласованной копии и подходящего образа.

## Диагностика и очистка

- `docker compose ps` — состояние сервисов; `/health/ready` — БД и готовность миграций.
- `docker compose exec -T app ./manage report` — безопасный JSON-отчёт из private operations root.
- Request logs хранятся 14 дней, бизнес-аудит — 90 дней по умолчанию. Настройки — [CONFIGURATION.md](CONFIGURATION.md).
- Истёкшие сессии, quote и ключи очищаются фоновым обслуживанием. Удалённый документ сразу недоступен, физическая очистка повторяет ошибки.
- `docker compose down` сохраняет volumes. Удаление volume не является обновлением схемы или способом исправить ошибку миграции.
