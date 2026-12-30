# Зависимость sing-quic

[English](sing-quic.md) | [Русский](sing-quic.ru.md)

<!-- navigation -->
[Начало](../README.ru.md) · [Документация](index.ru.md)
<!-- /navigation -->

Замена в `go.mod` закрепляет исправленный модуль из [ветки
`deps/sing-quic-1.14.12`](https://github.com/serbo26-lab/s-ui-node/tree/a6bf305afa49199fd2fb49a3f5ec9993d2a559e2/third_party/sing-quic).
Он основан на [`bde8d2c8158b`](https://github.com/SagerNet/sing-quic/commit/bde8d2c8158b) и
атомарно обновляет неизменяемые таблицы пользователей серверов Hysteria, Hysteria2 и TUIC.
TUIC загружает индексы UUID и паролей вместе. При обновлении пользователей слушатель и
существующие сессии сохраняют состояние.

Удаляйте директиву `replace`, когда закреплённая версия оригинала предоставит такую же
синхронизацию. Перед удалением исправления выполните регрессию живого обновления
пользователей на заменяющей версии.
