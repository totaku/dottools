# Сборка и проверка

[Все утилиты](../README.md)

Из `~/.tools` запустите нужную цель Make. Для сборки требуются Go 1.24 или новее и Xcode Command Line Tools. Для полного набора тестов на macOS нужны Python 3, FFmpeg, MKVToolNix, Fontconfig, WebP и стандартные шрифты Arial и Verdana. При наличии fish дополнительно проверяется автодополнение.

```fish
cd ~/.tools
brew install go python ffmpeg mkvtoolnix fontconfig webp fish
```

| Команда | Результат |
| --- | --- |
| `make build` | Три программы в `.build/`. Рабочие версии в корне остаются прежними |
| `make test` | Сборка, `go vet`, тесты manga, тесты на временных видео и проверка подсказок |
| `make install` | Сборка и тесты, затем замена трёх программ в корне |
| `make completions` | Символические ссылки в `~/.config/fish/completions/` без перезаписи чужих файлов |

Версию задаёт переменная `VERSION` в [Makefile](../Makefile). Для разовой сборки можно указать `make build VERSION=1.0.1`. Дата берётся из системного календаря при сборке. Проверьте результат командой `.build/conv --version`.

## Исходники и тесты

У [conv](../src/conv/), [manga](../src/manga/) и [video_extractor](../src/video_extractor/) свои пакеты. [Общий код](../src/internal/cli/batch.go) содержит оформление вывода, версию, параметры видеопрограмм, распределение заданий и уведомления. При выводе в файл и при заданной переменной `NO_COLOR` цвет отключается.

[Сценарий](../tests/run.sh) запускает [тесты manga](../tests/manga_test.go) с временными копиями исходников. [Тесты видео](../tests/media_test.py) создают временные видео, субтитры, аудиодорожки и вложения. В процессе теста уведомления отключаются через локальную подмену `terminal-notifier`. Проверить уже установленные программы можно командой `python3 tests/media_test.py .`.

## Подсказки fish

После `make completions` откройте новую сессию fish. Наберите `conv --` и нажмите Tab. У `video_extractor --format` предлагаются `jpeg`, `png` и `webp`. Для проверки без постоянной установки выполните в fish следующие команды.

```fish
set -p fish_complete_path ~/.tools/completions
complete -C 'conv --audio'
complete -C 'video_extractor --format '
```

## Локальная история

[Список исключений](../.gitignore) оставляет за пределами Git исполняемые файлы, каталог сборки, служебные файлы и [архив](../old/). Пока локальные метаданные лежат в `.history/`, историю можно смотреть через `git --git-dir=.history log --oneline`. Однократно выполните `make git-init` в исходной папке, чтобы переименовать `.history` в `.git` и использовать обычные команды Git. При уже существующем `.git` команда остановится. Для обычного клона этот шаг не нужен.
