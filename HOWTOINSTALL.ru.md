# Установка и проверка сервера Vistokrat

[English](HOWTOINSTALL.md) · **Русский**

Выберите один вариант. Для проверки обработчиков хватает Go. Для партии нужны Go и движок Rust либо готовый контейнер. Для сервера без телефона используйте инструкции до раздела «Клиент».

### Обновление и откат

Для [сервера `v0.3.0`](https://github.com/Vistokrat/server/releases/tag/v0.3.0) используйте движок `v0.1.1+2`. Для игры на этом сервере нужен отдельный APK `0.1.16+33` с публичным сертификатом стенда. До обновления дождитесь записи результатов всех завершённых партий. Если сервер сообщает об ошибке сохранения, проверьте доступ к `TABLE_DATA` и дождитесь успешной повторной записи.

1. Завершите партии, остановите только этот сервер и сохраните закрытую копию всей папки `TABLE_DATA`. Включите `players-v1.json`, `pending-results-v1.json` и `contacts-v1.json`, если они есть. Сохраните имя проекта Compose и том с сертификатом. Не копируйте закрытые ключи в исходники.
2. Сначала запустите новый сервер. Проверьте `table version` и войдите с локальных сборок `0.1.15+32` и `0.1.16+33` с одним публичным сертификатом. У каждого клиента свой `engine.rev`. До изменения настроек проверьте прежний профиль. При другой подписи используйте отдельное тестовое устройство.
3. Для отката остановите новую сборку, сохраните её данные отдельно и используйте отдельную копию сервера `v0.2.1` с движком `v0.1.1+2`, тестовым клиентом `0.1.15+32` и копией данных до обновления. Сохраните прежний сертификат. Старый сервер не поддерживает социальные функции и отклоняет `0.1.16`. В старом снимке нет позднейших изменений. Комнаты и переписка не переживают перезапуск.

## 1. Автономная проверка

Начните в пустой папке. Если уже есть каталог `server/` из тега `v0.3.0`, пропустите клонирование. Для запуска готового образа после клонирования перейдите к [инструкции для Docker](LINUX.ru.md).

```bash
git clone --branch v0.3.0 --depth 1 https://github.com/Vistokrat/server.git server
cd server
go version
go run ./cmd/table version
go vet ./...
go build ./cmd/table
go test -count=1 -v -timeout 30s -run '^(TestPauseMajority|TestStandaloneAdmissionRejectsMissingEngine)$' ./...
cd ..
```

Версия Go в CI — 1.27.5. В выводе должны присутствовать оба теста с результатом `PASS`. Второй открывает локальный HTTP-сервер на временном порту и проверяет, что без движка создание комнаты отклонено до её регистрации. Интеграционные тесты используют настоящий `room` и дополнительно проверяют, что при потере движка между созданием и входом последнее место остаётся свободным.

Для отдельной проверки совместимости добавьте SDK Dart в PATH и разместите соответствующий `mobile/` рядом с `server/`. Порт `127.0.0.1:18655` должен быть свободен. Команда запускает временный HTTPS-сервер и проверяет сетевой клиент Dart на несовместимых версиях, повреждённом ответе и корректных запросах. Если порт занят, проверка останавливается.

```bash
(cd server && go run ./checks/preflight)
```

## 2. Docker на Linux x86_64

Нужны Git, Docker Engine 28 или новее с Compose v2 и поддержкой `--wait`, Python 3 и свободный порт 18655. Выполняйте команды из общей папки, где уже есть `server/`. При первой сборке нужен доступ к базовым образам, пакетам Debian и библиотекам Cargo.

```bash
git clone --branch "$(cat server/engine.rev)" --depth 1 https://github.com/Vistokrat/engine.git engine
docker compose -p vistokrat -f server/compose.yaml build table
docker compose -p vistokrat -f server/compose.yaml up -d --no-build --pull never --wait
docker compose -p vistokrat -f server/compose.yaml ps -a
docker compose -p vistokrat -f server/compose.yaml exec -T table /usr/local/bin/table version
python3 server/lab_check.py --project vistokrat
```

Сборка запускает `go vet` и полные тесты на Linux с настоящим Rust. Процесс `identity` создаёт сертификат один раз и штатно завершается с кодом 0. `table` и `gateway` остаются активны. Проверка должна вывести `127.0.0.1:18655`, `table_network: none` и отказы при неверном сертификате и запросе без сессии.

Если движок уже клонирован, сравните `git -C engine describe --tags --exact-match` с `server/engine.rev` и проверьте `git -C engine status --short`. Для сборки другой версии лучше сделать отдельную рабочую копию. Docker и `run.ps1` сверяют имя и версию пакета Rust с ожидаемыми значениями перед компиляцией. Эта проверка не подтверждает чистоту рабочей копии или идентификатор коммита.

### Готовый образ

Скачайте `vistokrat-linux-amd64.tar.gz` и `SHA256SUMS` из [выпуска `v0.3.0`](https://github.com/Vistokrat/server/releases/tag/v0.3.0) в папку `image/` рядом с `server/`. Если используете артефакт ручной сборки `vistokrat-server-linux-amd64`, распакуйте его туда же и сверьте `image/server.commit` с `git -C server rev-parse HEAD`. Вместо клонирования движка и команды `build` проверьте и загрузите образ.

```bash
(cd image && sha256sum -c SHA256SUMS && docker image load -i vistokrat-linux-amd64.tar.gz)
```

Продолжите с команды `up` выше и выполните проверку `lab_check.py`. Проект `-p vistokrat` использует образ `vistokrat-table:local` и сохраняет сертификат и профили между запусками.

### Журналы и остановка

```bash
docker compose -p vistokrat -f server/compose.yaml logs --tail 60 table gateway
docker compose -p vistokrat -f server/compose.yaml down
```

Обычный `down` сохраняет сертификат и том профилей в `/players`. Параметр `-v` удалит профили, статистику, связи и блокировки. Придётся пересобрать клиенты с новым сертификатом. Делайте закрытую копию всей папки только при остановленном столе. Чат живёт в памяти до 24 часов. Удаление из друзей, блокировка или перезапуск очищают его раньше. HTTPS защищает передачу. Сервер видит текст, сквозного шифрования нет.

## 3. Windows x64 без Docker

Нужны PowerShell 7, Git, Rust с набором инструментов MSVC и Visual Studio Build Tools с C++. Выполняйте команды из общей папки. В этом варианте сервер хранит локальный Go и данные стенда в `..\.runtime\pref-go`. Выберите папку с разрешением на запись и не используйте один каталог данных для параллельных стендов.

```powershell
$tag = (Get-Content .\server\engine.rev -Raw).Trim()
git clone --branch $tag --depth 1 https://github.com/Vistokrat/engine.git engine
cargo fetch --manifest-path .\engine\Cargo.toml --locked
pwsh -NoProfile -File .\server\install.ps1
pwsh -NoProfile -File .\server\run.ps1 -Mode test
pwsh -NoProfile -File .\server\run.ps1 -Mode serve
```

Пропустите клонирование, если нужный движок уже есть. Однократный `install.ps1` загружает локальный Go и проверяет SHA-256. Пропустите его при наличии `..\.runtime\pref-go\go\bin\go.exe`. Сценарий `run.ps1` использует локальный компилятор и автономный Cargo. Если Cargo не находит зависимости, повторите `cargo fetch` с подключением к сети.

В режиме `serve` журнал идёт в терминал. В другом окне PowerShell создайте пустой файл по указанному при старте пути командой `New-Item -ItemType File -Path '<путь из сообщения To stop it>'` и дождитесь завершения процесса. При аварийном завершении временная база может остаться в `..\.runtime\pref-go\sessions`. Режим `serve` хранит `players-v1.json` в `..\.runtime\pref-go\players`. При ручном запуске укажите отдельный абсолютный путь в `TABLE_DATA` для каждого процесса. Без этой настройки отдельный процесс хранит профили только в памяти.

## 4. Клиент

Публичный [APK `0.1.16+33`](https://github.com/Vistokrat/mobile/releases/tag/v0.1.16%2B33) позволяет играть без интернета и автоматически проверяет обновления на GitHub. Вы подтверждаете установку через системный установщик Android. В APK нет корневого сертификата стенда. Для «Играть онлайн» соберите отдельный тестовый APK. Если каталогов `mobile/` и `engine/` ещё нет, получите исходники из общей папки. Пропустите команду для каждого уже загруженного репозитория.

```bash
git clone --branch v0.1.16+33 --depth 1 https://github.com/Vistokrat/mobile.git mobile
git clone --branch v0.1.1+2 --depth 1 https://github.com/Vistokrat/engine.git engine
python3 -B mobile/tool/build_local.py --check-only --tag v0.1.16+33
```

Скрипты Dart читают версию приложения из соседнего `mobile/pubspec.yaml` и подставляют тестовые идентификаторы движка и правил. Для новых маршрутов используйте `0.1.16+33`. Клиент с движком `0.1.0` получит рекомендацию обновиться без запрета игры. Неподдерживаемые правила или запрос `/v1` должны оставить место свободным.

Этот раздел нужен только для проверки мобильного протокола и игры с телефона. Разместите рядом `mobile/` совместимой версии из [ICD](ICD.ru.md). Проверки Dart из `server/checks/` импортируют `../../mobile/lib/online_api.dart`. Для сборки APK нужны Python 3.11 или новее и инструменты по инструкции клиента. Оба сценария вызывают `mobile/tool/build_local.py`, который читает версию и номер сборки из `mobile/pubspec.yaml`. В Windows необязательный параметр `-BuildNumber` позволяет заменить номер только для этой тестовой сборки.

- **Docker.** На свежем сервере с Dart SDK выполните `python3 server/lab_check.py --project vistokrat --dart`. Для сборки APK с публичным сертификатом Docker выполните `python3 server/lab_check.py --project vistokrat --apk`. Результат появится в `mobile/build/local-apks/`.
- **Windows без Docker.** Выполните `pwsh -NoProfile -File .\server\build-client.ps1`. APK появятся в `..\.runtime\pref-online\build`. Пока работает Windows-сервер, можно проверить клиент отдельно.

```powershell
$root = (Get-Content ..\.runtime\pref-go\online-public.json -Raw | ConvertFrom-Json).PREF_ONLINE_ROOT
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_client.dart
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_contacts.dart
```

Для Docker запустите ту же проверку из родительской папки с публичным сертификатом работающего стола. Используйте одноразовые профили. Проверка охватывает трёх игроков, согласие на дружбу, блокировку, повторы отправки, отметки о прочтении и добор четырёх ботов за стол на шестерых.

```bash
root=$(docker compose -p vistokrat -f server/compose.yaml exec -T table /usr/local/bin/table public | python3 -c 'import json,sys; print(json.load(sys.stdin)["PREF_ONLINE_ROOT"])')
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_contacts.dart
```

Сертификаты Windows и Docker различаются. После смены хоста или корневого сертификата соберите клиент заново. Не переносите закрытый ключ или файл идентификации. В Windows закрытый ключ защищён DPAPI текущей учётной записи.

Установите APK нужной архитектуры на каждое тестовое устройство. Для примера ниже подставьте серийный номер из `adb devices` и путь к вашей сборке.

```bash
adb -s emulator-5586 install -r /path/to/app-local-x86_64-release.apk
adb -s emulator-5586 reverse tcp:18655 tcp:18655
```

В приложении выберите «Играть онлайн». На одном устройстве создайте комнату, на остальных введите все шесть цифр кода. Перед остановкой стенда снимите проброс с каждого устройства командой `adb -s emulator-5586 reverse --remove tcp:18655`.

## 5. Ручная сборка в GitHub

Для сборки образа выберите `Actions → Server → Run workflow` и основную ветку. Задание получит открытый репозиторий `engine` той же организации по тегу из `engine.rev`. Отдельный ключ доступа не требуется.

В pull request и при ручном запуске на основной ветке CI проверяет предыдущий клиент `v0.1.15+32`, общий движок `v0.1.1+2` и сборку сервера. Тесты Go используют настоящий процесс `room`. Клиент Dart проверяет отказ с чужим сертификатом, партии на 2–6 мест и возвращение за стол. Только ручной запуск на основной ветке сохраняет образ. Для проверки друзей и чата используйте клиент `0.1.16+33` из раздела 4.

При недоступном теге или несовпадении версии пакета сборка останавливается. Успешная сборка сохраняет архив образа, контрольную сумму, версии и идентификаторы обоих коммитов на три дня. Публикация в реестр и автоматическое развёртывание отключены.
