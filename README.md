# term-share

Терминал в браузере телефона через Cloudflare Tunnel. Настоящий PTY и поток
байтов, а не видео: xterm.js на клиенте, Go на сервере, всё в одном бинарнике.
Есть веб-интерфейс и Android-приложение-обёртка.

[![CI](https://github.com/BeHuk-D/term-share/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/BeHuk-D/term-share/actions/workflows/ci.yml)
[Releases](https://github.com/BeHuk-D/term-share/releases) ·
[Issues](https://github.com/BeHuk-D/term-share/issues)

## Возможности

- Настоящий терминал: PTY на сервере, xterm.js в браузере, поток сырых байтов
  по WebSocket.
- Несколько вкладок, в каждой свой shell. Вкладки и их порядок сохраняются,
  серверные сессии подхватываются при загрузке страницы.
- Сессия переживает обрыв связи и перезагрузку страницы: сервер держит PTY и
  буфер вывода (256 КиБ), при переподключении клиент получает ту же картину.
- Авто-переподключение клиента, авто-рестарт shell после `exit`.
- Профили сети Slow / Normal / Fast: сервер склеивает вывод клиента и отдаёт
  его не чаще чем раз в 100 / 16 / 8 мс (замерено ~10 / 63 / 125 обновлений
  в секунду через туннель). Выбор запоминается в браузере.
- Ленивый запуск shell: PTY создаётся при первом подключении с реальными
  `cols`/`rows` телефона, поэтому fish greeting и fastfetch не обрезаются.
- Мобильный тулбар: Esc, Tab, липкие Ctrl/Alt, стрелки, профили сети, размер
  шрифта, выход.
- Встроенные шрифты JetBrainsMono Nerd Font Mono и Adwaita Mono: иконки и
  дингбаты рендерятся как в десктопном терминале, без внешних CDN.
- Вход по токену, HttpOnly-сессии, rate limit на логин. Сервер слушает только
  loopback; наружу — Cloudflare Tunnel.

## Установка

### Сервер

Скачайте бинарник из [Releases](https://github.com/BeHuk-D/term-share/releases)
(linux amd64 или arm64), сделайте исполняемым и запустите:

```bash
chmod +x term-share-linux-amd64
./term-share-linux-amd64
```

Если задать флаги нечем, токен создаётся при первом запуске, печатается в лог
и сохраняется в `~/.config/term-share/token` (права 0600).

### Android

В Releases лежит `term-share-android.apk` (Android 8.0+, release-подпись).
Установите APK, при первом запуске укажите URL туннеля и токен — приложение
само выполнит вход. После ручного входа в веб-форме токен запоминается, после
выхода — забывается.

## Запуск

```bash
./term-share
```

Флаги:

- `-addr` — адрес, по умолчанию `127.0.0.1:7681`;
- `-shell` — shell, по умолчанию логин-shell из `/etc/passwd` для текущего
  UID, затем `$SHELL`, затем `/bin/bash`;
- `-token` — токен (альтернатива: переменная `TERM_SHARE_TOKEN`).

Токен берётся из `-token`, `$TERM_SHARE_TOKEN` или файла
`~/.config/term-share/token`; если ничего не задано, создаётся новый.

### Cloudflare Tunnel

Временный домен `*.trycloudflare.com`:

```bash
cloudflared tunnel --url http://127.0.0.1:7681
```

Если в сети блокируется UDP/7844 (QUIC), добавьте `--protocol http2` — иногда
без этого туннель не поднимается.

Постоянный вариант: named tunnel и ingress на `http://127.0.0.1:7681`.

```yaml
tunnel: <tunnel-uuid>
credentials-file: /home/<user>/.cloudflared/<tunnel-uuid>.json

ingress:
  - hostname: term.example.com
    service: http://127.0.0.1:7681
  - service: http_status:404
```

```bash
cloudflared tunnel run <tunnel-name>
```

Рекомендуется дополнительно закрыть hostname через Cloudflare Access
(Zero Trust, бесплатный план, политика с email-OTP): тогда даже утёкший токен
term-share не даст доступ без прохождения Access.

### Автозапуск (systemd, user unit)

`~/.config/systemd/user/term-share.service`:

```ini
[Unit]
Description=term-share

[Service]
ExecStart=%h/path/to/term-share
Restart=on-failure

[Install]
WantedBy=default.target
```

```bash
systemctl --user enable --now term-share
```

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
xterm.js + addon-fit, вкладки и настройки хранятся в браузере.

- `main.go` — флаги, роутинг, заголовки безопасности;
- `auth.go` — токен, cookie-сессии, rate limit;
- `manager.go`, `session.go` — реестр сессий и PTY;
- `client.go` — WebSocket-клиент, буфер и склейка вывода;
- `android/` — тонкая WebView-обёртка с экраном первичной настройки.

## Безопасность

- Сервер по умолчанию слушает только `127.0.0.1`. Не используйте
  `-addr 0.0.0.0`, если не понимаете последствия.
- Токен сравнивается constant-time; после 10 неудачных попыток за 5 минут
  логин временно блокируется.
- Сессии живут в памяти (30 дней), cookie — HttpOnly, SameSite=Lax, Secure за
  HTTPS. Перезапуск сервера завершает сессии.
- CSP, `nosniff`, запрет фреймов.
- Туннель даёт HTTPS на всём пути до Cloudflare; до origin трафик идёт по
  loopback.

Ссылка вместе с токеном даёт полный доступ к shell — не пересылайте их.

## CI и релизы

GitHub Actions (`.github/workflows/ci.yml`) на каждый push и pull request
запускает `go vet`, `go test -race`, собирает сервер под linux amd64/arm64 и
release APK. На пуш тега `v*` дополнительно публикуется GitHub Release с
бинарниками и APK; release notes генерируются автоматически.

Для стабильной подписи APK в secrets репозитория заданы:

- `ANDROID_KEYSTORE_BASE64` — keystore в base64 (`base64 -w0 term-share.jks`);
- `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`.

Новая версия: `git tag -a v0.1.1 -m "term-share 0.1.1" && git push origin v0.1.1`.

## Сторонние компоненты

- [@xterm/xterm](https://github.com/xtermjs/xterm.js) 6.0.0 и
  [@xterm/addon-fit](https://github.com/xtermjs/xterm.js) 0.11.0 — MIT;
- [gorilla/websocket](https://github.com/gorilla/websocket) и
  [creack/pty](https://github.com/creack/pty) — BSD-3-Clause / MIT;
- шрифты `static/fonts/jetbrains-mono-nerd-mono.woff2` и
  `static/fonts/term-share-symbols.woff2` — SIL OFL 1.1, тексты лицензий рядом
  в `static/fonts/`. Сабсет собран `pyftsubset` и `woff2_compress`.

Обновление xterm.js: возьмите `lib/xterm.js`, `css/xterm.css`,
`lib/addon-fit.js` из npm-пакетов и положите в `static/vendor/` вместе с
лицензиями (`npm pack @xterm/xterm @xterm/addon-fit`).
