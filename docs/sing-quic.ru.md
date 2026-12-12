# Зависимость sing-quic

[English](sing-quic.md) | [Русский](sing-quic.ru.md)

Замена в `go.mod` закрепляет исправленный модуль из [ветки
`deps/sing-quic-auth`](https://github.com/serbo26-lab/s-ui-node/tree/deps/sing-quic-auth/third_party/sing-quic).
Он основан на [`6fa4bb84d0bd`](https://github.com/SagerNet/sing-quic/commit/6fa4bb84d0bd) и
атомарно обновляет неизменяемые таблицы пользователей серверов Hysteria, Hysteria2 и TUIC.
TUIC загружает индексы UUID и паролей вместе. При обновлении пользователей слушатель и
существующие сессии сохраняют состояние.

Удаляйте директиву `replace`, когда закреплённая версия оригинала предоставит такую же
синхронизацию. Перед удалением исправления выполните регрессию живого обновления
пользователей на заменяющей версии.
