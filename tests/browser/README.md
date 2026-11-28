# Браузерный тест кабинета

Нужны Docker с Compose v2.24.4 или новее, Go 1.24 с последним патчем или новее и Bash. Выполните команды из корня репозитория. Для каждого запуска выбирайте новое имя Compose-проекта. Тест создаёт конфигурацию и публикует её в собственных базах без открытых портов на хосте.

```bash
mkdir -p var
export ADMIN_ACCOUNTS_DIR="$(mktemp -d "$PWD/var/browser.XXXXXX")/accounts"
mkdir -m 755 "$ADMIN_ACCOUNTS_DIR"
for account in admin editor1 editor2; do
  role=editor
  if [ "$account" = admin ]; then role=admin; fi
  printf '%s' 'test-password' | go run ./cmd/cabinet-account \
    -file "$ADMIN_ACCOUNTS_DIR/accounts.json" -id "$account" -name "$account" -role "$role"
done
chmod 644 "$ADMIN_ACCOUNTS_DIR/accounts.json"

docker compose -p approval-router-browser -f compose.yaml -f compose.cabinet.yaml \
  -f tests/browser/cabinet.override.yaml --profile browser-test \
  run --build --rm browser-tests

docker compose -p approval-router-browser -f compose.yaml -f compose.cabinet.yaml \
  -f tests/browser/cabinet.override.yaml down
```

Сценарий использует каталог Atlas Commerce и выполняет действия в реальном Chromium. В выводе ожидаются строки `PASS` о сохранении правок из двух независимых PR, обработке конфликта, экспорте и проверке прав. Тестовые учётные записи предназначены для этого сценария.
