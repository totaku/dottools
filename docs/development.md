# Сборка и проверка

[Все утилиты](../README.md)

Команды выполняются из `~/.tools`. Для полной проверки нужны Go 1.24 или новее, Xcode Command Line Tools, Python 3, FFmpeg и MKVToolNix.

## Проверка без замены программ

```fish
cd ~/.tools
sh tests/run.sh
```

[Сценарий](../tests/run.sh) запускает [тесты manga](../tests/manga_test.go) с временными копиями исходников, проверяет обе видеопрограммы через `go vet` и собирает их во временной папке. [Тесты видео](../tests/media_test.py) создают короткий ролик, субтитры и вложение. Уведомления при проверке отключены подменой `terminal-notifier` только в окружении теста.

Для проверки уже установленных в корне видеопрограмм выполните `python3 tests/media_test.py .`.

## Обновление исполняемых файлов

После успешной проверки выполните нужную команду. Каждая заменяет соответствующую программу в корне.

```fish
go build -o conv src/conv.go src/batch.go
go build -o video_extractor src/video_extractor.go src/batch.go
env CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 CGO_CFLAGS="-O2 -g -mmacosx-version-min=13.0" CGO_LDFLAGS="-O2 -g -mmacosx-version-min=13.0" go build -trimpath -ldflags="-s -w" -o manga src/manga.go src/manga_image.go
```

[Общий код](../src/batch.go) отвечает за параллельную обработку, сводку, уведомления и коды выхода. После его изменения пересоберите обе видеопрограммы.
