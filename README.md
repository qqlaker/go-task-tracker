# task-tracker

Небольшой REST API для учёта задач и комментариев к ним.

## Стек

- Go, `net/http` версия 1.22
- PostgreSQL через `database/sql` и драйвер pgx, пул соединений настроен
- `log/slog` для логов
- `errgroup` и канал для фонового воркера событий
- `go.uber.org/mock` для моков в тестах, `testify` для проверок

## Структура

```
cmd/api          точка входа, сборка зависимостей, graceful shutdown
internal/config  настройки из переменных окружения
internal/domain  типы, правила статусов, ошибки
internal/service бизнес-логика, объявляет интерфейсы репозитория и публикатора
internal/repository/postgres   реализация на SQL
internal/transport/http        хендлеры, роутер, формат ответа
internal/worker  публикация и обработка событий
```

## Запуск

Нужны Go и Docker.

```sh
make up    # поднять PostgreSQL
make run   # запустить API
```

Настройки читаются из переменных окружения (см. `.env.example`):
`APP_ADDR`, `DATABASE_URL`, `SHUTDOWN_TIMEOUT`, `EVENT_BUFFER`.

## API

Ответы в едином формате: `{"data": ...}` при успехе и
`{"error": {"code": ..., "message": ...}}` при ошибке. Списки дополнительно
содержат `meta` с пагинацией.

| Метод | Путь | Описание |
| --- | --- | --- |
| POST | `/api/v1/tasks` | создать задачу |
| GET | `/api/v1/tasks` | список задач (`?status=&limit=&offset=`) |
| GET | `/api/v1/tasks/{id}` | получить задачу |
| PATCH | `/api/v1/tasks/{id}` | изменить заголовок/описание |
| PATCH | `/api/v1/tasks/{id}/status` | сменить статус |
| DELETE | `/api/v1/tasks/{id}` | удалить задачу |
| POST | `/api/v1/tasks/{id}/comments` | добавить комментарий |
| GET | `/api/v1/tasks/{id}/comments` | список комментариев |
| DELETE | `/api/v1/comments/{id}` | удалить комментарий |
| GET | `/healthz` | проверка живости и доступности БД |

Статусы меняются по правилам: `todo -> in_progress -> done`, а также
`in_progress -> todo`. Любой другой переход возвращает `409 Conflict`.

Пример:

```sh
curl -X POST localhost:8080/api/v1/tasks -d '{"title":"написать отчёт"}'
curl localhost:8080/api/v1/tasks
curl -X PATCH localhost:8080/api/v1/tasks/1/status -d '{"status":"in_progress"}'
```

## Тесты

```sh
make test    # прогнать тесты
make cover   # покрытие по слоям с логикой (domain, service, transport)
make mocks   # перегенерировать моки
```
