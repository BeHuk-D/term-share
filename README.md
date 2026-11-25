# term-share

Терминал в браузере. Полноценный shell на телефоне, планшете или любом другом
устройстве: настоящий PTY и поток байтов по WebSocket, а не видео. Сервер —
один Go-бинарник со встроенным веб-интерфейсом; для телефона есть нативное
Android-приложение.

[![CI](https://github.com/BeHuk-D/term-share/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/BeHuk-D/term-share/actions/workflows/ci.yml)
[Releases](https://github.com/BeHuk-D/term-share/releases) ·
[Issues](https://github.com/BeHuk-D/term-share/issues)

## Возможности

- Настоящий терминал: PTY на сервере, xterm.js в браузере, поток сырых байтов
  по WebSocket.
- Несколько вкладок, в каждой свой shell; порядок вкладок сохраняется.
- Сессия переживает обрыв связи и перезагрузку страницы: сервер держит PTY и
  буфер вывода (256 КиБ), при переподключении клиент получает ту же картину.
- Авто-переподключение клиента и авто-рестарт shell после `exit`.
- Профили сети Slow / Normal / Fast: сервер склеивает вывод и отдаёт его не
  чаще чем раз в 100 / 16 / 8 мс — от ~10 до ~125 обновлений в секунду.
- Свайпы по экрану листают скроллбэк, а в приложениях с mouse-режимом (vim,
  tmux, Claude Code и т.п.) работают как колесо мыши.
- Ленивый запуск shell: PTY создаётся при первом подключении с реальными
  `cols`/`rows` устройства, поэтому приветствие shell не обрезается.
- Мобильный тулбар: Esc, Tab, липкие Ctrl/Alt, стрелки, профили сети, размер
  шрифта, выход.
- Встроенные шрифты JetBrainsMono Nerd Font Mono и Adwaita Mono: иконки и
  дингбаты рендерятся без внешних CDN.
- Вход по токену, HttpOnly-сессии, rate limit на логин.

## Требования

- Сервер: Linux amd64/arm64 (готовый бинарник) либо Go 1.22+ для сборки из
  исходников.
- Клиент: современный браузер. Android-приложению нужен Android 8.0+.

## Установка

Готовые сборки лежат в [Releases](https://github.com/BeHuk-D/term-share/releases):
`term-share-linux-amd64`, `term-share-linux-arm64` и `term-share-android.apk`.

### Сервер

```bash
chmod +x term-share-linux-amd64
./term-share-linux-amd64
```

При первом запуске создаётся токен доступа; он печатается в лог и сохраняется
в `~/.config/term-share/token` (права 0600).

### Android

Установите APK из Releases и при первом запуске укажите URL сервера и токен —
приложение выполнит вход само. Токен хранится в настройках приложения; после
ручного входа в веб-форме он запоминается, после выхода — забывается.

## Запуск

По умолчанию сервер слушает `127.0.0.1:7681`. Откройте
`http://127.0.0.1:7681` и введите токен.

Чтобы работать с другого устройства, опубликуйте порт через туннель или
реверс-прокси с HTTPS, например Cloudflare Tunnel:

```bash
cloudflared tunnel --url http://127.0.0.1:7681
```

Откройте выданный адрес на телефоне. Сам сервер при этом по-прежнему доступен
только с loopback.

### Флаги

- `-addr` — адрес, по умолчанию `127.0.0.1:7681`;
- `-shell` — shell, по умолчанию логин-shell из `/etc/passwd` для текущего
  UID, затем `$SHELL`, затем `/bin/bash`;
- `-token` — токен доступа (альтернатива: переменная `TERM_SHARE_TOKEN`).

Токен берётся из `-token`, `$TERM_SHARE_TOKEN` или файла
`~/.config/term-share/token`; если ничего не задано, создаётся новый.

## Использование

- Кнопка `+` создаёт вкладку, `×` закрывает её вместе с shell.
- Тулбар: Esc, Tab, Ctrl и Alt (липкие — действуют на следующую клавишу),
  стрелки, профили сети, размер шрифта, выход.
- Свайп вверх/вниз листает скроллбэк; если приложение включило mouse-режим,
  свайп отправляет ему события колеса мыши.
- Профиль сети выбирается по качеству канала: Slow для слабого мобильного
  интернета, Fast для хорошего. Выбор запоминается в браузере.

## HTTP API

- `GET /api/sessions` — `{"sessions":[{"id":"..."}]}`;
- `POST /api/sessions` — создать сессию, `201 {"id":"..."}`;
- `DELETE /api/sessions/{id}` — закрыть сессию вместе с PTY;
- `GET /ws?session=<id>&cols=<n>&rows=<n>` — WebSocket.

Вывод терминала идёт бинарными кадрами: первый байт `1`, дальше сырые байты
PTY. Управление — JSON: `{"type":"input","data":"<base64>"}`,
`{"type":"resize","cols":...,"rows":...}`, `{"type":"net","interval":<мс>}`.

## Устройство

Один Go-бинарник со встроенным фронтендом (`//go:embed static`). Сервер держит
сессии в памяти: PTY, буфер вывода и подписчиков WebSocket. Клиент —
xterm.js + addon-fit; вкладки и настройки хранятся в браузере.

- `main.go` — флаги, роутинг, заголовки безопасности;
- `auth.go` — токен, cookie-сессии, rate limit;
- `manager.go`, `session.go` — реестр сессий и PTY;
- `client.go` — WebSocket-клиент, буфер и склейка вывода;
- `android/` — WebView-обёртка с экраном первичной настройки.

## Безопасность

- Сервер по умолчанию слушает только `127.0.0.1`; наружу его стоит публиковать
  через туннель или реверс-прокси с HTTPS. Не используйте `-addr 0.0.0.0`, если
  не понимаете последствия.
- Токен сравнивается constant-time; после 10 неудачных попыток за 5 минут
  логин временно блокируется.
- Сессии живут в памяти (30 дней), cookie — HttpOnly, SameSite=Lax, Secure за
  HTTPS. Перезапуск сервера завершает сессии.
- CSP, `nosniff`, запрет фреймов.

Ссылка вместе с токеном даёт полный доступ к shell — не пересылайте их.

## Сборка из исходников

Сервер (Go 1.22+):

```bash
go build -o term-share .
```

xterm.js уже завендорен в `static/vendor` — npm для сборки не нужен.

Тесты (запускают настоящий bash в PTY):

```bash
go test ./...
```

Android (JDK 17+, Android SDK с `platforms;android-35`):

```bash
cd android
./gradlew assembleDebug
```

APK: `android/app/build/outputs/apk/debug/app-debug.apk`. Для release-сборки
задайте `TERM_SHARE_KEYSTORE`, `TERM_SHARE_KEYSTORE_PASSWORD`,
`TERM_SHARE_KEY_ALIAS`, `TERM_SHARE_KEY_PASSWORD`; без них APK подписывается
debug-ключом.

## Сторонние компоненты

- [@xterm/xterm](https://github.com/xtermjs/xterm.js) 6.0.0 и
  [@xterm/addon-fit](https://github.com/xtermjs/xterm.js) 0.11.0 — MIT;
- [gorilla/websocket](https://github.com/gorilla/websocket) — BSD-3-Clause,
  [creack/pty](https://github.com/creack/pty) — MIT;
- шрифты `static/fonts/jetbrains-mono-nerd-mono.woff2` и
  `static/fonts/term-share-symbols.woff2` — SIL OFL 1.1, тексты лицензий рядом
  в `static/fonts/`. Сабсет собран `pyftsubset` и `woff2_compress`.

Обновление xterm.js: возьмите `lib/xterm.js`, `css/xterm.css`,
`lib/addon-fit.js` из npm-пакетов (`npm pack @xterm/xterm @xterm/addon-fit`) и
положите в `static/vendor/` вместе с лицензиями.
