# Финансовый учет

Автор: Марина Чурсина. Итоговый проект по дисциплине «Язык Go» и разделу «Нереляционные базы данных».

Сервис учёта личных расходов на Go. Пользователь записывает бюджеты и транзакции через HTTP API или Google Таблицу и получает отчёт по категориям. Gateway проверяет JWT и вызывает Ledger по gRPC; Ledger работает с PostgreSQL и кеширует отчёты в Redis.

## Структура проекта

| Путь | Назначение |
| --- | --- |
| `gateway/` | HTTP API, валидация, JWT, gRPC-клиент |
| `ledger/` | Домен, бизнес-правила, конкурентный импорт, gRPC-сервер |
| `deploy/` | Точки входа, PostgreSQL/Redis, миграции Goose |
| `proto/ledger/v1/ledger.proto` | Контракт взаимодействия сервисов |
| `google-sheets/Code.gs` | Исходный код интеграции с Google Таблицей |

Контракт HTTP API: **[OpenAPI 3.0](docs/openapi.yaml)**. Все прикладные маршруты требуют `Authorization: Bearer <JWT>`. Без токена доступны `/ping`, `/ready`, регистрация и вход. Ошибки API возвращаются в JSON с полем `error` (кроме текстового ответа `/ping`).

## Демонстрация
**[Видео](Демонстрация.mp4)**

## Запуск через Docker Compose

Требуется Docker Desktop / Docker Compose. В PowerShell из корня репозитория:

```powershell
Copy-Item .env.example .env
```

В `.env` задайте собственные `POSTGRES_PASSWORD` и `JWT_SECRET` длиной от 32 символов. Пароль в `DATABASE_URL` из примера также должен совпадать, если применяете миграции с хоста. Compose формирует внутренний адрес БД из `POSTGRES_*` самостоятельно. При конфликте порта PostgreSQL измените `DB_PORT`; порт Gateway задаётся `GATEWAY_PORT`. Не публикуйте `.env` и реальные пароли.

```powershell
docker compose -f docker-compose.yml up -d --wait db redis
docker compose -f docker-compose.yml run --rm --build --no-deps gateway up
docker compose -f docker-compose.yml up -d --build ledger gateway
docker compose -f docker-compose.yml ps
Invoke-RestMethod http://localhost:8080/ping
Invoke-RestMethod http://localhost:8080/ready
```

Команда `gateway up` применяет миграции Goose; повторный запуск безопасен. Ожидаемые ответы: `pong` и `{ "status": "ready" }`. В Compose работают `db`, `redis`, `ledger` и `gateway`; Gateway доступен на порту 8080, Ledger общается с ним по gRPC внутри сети. PostgreSQL хранит данные в томе `pgdata`, поэтому `docker compose -f docker-compose.yml down` не удаляет записи. Не используйте `down -v`, если хотите их сохранить.

## Проверка HTTP API

Полные схемы запросов и ответов находятся в [OpenAPI](docs/openapi.yaml). Пример PowerShell для нового пользователя (при повторной проверке используйте другое имя либо сразу войдите существующим пользователем):

```powershell
$base = 'http://localhost:8080'
$username = 'teacher-demo'
$password = Read-Host 'Пароль для демонстрации (не менее 8 символов)'
$credentials = @{ username = $username; password = $password } | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri "$base/api/auth/register" -ContentType 'application/json' -Body $credentials
$token = (Invoke-RestMethod -Method Post -Uri "$base/api/auth/login" -ContentType 'application/json' -Body $credentials).token
$headers = @{ Authorization = "Bearer $token" }

$budget = @{ category = 'транспорт'; limit = 5000 } | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri "$base/api/budgets" -Headers $headers -ContentType 'application/json' -Body $budget
$transaction = @{ amount = 43.00; category = 'транспорт'; description = 'ВПАТП №3'; date = '2026-11-21' } | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri "$base/api/transactions" -Headers $headers -ContentType 'application/json' -Body $transaction
Invoke-RestMethod -Uri "$base/api/budgets" -Headers $headers
Invoke-RestMethod -Uri "$base/api/transactions" -Headers $headers
Invoke-RestMethod -Uri "$base/api/reports/summary?from=2026-11-01&to=2026-11-30" -Headers $headers
Invoke-WebRequest -Uri "$base/api/transactions/export.csv" -Headers $headers -OutFile transactions.csv
```

