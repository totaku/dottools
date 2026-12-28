# Сборка и проверка

[Все утилиты](../README.md)

Сборка и тесты запускаются из `~/.tools/src`. Из любой другой папки можно вызвать `make -C ~/.tools/src install`. Для сборки требуются Go 1.24 или новее и Xcode Command Line Tools. Для полного набора тестов на macOS нужны Python 3, FFmpeg, MKVToolNix, Fontconfig, WebP и стандартные шрифты Arial и Verdana. При наличии fish дополнительно проверяется автодополнение.

```fish
cd ~/.tools/src
brew install go python ffmpeg mkvtoolnix fontconfig webp fish
```

| Команда | Результат |
| --- | --- |
| `make build` | Пять программ в `.build/`. Рабочие версии в корне остаются прежними |
| `make test` | Сборка, `go vet`, тесты manga, renamer и mediacheck, тесты на временных видео и проверка подсказок |
| `make install` | Сборка и тесты, затем замена пяти программ в корне |
| `make completions` | Символические ссылки в `~/.config/fish/completions/` без перезаписи чужих файлов |

Версию задаёт переменная `VERSION` в [Makefile](../src/Makefile). Для разовой сборки можно указать `make build VERSION=1.0.1`. Дата берётся из системного календаря при сборке. Проверьте результат командой `.build/subs --version`.

## Исходники и тесты

У [subs](../src/subs/), [manga](../src/manga/), [shot](../src/shot/), [renamer](../src/renamer/) и [mediacheck](../src/mediacheck/) свои пакеты. [Общий код](../src/internal/cli/batch.go) содержит оформление вывода, версию, параметры видеопрограмм, распределение заданий и уведомления. Общий [интерфейс терминала](../src/internal/cli/display.go) сохраняет высоту блока прогресса при смене заданий. При выводе в файл и при заданной переменной `NO_COLOR` цвет отключается.

[Сценарий](../src/tests/run.sh) запускает [тесты manga](../src/tests/manga_test.go) с временными копиями исходников. [Тесты renamer](../src/tests/renamer_test.py) проверяют план, конфликты и отмену во временных папках. [Тесты mediacheck](../src/tests/mediacheck_test.py) проверяют пропуски, дубликаты, тайминги и вложенные шрифты. [Тесты видео](../src/tests/media_test.py) создают временные видео, субтитры, аудиодорожки и вложения. В процессе теста уведомления отключаются через локальную подмену `terminal-notifier`. Проверить уже установленные программы можно командой `python3 tests/media_test.py ..`.

[Тест терминала](../src/tests/terminal_test.py) проверяет subs, manga и shot в псевдотерминале, включая постоянную высоту блока, порядок результатов и обработку ошибок. Он входит в `make test`. Для проверки установленных программ выполните `python3 tests/terminal_test.py ..` из `src/`.

## Подсказки fish

После `make completions` откройте новую сессию fish. Наберите `subs --` и нажмите Tab. У `shot --format` предлагаются `jpeg`, `png` и `webp`. Для проверки без постоянной установки выполните в fish следующие команды.

```fish
set -p fish_complete_path ~/.tools/completions
complete -C 'subs --audio'
complete -C 'shot --format '
```

## Локальная история

[Список исключений](../.gitignore) оставляет за пределами Git исполняемые файлы, каталог сборки, служебные файлы и [архив](../old/). Репозиторий находится в `~/.tools`. Обычные команды Git работают и из `src/`.
