# Установка S-UI Nodes на чистые серверы Linux

[English](install.md) | [Русский](install.ru.md)

<!-- navigation -->
[Начало](../README.ru.md) · [Документация](index.ru.md)
<!-- /navigation -->

<!-- contents -->
**Содержание**

- [1. Подготовка машин](#topic-1)
- [2А. Сборка из исходников](#topic-2)
- [2Б. Установка из пакета Preview](#topic-3)
- [3. Проверка перед установкой](#topic-4)
- [4. Защита панели до первого входа](#topic-5)
- [5. Выбор подключения](#topic-6)
- [6. Проверка первой подписки](#topic-7)
<!-- /contents -->

Инструкция рассчитана на чистый сервер Debian 13 amd64 с Bash и systemd. Версия панели — S-UI 1.7.2, версия ядра — sing-box 1.14.12. Для сборки из исходников выберите **2А**, для пакета Preview — **2Б**. В оба пакета входят веб-интерфейс и агенты нод.

Если панель уже установлена, начните с [резервного копирования и восстановления](operations.ru.md). Сохраняйте доступ к консоли сервера, пока не проверите вход в панель.
<a id="topic-1"></a>

## 1. Подготовка машин

Оставьте место для исходников, кеша сборки, двух распакованных пакетов, базы SQLite с журналом WAL и резервной копии. Дополнительный сервер понадобится только для ноды. [Список платформ](native-operations.ru.md) поможет выбрать пакет для другой системы.

| Сервер | Исполнитель и каталог | Сетевые требования |
|---|---|---|
| Сборка | Обычная учётная запись, новый закрытый каталог | HTTPS к GitHub, npm, источникам модулей Go и поставщикам инструментов |
| Панель | root, `/usr/local/s-ui` | TCP 2095 из административной сети, TCP 2096 с клиентских устройств. Для нод нужен исходящий доступ по SSH |
| Нода | root или установщик с неинтерактивным sudo, доверенная консоль | SSH от панели, выбранные порты TCP/UDP от клиентов. TCP 80 нужен только для HTTP-01 или сайта, если они используются |

До запуска ограничьте доступ к обоим портам, в том числе по IPv6. Замените `panel.example.test` и `sub.example.test` своими доменами. Проверьте записи A и AAAA, подготовьте для каждого имени доверенную цепочку сертификатов и ключ. Проверьте часы сервера. Для ноды в примере используются отдельный домен `edge.example.test` и сертификат.

Выполните от root из `/` на машинах сборки и панели. Проверьте список пакетов до подтверждения. На общей машине сохраните пакеты, от которых зависят другие службы. Если целевой путь, служба или порт заняты, остановитесь и выясните, кто их использует.

```bash
cd /
apt-get update
apt-get install ca-certificates curl git build-essential python3 xz-utils unzip jq sqlite3 openssl iproute2
uname -m
systemctl --version
df -h /usr/local /var
ss -lntup
getent ahosts panel.example.test
getent ahosts sub.example.test
```

<a id="topic-2"></a>

## 2А. Сборка из исходников

Установите Go 1.27.5 и Node.js 26 из доверенных источников. На машине для сборки откройте пустой каталог от имени обычного пользователя. Скопируйте полный хеш выбранного коммита из [репозитория панели](https://github.com/serbo26-lab/s-ui-node/commits/main/). Из него скрипт возьмёт версию интерфейса. Если подмодуль и настройки сканера указывают на разные коммиты, сборка остановится.

```bash
set -euo pipefail
umask 077
node -v
go version
read -r -p 'Panel commit: ' backend
[[ $backend =~ ^[0-9a-f]{40}$ ]]
git clone --no-checkout https://github.com/serbo26-lab/s-ui-node.git panel
cd panel
git switch --detach "$backend"
git submodule update --init --recursive
pin=$(git rev-parse HEAD:frontend)
test "$(git rev-parse HEAD)" = "$backend"
test "$(git -C frontend rev-parse HEAD)" = "$pin"
grep -Fx "ARG FRONTEND_REF=$pin" .oss-scanner/Dockerfile
test -z "$(git status --porcelain)"
printf 'backend=%s\nfrontend=%s\n' "$backend" "$pin"
go mod download
go mod verify
(cd frontend && npm ci --ignore-scripts && npm run build)
mkdir -p web/html
cp -R frontend/dist/. web/html/
. ./build-tags.sh
mkdir s-ui
tags=$(tags_for test) || exit 1
flags=$(ldflags_for test) || exit 1
CGO_ENABLED=1 go build -mod=readonly -tags "$tags" \
  -ldflags "$flags" -o s-ui/sui main.go
sh ./build-node-agents.sh s-ui/agents
GITHUB_SHA="$backend" FRONTEND_SHA="$pin" \
  python3 .github/scripts/release_archive.py pack linux-amd64
sha256sum s-ui-linux-amd64.tar.gz
```

Профиль `test` использует системные библиотеки и собирает панель без исходящего подключения Naive. Для запуска нужна совместимая система. Статическую сборку с Naive можно получить через [Preview](../.github/workflows/preview.yml). Запишите оба хеша коммитов, версии инструментов и контрольную сумму архива. Перенесите архив и файл `.sha256` в новый закрытый каталог на сервере панели. Передайте ожидаемую сумму и хеши коммитов по отдельному доверенному каналу. Перейдите к шагу 3.

Если npm отклоняет файл фиксации версий или недоступна закреплённая замена модуля, проверьте доступ к сети и точные коммиты, включая модуль Go из `replace`. Не пересоздавайте файлы фиксации, не подменяйте подмодуль и не убирайте теги сборки. После сохранения диагностики можно убрать только каталог неудавшейся сборки.

<a id="topic-3"></a>

## 2Б. Установка из пакета Preview

В [истории Preview](https://github.com/serbo26-lab/s-ui-node/actions/workflows/preview.yml) выберите успешную сборку проверенного коммита. Запишите хеш коммита панели, ревизию подмодуля `frontend` и полученную из доверенного источника сумму SHA-256 архива tar.gz. Для сборки из PR проверьте, какую ревизию использовал процесс сборки. Одного номера запуска недостаточно.

Скачайте артефакт `s-ui-linux-amd64` и распакуйте ZIP в пустой закрытый каталог. В нём должны быть `s-ui-linux-amd64.tar.gz` и `s-ui-linux-amd64.tar.gz.sha256`. Если срок хранения истёк или происхождение пакета проверить не удалось, соберите панель из исходников.

<a id="topic-4"></a>

## 3. Проверка перед установкой

На сервере панели откройте каталог с архивом от имени root. Сверьте архив с суммой, которую получили отдельно. Файл из самого пакета позволяет выявить только случайное повреждение. Перед распаковкой просмотрите [состав пакета](native-operations.ru.md). При наличии посторонних файлов, ссылок или путей за пределами `s-ui/` остановитесь.

```bash
set -euo pipefail
umask 077
test ! -e s-ui && test ! -L s-ui || exit 1
read -r -p 'Archive SHA-256: ' expected
[[ $expected =~ ^[0-9a-f]{64}$ ]]
printf '%s  %s\n' "$expected" s-ui-linux-amd64.tar.gz | sha256sum --strict -c -
sha256sum --strict -c s-ui-linux-amd64.tar.gz.sha256
tar -tvzf s-ui-linux-amd64.tar.gz
```
Введите записанные ранее хеши коммитов. Проверьте версию в выводе `sui -v`. Команда `verify-agents` должна завершиться без ошибок.
```bash
tar --no-same-owner -xzf s-ui-linux-amd64.tar.gz
(cd s-ui && sha256sum --strict -c SHA256SUMS && cat SOURCE.txt)
read -r -p 'Panel commit: ' backend
read -r -p 'Frontend commit: ' frontend
[[ $backend =~ ^[0-9a-f]{40}$ && $frontend =~ ^[0-9a-f]{40}$ ]]
grep -Fx "backend=$backend" s-ui/SOURCE.txt
grep -Fx "frontend=$frontend" s-ui/SOURCE.txt
grep -Fx 'sing_box=v1.14.12' s-ui/SOURCE.txt
grep -Fx 'platform=linux-amd64' s-ui/SOURCE.txt
./s-ui/sui -v
./s-ui/sui verify-agents
```

<a id="topic-5"></a>

## 4. Защита панели до первого входа

Продолжайте от root в каталоге передачи. Поместите туда выданные центром сертификации цепочки и ключи в формате PEM под именами `panel.pem`, `panel.key`, `sub.pem` и `sub.key`. В закрытой консоли проверьте имена, сроки действия, полноту цепочек и соответствие открытых ключей. Согласованно замените `panel.example.test`, `sub.example.test`, `operator`, порты и пути. Используйте уникальный случайный пароль из менеджера паролей. Отключите трассировку команд и запись сеанса. Откройте новый Bash без настройки `SUI_DB_FOLDER`.

> Если панель уже установлена, остановитесь. При создании базы появляется стандартная учётная запись администратора. Смените данные для входа и проверьте оба сертификата до запуска службы. Служба из пакета работает от root.

```bash
set -euo pipefail
set +x
umask 077
if printenv SUI_DB_FOLDER >/dev/null; then exit 1; fi
for dest in /usr/local/s-ui /etc/s-ui-tls /etc/systemd/system/s-ui.service /usr/bin/s-ui; do
  test ! -e "$dest" && test ! -L "$dest" || exit 1
done
load_state=$(systemctl show -p LoadState --value s-ui.service) || exit 1
test "$load_state" = not-found || exit 1
for name in panel sub; do
  openssl x509 -in "$name.pem" -noout -checkend 86400
  openssl x509 -in "$name.pem" -noout -checkhost "$name.example.test"
  cert_pub=$(openssl x509 -in "$name.pem" -pubkey -noout) || exit 1
  key_pub=$(openssl pkey -in "$name.key" -pubout) || exit 1
  test -n "$cert_pub" && test "$cert_pub" = "$key_pub" || exit 1
done
```

Перед продолжением убедитесь, что для каждого сертификата выдано сообщение о совпадении имени.

```bash
install -d -m 0700 /etc/s-ui-tls /usr/local/s-ui
install -m 0600 panel.pem panel.key sub.pem sub.key /etc/s-ui-tls/
cp -a s-ui/. /usr/local/s-ui/
install -m 0755 s-ui/s-ui.sh /usr/bin/s-ui
install -m 0644 s-ui/s-ui.service /etc/systemd/system/s-ui.service
cd /usr/local/s-ui
sha256sum --strict -c SHA256SUMS
./sui verify-agents
read -r -s -p 'New password: ' pass
printf '\n'
printf '%s\n' "$pass" | ./sui admin -username operator -password-stdin
unset pass
./sui setting -domain panel.example.test -port 2095 -path /app/ \
  -certFile /etc/s-ui-tls/panel.pem -keyFile /etc/s-ui-tls/panel.key \
  -subPort 2096 -subPath /sub/
systemctl daemon-reload
```

Служба работает в режиме `Type=simple`. Команда запуска может завершиться раньше открытия веб-порта. Ниже на ожидание отведено 90 секунд плюс последняя ограниченная по времени проверка. Команда CLI проверяет только TCP. Отдельный запрос HTTPS требует доверенного сертификата, правильного хоста, порта и пути, ответа HTTP 200 и HTML именно этой панели. Замените адрес примера. При ошибке оставьте доступ закрытым и изучите диагностику в закрытой консоли. Повторите после изменения слушателя.

```bash
set -euo pipefail
systemctl start s-ui
(
  set -euo pipefail
  umask 077
  page=$(mktemp)
  trap 'rm -f -- "$page"' EXIT
  deadline=$((SECONDS + 90))
  while (( SECONDS < deadline )); do
    systemctl is-active --quiet s-ui || break
    if timeout 6 /usr/local/s-ui/sui healthcheck &&
       status=$(curl --proto '=https' --connect-timeout 3 --max-time 6 \
         -fsS -o "$page" -w '%{http_code}' https://panel.example.test:2095/app/login) &&
       test "$status" = 200 && grep -Fq 'id="app"' "$page" &&
       grep -Fq 'S-UI Nodes' "$page" && systemctl is-active --quiet s-ui; then
      exit 0
    fi
    sleep 2
  done
  systemctl status s-ui --no-pager >&2 || true
  journalctl -u s-ui -n 50 --no-pager >&2 || true
  exit 1
)
```

Ожидаются `reset admin credentials success`, правильные настройки, активная служба и страница входа с доверенным сертификатом. Если запуск не удался, оставьте публичный доступ закрытым, остановите службу, изучите `journalctl -u s-ui -n 50 --no-pager` в закрытой консоли и исправьте пути или конфликт портов. Часть настроек могла сохраниться. Чтобы отменить установку, остановите службу, отключите автозапуск, изолируйте только что установленные файлы и перечитайте конфигурацию systemd. Сохраните ключи и данные, если уже выдавали доступ.

1. Из административной сети откройте `https://panel.example.test:2095/app/`. Введите только что заданные имя и пароль. При несовпадении имени хоста возможен ответ 403. Не отключайте проверку сертификатов. В **Настройки → Интерфейс** проверьте **URI панели**, часовой пояс и доверенные прокси. Доверяйте только адресам ваших прокси.
2. В **Настройки → Подписка** задайте **Домен** `sub.example.test`, **Путь к SSL сертификату** `/etc/s-ui-tls/sub.pem`, **Путь к SSL ключу** `/etc/s-ui-tls/sub.key` и **URI подписки** `https://sub.example.test:2096/sub/`. Сохраните, примените перезапуск и снова войдите. URL должен заканчиваться косой чертой. Пути относятся к машине панели. Указание URL само по себе не настраивает TLS.
3. С машины панели проверьте цепочку и имя хоста. Только после этого откройте этот порт подписчикам. Включите автозапуск после успешной проверки. Заранее продлевайте оба сертификата и повторяйте проверку обоих портов после перезапуска.

```bash
openssl s_client -connect sub.example.test:2096 -servername sub.example.test \
  -verify_hostname sub.example.test -verify_return_error -brief </dev/null
systemctl enable s-ui
```

<a id="topic-6"></a>

## 5. Выбор подключения

Для работы на одном сервере [добавьте локальное входящее подключение](administration.ru.md#topic-3) и перейдите к шагу 6. Если подключение будет на отдельном сервере, настройте ноду по инструкции ниже.

На чистой ноде Debian 13 зайдите через доверенную консоль провайдера от root в `/`. Ограничьте SSH сетями управления. Для первичной установки потребуется разрешённый вход по паролю от root или пользователя с `sudo -n`. Если политика запрещает такой вход, остановитесь и согласуйте способ подготовки ноды. Не ослабляйте общую политику SSH. Проверьте, что выбранный порт, например TCP 8443, свободен.

```bash
cd /
apt-get update
apt-get install openssh-server python3 ca-certificates iproute2
systemctl is-active ssh
systemctl --version
uname -m
python3 --version
ss -lntup
for key in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf "$key" -E sha256; done
```

1. Откройте **Ноды → Шаблоны входящих → Добавить шаблон входящего**. Включите VLESS с уникальным тегом. Выберите **Указать вручную** для порта, установите TCP 8443, включите обычный TLS с сертификатом ноды, источником имени сервера укажите **Домен ноды**. Проверьте обе стороны подключения и сохраните. Отдельная служба sing-box не требуется.
2. В **Ноды → Добавить ноду** заполните имя, IP, порт и пользователя SSH. Выберите этот шаблон. В появившихся полях выберите **Вручную** для DNS и **Сертификат и ключ PEM** для `edge.example.test`. Вставьте цепочку и соответствующий ключ в защищённой сессии. Заполните пароль SSH и нажмите **Установить ноду**. До подтверждения передачи пароля сверьте алгоритм и отпечаток ключа с независимой консолью. При несовпадении отмените установку. Дождитесь [завершения настройки](nodes-quickstart.ru.md), проверьте сертификат и применённую ревизию. При конфликте переопределите порт на этой ноде. Откройте согласованный порт у провайдера для клиентов. Если начать без шаблонов, эта форма не предложит настройки домена и сертификата.
3. На вкладке **Клиенты** ноды назначьте группу `LabBasic`. Проверьте написание и число сохранённых групп. Если установка прервалась, проверьте последний завершённый этап до повтора. Для отмены снимите это назначение и отключите тестовое подключение. Перед выводом ноды изучите [удаление управляемой установки](nodes-maintenance.ru.md).

<a id="topic-7"></a>

## 6. Проверка первой подписки

1. Создайте включённого тестового клиента. Задайте уникальное непредсказуемое имя, будущую дату окончания и небольшую квоту. Назначьте локальное подключение или выберите группу `LabBasic` из шага 5. Для проверки наследования оставьте прямые назначения пустыми и дождитесь подтверждения доступа от ноды.
2. Откройте QR-коды клиента. [Импортируйте подписку](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.ru.md) на тестовом устройстве и обновите её. Сверьте адрес и порт сервера, подключитесь и проверьте счётчики трафика клиента.
3. Если подключения нет в списке, проверьте [формат подписки](subscriptions.ru.md), срок, квоту и состояние ноды. Дальнейшие действия описаны в [разделе диагностики](troubleshooting.ru.md).
4. Отключите тестовую учётную запись. Сохраните [полную резервную копию](operations.ru.md) и отдельно файлы TLS. Порядок продления описан в разделе [Сертификаты](certificates.ru.md).
