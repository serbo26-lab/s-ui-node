# Файлы Windows

[English](README.md) | [Русский](README.ru.md)

<!-- navigation -->
[Начало](https://github.com/serbo26-lab/s-ui-node/blob/main/README.ru.md) · [Документация](https://github.com/serbo26-lab/s-ui-node/blob/main/docs/index.ru.md)
<!-- /navigation -->

В ZIP входят оба README. Руководства репозитория и файлы сборки открываются на GitHub и требуют сети. Для автономной работы заранее сохраните исходники для точной ревизии панели из `SOURCE.txt`.

В каталоге находятся скрипты сборки и управления службой Windows, унаследованные от S-UI.
Удалённая установка нод поддерживает Linux; см. [установщик
нод](https://github.com/serbo26-lab/s-ui-node/blob/main/docs/node-installer.ru.md). Команды установки и обновления релиза будут добавлены
после определения способа распространения.

<a id="available-files"></a>

## Доступные файлы

- `s-ui-windows.xml`: конфигурация службы Windows.
- `install-windows.bat`: установка службы.
- `s-ui-windows.bat`: меню управления.
- `uninstall-windows.bat`: удаление службы.
- `build-windows.bat`: скрипт сборки для CMD.
- `build-windows.ps1`: скрипт сборки для PowerShell.

<a id="build-status"></a>

## Состояние скриптов сборки

Скрипты рассчитывают на структуру каталогов и параметры сборки, которые не соответствуют
текущему репозиторию. CMD-скрипт переходит в этот каталог, а затем ищет в нём подкаталог
frontend. PowerShell-скрипт использует рабочий каталог вызывающей стороны. Оба содержат
собственные списки тегов. Перед использованием проверьте скрипты; они не являются
поддерживаемой инструкцией сборки этого форка.

Windows-цели определены в workflow релизов, который использует профили `build-tags.sh`.
Требования к инструментам описаны в [руководстве для разработчиков](https://github.com/serbo26-lab/s-ui-node/blob/main/CONTRIBUTING.ru.md) и
[workflow релизов](https://github.com/serbo26-lab/s-ui-node/blob/main/.github/workflows/release.yml). Перед регистрацией службы проверьте
скрипты управления. Используйте права администратора только для операций со службой. Эти
файлы не устанавливают агенты нод на Windows.