Бюджет задаётся отдельно для категории пользователя; повторный POST для той же категории обновляет лимит. Превышение лимита возвращает HTTP 409 и не сохраняет транзакцию. Некорректные данные возвращают 400, внутренняя ошибка — 500, таймаут — 504. Отчёт содержит суммы по категориям, процент использования бюджета и общий итог. Два последовательных одинаковых запроса отчёта позволяют увидеть `report cache miss` и `report cache hit` в `docker compose -f docker-compose.yml logs ledger`; TTL записи Redis — 30 секунд.

Redis работает в Compose как сервис `redis`; Ledger подключается через `REDIS_ADDR=redis:6379`. `REDIS_DB` (по умолчанию `0`) и необязательный `REDIS_PASSWORD` передаются из `.env`. В логах Ledger при старте выводится `Redis connected`. Списки бюджетов тоже кешируются в Redis на 20 секунд отдельно для каждого пользователя; повторное чтение даёт `budgets cache hit`, а успешное изменение бюджета переключает версию ключа, поэтому следующее чтение получает актуальные данные из PostgreSQL. Для проверки выполните дважды `Invoke-RestMethod -Uri "$base/api/budgets" -Headers $headers`, затем посмотрите `docker compose -f docker-compose.yml logs --tail=40 ledger`.

Пакетный импорт `POST /api/transactions/bulk?workers=4` принимает JSON-массив транзакций и возвращает `accepted`, `rejected` и `errors` с индексами элементов. Реализован пул горутин с каналами, `WaitGroup`, атомарными счётчиками и остановкой через `context`. Это выбранная в критериях альтернатива импорту CSV. CSV-экспорт доступен по `GET /api/transactions/export.csv`.

## Google Таблица и демонстрация

**[Рабочий пример Google Таблицы «Финансовый учет»](https://docs.google.com/spreadsheets/d/1es_N-yi4hP11etC78Vm2gKw8ghtcLR2edpwP3_axLeA/edit?usp=sharing)** содержит листы «Бюджеты», «Транзакции», «Отчёт». Скрипт [google-sheets/Code.gs](google-sheets/Code.gs) отправляет бюджет и транзакцию через API, а отчёт загружает обратно в лист. Для проверки действий в своей копии таблицы откройте **Расширения → Apps Script**, вставьте скрипт и в **Настройки проекта → Свойства скрипта** задайте `API_URL` — публичный HTTPS-адрес Gateway без завершающего `/`. Обновите таблицу, войдите через меню «Траты» и разрешите Apps Script доступ к внешним запросам. JWT хранится в пользовательских свойствах Apps Script.

В доступном примере уже заполнен сценарий:

1. На листе «Бюджеты» отправлены лимиты 5000 для категорий «еда» и «транспорт»; статус обеих строк — «Сохранено».
2. На листе «Транзакции» отправлены расходы 125,50 («еда»), 43,00 и 850,00 («транспорт»); у каждой строки есть статус «Сохранено, ID …».
3. На листе «Отчёт» выбран период **2026-11-14 — 2026-11-22**. Обновление отчёта показывает: «еда» — 125,50 (2,51% бюджета), «транспорт» — 893,00 (17,86%), общий итог — **1018,50**.

Для подключения Apps Script нужен доступный из интернета HTTPS API: `localhost` в облачном скрипте не работает. Для временного показа можно запустить `cloudflared tunnel --url http://localhost:8080` и записать выданный адрес `https://….trycloudflare.com` в `API_URL`. Такой адрес действует только пока запущены компьютер, Docker и туннель; после перезапуска он может измениться. Для проверки работающего API позднее нужен постоянный сервер и HTTPS-адрес.

## Тесты

Тесты запускаются отдельно в каждом Go-модуле. Скрипт [scripts/test-all.sh](scripts/test-all.sh) устанавливает инструменты в Linux-контейнере, генерирует protobuf, создаёт `go.sum`, запускает тесты с детектором гонок и формирует `cover.out` для трёх модулей. Из корня проекта в PowerShell:

```powershell
docker run --rm --mount "type=bind,source=$($PWD.Path),target=/src" -w /src golang:1.24-alpine sh /src/scripts/test-all.sh
```

Команда требует доступа Docker к интернету при первой загрузке зависимостей. Сохраните сгенерированные `go.sum` и `.pb.go` в репозитории. В проекте есть табличные тесты валидации домена, HTTP-тесты и тесты конкурентного импорта с отменой.

## Порядок запуска с миграциями

```powershell
cp .env.example .env
docker compose up -d db
docker compose run --rm --no-deps --entrypoint /app/gateway gateway up
docker compose up -d --build
Invoke-RestMethod http://localhost:8080/ready
```

Миграции Goose применяются до запуска Ledger и Gateway. Интеграционный тест Redis находится в scripts/test-redis-integration.sh.