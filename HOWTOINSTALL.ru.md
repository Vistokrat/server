# Установка и проверка сервера Vistokrat

[English](HOWTOINSTALL.md) · **Русский**

Выберите один вариант. Для проверки обработчиков хватает Go. Для партии нужны Go и движок Rust либо готовый контейнер. Для сервера без телефона используйте инструкции до раздела «Клиент».

## 1. Автономная проверка

Клонируйте репозиторий в пустую рабочую папку. Если у вас уже есть локальная копия сервера, начните с команды `cd server`.

```bash
git clone https://github.com/Vistokrat/server.git server
cd server
go version
go vet ./...
go build ./cmd/table
go test -count=1 -v -timeout 30s -run '^(TestPauseMajority|TestStandaloneAdmissionRejectsMissingEngine)$' ./...
cd ..
```

Версия Go в CI — 1.27.5. В выводе должны присутствовать оба теста с результатом `PASS`. Второй открывает локальный HTTP-сервер на временном порту и проверяет, что без движка создание комнаты отклонено до её регистрации. Интеграционные тесты используют настоящий `room` и дополнительно проверяют, что при потере движка между созданием и входом последнее место остаётся свободным.

## 2. Docker на Linux x86_64

Нужны Git, Docker Engine 28 или новее с Compose v2 и поддержкой `--wait`, Python 3 и свободный порт 18655. Выполняйте команды из общей папки, где уже есть `server/`. При первой сборке нужен доступ к базовым образам, пакетам Debian и библиотекам Cargo.

```bash
git clone --branch "$(cat server/engine.rev)" --depth 1 https://github.com/Vistokrat/engine.git engine
docker compose -p vistokrat -f server/compose.yaml build table
docker compose -p vistokrat -f server/compose.yaml up -d --no-build --pull never --wait
docker compose -p vistokrat -f server/compose.yaml ps -a
python3 server/lab_check.py --project vistokrat
```

Сборка запускает `go vet` и полные тесты на Linux с настоящим Rust. Процесс `identity` создаёт сертификат один раз и штатно завершается с кодом 0. `table` и `gateway` остаются активны. Проверка должна вывести `127.0.0.1:18655`, `table_network: none` и отказы при неверном сертификате и запросе без сессии.

Если движок уже клонирован, сравните `git -C engine describe --tags --exact-match` с `server/engine.rev` и проверьте `git -C engine status --short`. Для сборки другой версии лучше сделать отдельную рабочую копию. Docker и `run.ps1` сверяют имя и версию пакета Rust с ожидаемыми значениями перед компиляцией. Эта проверка не подтверждает чистоту рабочей копии или идентификатор коммита.

### Готовый образ из GitHub Actions

При наличии артефакта `vistokrat-server-linux-amd64` распакуйте его в подкаталог `image/` рядом с `server/`. Сверьте `image/server.commit` с `git -C server rev-parse HEAD`, чтобы использовать соответствующий Compose. Вместо клонирования движка и команды `build` выполните следующие команды, затем продолжите с `up` и `lab_check.py` выше.

```bash
(cd image && sha256sum -c SHA256SUMS && docker image load -i vistokrat-linux-amd64.tar.gz)
```

Имя проекта `-p vistokrat` задаёт ожидаемую метку образа `vistokrat-table:local` и том сертификата. Старый архив `Preferans-Linux-Docker.zip` использует другое имя проекта. Для него см. [отдельный сценарий](LINUX.ru.md).

### Журналы и остановка

```bash
docker compose -p vistokrat -f server/compose.yaml logs --tail 60 table gateway
docker compose -p vistokrat -f server/compose.yaml down
```

Остановка прерывает тестовые партии. Обычный `down` сохраняет сертификат и том профилей, подключённый в `/players`. Параметр `-v` удалит профили и статистику, потребуется пересборка клиентов с новым сертификатом. Делайте копию `players-v1.json` только при остановленном столе. Храните этот файл в закрытом доступе.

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

Консольные скрипты используют сетевой транспорт Dart с тестовыми данными о сборке. Они проверяют приложение `0.1.15`, оба совместимых движка и отказ при недопустимой версии правил без запуска нативного клиента Android. Для проверки разных движков установите на два эмулятора сборки с `0.1.0` и `0.1.1` с сертификатом одного сервера. Для старого движка ожидается рекомендация обновиться. Сверьте счёт после сдачи, перезапустите приложение гостя и вернитесь за стол с того же устройства. Прежняя сборка `/v1` должна получить отказ, оставив место свободным.

Этот раздел нужен только для проверки мобильного протокола и игры с телефона. Разместите рядом `mobile/` совместимой версии из [ICD](ICD.ru.md). Проверки Dart из `server/checks/` импортируют `../../mobile/lib/online_api.dart`. Для сборки APK нужны Python 3.11 или новее и инструменты по инструкции клиента. Оба сценария вызывают `mobile/tool/build_local.py`, который читает версию и номер сборки из `mobile/pubspec.yaml`. В Windows необязательный параметр `-BuildNumber` позволяет заменить номер только для этой тестовой сборки.

- **Docker.** На свежем сервере с Dart SDK выполните `python3 server/lab_check.py --project vistokrat --dart`. Для сборки APK с публичным сертификатом Docker выполните `python3 server/lab_check.py --project vistokrat --apk`. Результат появится в `mobile/build/local-apks/`.
- **Windows без Docker.** Выполните `pwsh -NoProfile -File .\server\build-client.ps1`. APK появятся в `..\.runtime\pref-online\build`. Пока работает Windows-сервер, можно проверить клиент отдельно.

```powershell
$root = (Get-Content ..\.runtime\pref-go\online-public.json -Raw | ConvertFrom-Json).PREF_ONLINE_ROOT
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_client.dart
```

Сертификаты Windows и Docker различаются. После смены хоста или корневого сертификата соберите клиент заново. Не переносите закрытый ключ или файл идентификации. В Windows закрытый ключ защищён DPAPI текущей учётной записи. Обычная сборка без переключателя `PREF_LOCAL_ONLINE` не получает сетевое разрешение из тестового манифеста.

Установите APK нужной архитектуры на каждое тестовое устройство. Для примера ниже подставьте серийный номер из `adb devices` и путь к вашей сборке.

```bash
adb -s emulator-5586 install -r /path/to/app-local-x86_64-release.apk
adb -s emulator-5586 reverse tcp:18655 tcp:18655
```

В приложении выберите «Играть онлайн». На одном устройстве создайте комнату, на остальных введите все шесть цифр кода. Перед остановкой стенда снимите проброс с каждого устройства командой `adb -s emulator-5586 reverse --remove tcp:18655`.

## 5. Ручная сборка в GitHub

Для сборки образа выберите `Actions → Server → Run workflow` и основную ветку. Задание получит открытый репозиторий `engine` той же организации по тегу из `engine.rev`. Отдельный ключ доступа не требуется.

При недоступном теге или несовпадении версии пакета сборка останавливается. Успешная сборка сохраняет архив образа, контрольную сумму, версии и идентификаторы обоих коммитов на три дня. Публикация в реестр и автоматическое развёртывание отключены.
