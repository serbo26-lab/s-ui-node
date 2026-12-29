# S-UI Nodes · Руководства по панели и нодам

[English](index.md) | [Русский](index.ru.md)

<!-- navigation -->
[Начало](../README.ru.md)
<!-- /navigation -->

<!-- contents -->
**Содержание**

1. [Начало работы](#topic-1)
1. [Установка](#topic-2)
1. [Администратор системы](#topic-3)
1. [Администратор сервиса](#topic-4)
1. [Оператор поддержки](#topic-5)
1. [Конечный пользователь](#topic-6)
1. [Эксплуатация и обслуживание](#topic-7)
1. [Диагностика](#topic-8)
1. [API и интеграции](#topic-9)
1. [Разработчик](#topic-10)
1. [История и технические материалы](#topic-11)
<!-- /contents -->

Для чистой установки начните с архитектуры и пройдите установку всех трёх компонентов. Для действующей системы сначала создайте точку восстановления.

<a id="topic-1"></a>

## Начало работы

- [Выбор компонентов и ответственность за данные](architecture.ru.md)
- [Первый сеанс со снимками экрана](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/interface.ru.md)
- [Документация Telegram-бота](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/index.ru.md)

<a id="topic-2"></a>

## Установка

- [Чистые серверы Linux → панель со встроенным интерфейсом → первая нода → клиент → бот](install.ru.md)
- [Состав нативного пакета и репетиция установки из выпуска](native-operations.ru.md)
- [Установка бота, параметры TOML и выбор режима запуска](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/install.ru.md)

<a id="topic-3"></a>

## Администратор системы

- [Учётные записи, настройки, ядро, маршруты, сертификаты и обслуживание](administration.ru.md)
- [Справочник по нодам](nodes.ru.md)
- [Добавление ноды, смена сервера и восстановление после переустановки ОС](nodes-quickstart.ru.md)
- [Карточки нод и ход выполнения](nodes-interface.ru.md)
- [Совмещение назначений и версии шаблонов](nodes-model.ru.md)
- [Выбор управления DNS и доставки сертификатов](node-resources.ru.md)
- [Пулы адресов и ротация DNS](node-addresses.ru.md)
- [Управление сайтом ноды](nodes-website.ru.md)

<a id="topic-4"></a>

## Администратор сервиса

- [Создание клиентов, безопасный импорт и учёт расхода](client-integrity.ru.md)
- [Индивидуальные и наследуемые лимиты IP](ip-control.ru.md)
- [Регистрации и цепочки WARP-AWG](warp.ru.md)
- [Публикация правил Happ](subscriptions.ru.md#правила-happ)
- [Настройка публикации и правил Shadowrocket](shadowrocket.ru.md)
- [Группы, правила и DNS в Clash](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/clash-visual.ru.md)
- [Привязка групп к тарифам и условиям теста](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/offers.ru.md)
- [Проверка оплаты, исполнения и возвратов](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/payments.ru.md)

<a id="topic-5"></a>

## Оператор поддержки

- [Обработка обращения и проверка доставки](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/operator.ru.md)
- [Проверка профиля, ограничений и напоминаний](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/service-desk.ru.md)

<a id="topic-6"></a>

## Конечный пользователь

- [Выбор формата подписки и назначение отдельных ссылок](subscriptions.ru.md)
- [Установка и обновление правил Happ](subscriptions.ru.md#правила-happ)
- [Подключения и отдельные правила Shadowrocket](shadowrocket.ru.md)
- [Получение, подключение и продление доступа](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/customer.ru.md)
- [Безопасное обращение за помощью](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/customer-support.ru.md)

<a id="topic-7"></a>

## Эксплуатация и обслуживание

- [Копирование, репетиция, обновление, восстановление и откат](operations.ru.md)
- [Проверка совместимости с исходной S-UI](backup-compatibility.ru.md)
- [Обслуживание, обновление или удаление управляемого агента](nodes-maintenance.ru.md)
- [Согласование точки восстановления бота](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/operations.ru.md)

<a id="topic-8"></a>

## Диагностика

- [Диагностика запуска, доступа, учёта, нод и WARP](troubleshooting.ru.md)
- [Проблемы браузера и черновиков](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/troubleshooting.ru.md)
- [Поиск пропавших подписок и платежей](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/troubleshooting.ru.md)

<a id="topic-9"></a>

## API и интеграции

- [Авторизация, чтение и запись через APIV2](api.ru.md)
- [Защита записи и удаления клиентов](conditional-client-api.ru.md)
- [Операции установки нод и ограничения](node-installer.ru.md)
- [Протокол агента v2 и сохраняемые данные](node-agent.ru.md)
- [Требования интеграции с ботом](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/panel-contract.ru.md)

<a id="topic-10"></a>

## Разработчик

- [Сборка, проверки и участие в разработке](../CONTRIBUTING.ru.md)
- [Закрытое сообщение о проблеме безопасности](../SECURITY.ru.md)
- [Работа со встроенным интерфейсом](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/index.ru.md)

<a id="topic-11"></a>

## История и технические материалы

- [Источник выпусков и политика обновлений](fork-updates.ru.md)
- [Зависимость sing-quic](sing-quic.ru.md)
- [Модель угроз](../.oss-scanner/threat_model.ru.md)
- [Состав поставки Windows](../windows/README.ru.md)
