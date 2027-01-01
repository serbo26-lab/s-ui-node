# Документация S-UI Nodes

[English](index.md) | [Русский](index.ru.md)

<!-- navigation -->
[Начало](../README.ru.md)
<!-- /navigation -->

<a id="topic-1"></a>

## Знакомство с панелью

- [Как связаны панель, локальное ядро и агенты нод](architecture.ru.md)
- [Как создать первого клиента в веб-интерфейсе](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/interface.ru.md)

<a id="topic-2"></a>

## Установка

- [Установка на Linux и проверка первой подписки](install.ru.md)
- [Проверка пакета и переход с S-UI](native-operations.ru.md)
- [Перенос базы между форком и S-UI](backup-compatibility.ru.md)

<a id="topic-3"></a>

## Панель и ноды

- [Учётные записи, подключения, DNS и маршрутизация](administration.ru.md)
- [HTTPS для панели и подписок](certificates.ru.md)
- [Руководства по нодам](nodes.ru.md)
- [Подключение ноды и переустановка ОС](nodes-quickstart.ru.md)
- [Карточка ноды и ход установки](nodes-interface.ru.md)
- [Назначение нод и версии шаблонов](nodes-model.ru.md)
- [Домены и сертификаты нод](node-resources.ru.md)
- [Смена и ротация IP-адресов ноды](node-addresses.ru.md)
- [Настройка сайта на ноде](nodes-website.ru.md)

<a id="topic-4"></a>

## Клиенты и ограничения

- [Карточки клиентов, импорт и учёт трафика](client-integrity.ru.md)
- [Ограничения IP и проверка превышений](ip-control.ru.md)
- [Регистрации WARP, параметры AWG и цепочки](warp.ru.md)

<a id="topic-5"></a>

## Настройка подписок

- [Форматы подписок и быстрый импорт](subscriptions.ru.md)
- [Публикация правил Happ](subscriptions.ru.md#happ-routing)
- [Подключения и правила Shadowrocket](shadowrocket.ru.md)
- [Группы, правила и DNS в конструкторе Clash](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/clash-visual.ru.md)

<a id="topic-6"></a>

## Как пользоваться подпиской

- [Импорт по ссылке или QR-коду, обновление подключений и правил](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.ru.md)

<a id="topic-7"></a>

## Обслуживание

- [Резервная копия, обновление и откат панели](operations.ru.md)
- [Обновление агента и восстановление доступа к ноде](nodes-maintenance.ru.md)
- [Изменения версий и подготовка к обновлению](fork-updates.ru.md)

<a id="topic-8"></a>

## Диагностика

- [Запуск панели, доступ, учёт трафика, ноды и WARP](troubleshooting.ru.md)
- [Черновики и ошибки интерфейса](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/troubleshooting.ru.md)

<a id="topic-9"></a>

## API и интеграции

- [Авторизация и запросы APIV2](api.ru.md)
- [Защита от одновременных изменений клиента](conditional-client-api.ru.md)
- [Установка агента через API](node-installer.ru.md)
- [Протокол агента v2 и хранение состояния](node-agent.ru.md)

<a id="topic-10"></a>

## Разработка

- [Сборка, тесты и подготовка изменений](../CONTRIBUTING.ru.md)
- [Как сообщить об уязвимости](../SECURITY.ru.md)
- [Руководства по интерфейсу](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/index.ru.md)

<a id="topic-11"></a>

## Технические сведения

- [Зависимость sing-quic](sing-quic.ru.md)
- [Модель угроз](../.oss-scanner/threat_model.ru.md)
- [Пакеты для Windows](../windows/README.ru.md)
