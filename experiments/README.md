# Воспроизведение технических опытов

Нужны Docker и Python 3. Данные синтетические; реальные отношения компании в опытах не используются. Команды предполагают запуск из корня репозитория.

## ReBAC

Использованные версии: `openfga/openfga:v1.21.0` и `authzed/spicedb:v1.56.0`. Для проверки на свободных локальных портах:

```sh
docker run --rm -d --name rebac-opa-openfga-spike -p 127.0.0.1:18080:8080 openfga/openfga:v1.21.0 run
docker run --rm -d --name rebac-opa-spicedb-spike -p 127.0.0.1:18443:8443 authzed/spicedb:v1.56.0 serve --http-enabled --grpc-preshared-key spike-local-token
python3 experiments/rebac_spike.py openfga --base http://127.0.0.1:18080
python3 experiments/rebac_spike.py spicedb --base http://127.0.0.1:18443 --token spike-local-token
python3 experiments/version_isolation.py openfga --base http://127.0.0.1:18080
python3 experiments/version_isolation.py spicedb --base http://127.0.0.1:18443 --token spike-local-token
python3 experiments/rebac_bulk.py openfga --base http://127.0.0.1:18080
python3 experiments/rebac_bulk.py spicedb --base http://127.0.0.1:18443 --token spike-local-token
docker stop rebac-opa-openfga-spike rebac-opa-spicedb-spike
```

Скрипт OpenFGA создаёт новый store на каждый запуск. Контейнеры этого опыта используют данные в памяти и удаляются после остановки. `version_isolation.py` читает изменения из `testdata/spike/publication.json` и оставляет незавершённую черновую проекцию без изменения опубликованной. `rebac_bulk.py` проверяет все 240 прямых кандидатов. Вывод содержит проверки и приблизительное время отдельных локальных запросов; значения времени не следует использовать как сравнение производительности.

Пробный [Go клиент](go_spike/main.go) читает кандидатов через оба HTTP API после загрузки графа. Для OpenFGA ему нужны `store_id` и `model_id` из вывода `rebac_spike.py`; для SpiceDB — тестовый токен:

```sh
go run ./experiments/go_spike -engine openfga -base http://127.0.0.1:18080 -store STORE_ID -model MODEL_ID
go run ./experiments/go_spike -engine spicedb -base http://127.0.0.1:18443 -token spike-local-token
```

Для проверки после перезапуска был также использован временный PostgreSQL 16: отдельные базы `openfga` и `spicedb`, миграции каждого движка, загрузка общего графа, остановка и новый запуск обоих серверов с теми же URI. Повторный Go запрос вернул тех же кандидатов. Этот опыт проверяет сохранность данных движка, а не атомарность указателя версии собственного каталога.

## PBAC

Нужен образ `openpolicyagent/opa:1.20.2`:

```sh
python3 experiments/opa/check_cases.py
python3 experiments/opa/compare_representations.py
python3 experiments/opa/check_conflict.py
```

Первый скрипт запускает `opa eval` для пяти входов. Второй сравнивает фиксированный Rego с данными и Rego, сгенерированный из тех же правил, на шести входах. Третий проверяет пересечение условий двух рядов. Тестовые входы и ожидаемые результаты описаны в [фикстурах PBAC](opa/README.md).

Пробный Go HTTP клиент можно запустить против отдельного локального OPA сервера:

```sh
docker run --rm -d --name rebac-opa-pbac-http-spike -p 127.0.0.1:18181:8181 --mount type=bind,src="$PWD/experiments/opa",dst=/work,readonly openpolicyagent/opa:1.20.2 run --server --addr 0.0.0.0:8181 /work/policy.rego /work/data.json
go run ./experiments/opa/go_http_spike -base http://127.0.0.1:18181
docker stop rebac-opa-pbac-http-spike
```

Опыт проверяет HTTP-интеграцию. В текущем маршрутизаторе OPA работает как [встроенная Go-библиотека](../internal/pbac).
