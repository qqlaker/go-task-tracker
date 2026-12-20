# task-tracker

Учебный REST API на Go для задач и комментариев. Данные хранятся в PostgreSQL.
У каждой задачи есть история: когда её создали и как менялся статус.

## Запуск

Нужны Go 1.25 или новее, Make и Docker Compose с поддержкой `up --wait`.
Выполняй команды из папки с `go.mod`.

```sh
make up    # запустить PostgreSQL и Kafka
make run   # запустить API на localhost:8080
```

В другом терминале запусти обработчик событий:

```sh
make worker
```

Без него можно работать с задачами, но история обновится только после запуска
обработчика. Чтобы проверить, как делятся сообщения между двумя экземплярами,
запусти ещё один `make worker`.

Для остановки нажми `Ctrl+C` в каждом терминале, затем выполни `make down`.
Данные останутся в томах Docker. Если база уже есть с первого семестра,
`make up` добавит в неё новые таблицы. История начнётся с новых событий.

## Пример

```sh
curl -i localhost:8080/healthz
curl -i -H 'Content-Type: application/json' -d '{"title":"Сдать отчёт"}' localhost:8080/api/v1/tasks
```

В следующих запросах замени `1` на `data.id` из ответа:

```sh
task=localhost:8080/api/v1/tasks/1
curl -i -X PATCH -H 'Content-Type: application/json' -d '{"status":"in_progress"}' "$task/status"
curl -i -H 'Content-Type: application/json' -d '{"author":"Анна","body":"Готов черновик"}' "$task/comments"
curl -i "$task/history"
curl -i 'localhost:8080/api/v1/tasks?status=in_progress&limit=10'
```

В истории появятся две записи: создание задачи со статусом `todo` и переход
в `in_progress`. Если список пока пуст, повтори запрос через пару секунд:
воркер читает события из Kafka в фоне. Комментарии хранятся отдельно.

## API

| Метод | Путь | Что делает |
| --- | --- | --- |
| POST | `/api/v1/tasks` | Создать задачу |
| GET | `/api/v1/tasks` | Список задач, можно фильтровать по `status` |
| GET | `/api/v1/tasks/{id}` | Получить задачу |
| PATCH | `/api/v1/tasks/{id}` | Изменить `title` или `description` |
| PATCH | `/api/v1/tasks/{id}/status` | Сменить статус |
| GET | `/api/v1/tasks/{id}/history` | История задачи по порядку событий |
| DELETE | `/api/v1/tasks/{id}` | Удалить задачу |
| POST | `/api/v1/tasks/{id}/comments` | Добавить комментарий |
| GET | `/api/v1/tasks/{id}/comments` | Список комментариев |
| DELETE | `/api/v1/comments/{id}` | Удалить комментарий |
| GET | `/healthz` | Проверить подключение к БД |

Статусы: `todo → in_progress → done`. Из `in_progress` можно вернуться в `todo`.
За неизвестный статус API вернёт `400`, за недопустимый переход или конфликт
при смене статуса — `409`. Если задачи нет или её удалили, запрос вернёт `404`.

Результат запроса лежит в `data`, ошибка — в `error` с полями `code` и `message`.
После удаления сервер возвращает `204` без тела. У списков есть `meta` с общим
числом записей `total`, размером страницы `limit` (1–100, по умолчанию 20)
и смещением `offset` (от 0, по умолчанию 0).

## Настройки

Значения по умолчанию есть в [`.env.example`](.env.example). Программы читают
переменные окружения, например `APP_ADDR=:8090 make run`.

- `DATABASE_URL` — адрес PostgreSQL для API и обработчика.
- `KAFKA_BROKERS` — адреса брокеров через запятую. `KAFKA_TOPIC` — топик,
  `KAFKA_GROUP` — группа. Укажи один и тот же топик для `make up` и `make worker`.
- `EVENT_WORKERS` — сколько сообщений обрабатывать параллельно (1–64).
  `EVENT_BUFFER` — сколько читать за раз (1–65536, `0` означает одно сообщение).
  За одно чтение обработчик берёт максимум `2 × EVENT_WORKERS` сообщений.
- `SHUTDOWN_TIMEOUT` — сколько ждать завершения работы при остановке (по умолчанию 10 с).

По умолчанию Docker занимает порты 5432 и 9092. Если они заняты, задай `DB_PORT`
и `KAFKA_PORT` для Compose и поменяй порты в `DATABASE_URL` и `KAFKA_BROKERS`.

## Тесты

```sh
make test          # модульные тесты
make race          # проверка гонок
make cover         # покрытие без моков, минимум 60%
make cover-html    # отчёт в coverage.html
make mocks         # обновить моки через mockgen
make integration   # нужен make up
make bench         # бенчмарк обработки событий
make profile       # профили CPU и памяти
```

[Как устроена история задач, тесты с Kafka и результаты бенчмарка](docs/semester-2.md)
