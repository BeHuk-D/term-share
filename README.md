# term-share

Терминал в браузере телефона через Cloudflare Tunnel. Настоящий PTY и поток
байтов, не видео: xterm.js на клиенте, Go на сервере, всё в одном бинарнике.

## Возможности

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
- Встроенные шрифты JetBrainsMono Nerd Font Mono и Adwaita Mono (символы,
  которых нет в JetBrains): иконки и дингбаты рендерятся как в десктопном
  терминале, без внешних CDN.
- Вход по токену, HttpOnly-сессии, rate limit на логин.
- Мобильный тулбар: Esc, Tab, липкие Ctrl/Alt, стрелки, профили сети, размер
  шрифта, выход.
- Сервер слушает только loopback; наружу — Cloudflare Tunnel.

## Android-приложение

`android/` — тонкая нативная обёртка вокруг веб-интерфейса: WebView, экран
первичной настройки, авто-вход по сохранённому токену и диалог настроек
(кнопка **App** в тулбаре терминала или на экране входа).

- при первом запуске укажите URL туннеля и, при желании, токен;
- токен хранится в `SharedPreferences` приложения и подставляется в
  `/api/login` при старте; после ручного входа в веб-форме он запоминается,
  после выхода — забывается;
- внешние ссылки открываются в браузере, навигация внутри сервера и
  `*.cloudflareaccess.com` (SSO) остаётся в WebView;
- ошибки TLS не игнорируются;
- опция «Keep the screen on» не даёт экрану гаснуть во время работы.

Сборка (нужны JDK 17+ и Android SDK с `platforms;android-35`):

```bash
cd android
./gradlew assembleDebug
```

APK: `android/app/build/outputs/apk/debug/app-debug.apk`. Release-сборка
`./gradlew assembleRelease` использует ключ из переменных окружения
`TERM_SHARE_KEYSTORE`, `TERM_SHARE_KEYSTORE_PASSWORD`, `TERM_SHARE_KEY_ALIAS`,
`TERM_SHARE_KEY_PASSWORD`; без них подписывается debug-ключом.

## CI

GitHub Actions (`.github/workflows/ci.yml`) на каждый push и pull request
запускает `go vet`, `go test -race`, собирает сервер под linux amd64/arm64 и
release APK. Оба артефакта доступны в разделе Actions. Push тега `v*`
дополнительно публикует их в GitHub Releases.

Для стабильной подписи APK задайте secrets репозитория:

- `ANDROID_KEYSTORE_BASE64` — keystore в base64 (`base64 -w0 term-share.jks`);
- `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`.

Без них CI собирает debug-подписанный APK: он устанавливается, но обновления
поверх предыдущей сборки могут требовать удаления приложения.

## Сборка

Требуется Go 1.22+.

```bash
go build -o term-share .
```

xterm.js уже завендорен в `static/vendor` — npm для сборки не нужен.

Тесты (запускают настоящий bash в PTY):

```bash
go test ./...
```

## Запуск

```bash
./term-share
```

При первом запуске токен генерируется и сохраняется в
`~/.config/term-share/token` (права 0600), а также печатается в лог.

Флаги:

- `-addr` — адрес, по умолчанию `127.0.0.1:7681`;
- `-shell` — shell, по умолчанию логин-shell из `/etc/passwd` для текущего
  UID, затем `$SHELL`, затем `/bin/bash`;
- `-token` — токен (альтернатива: переменная `TERM_SHARE_TOKEN`).

Если `-token` / `TERM_SHARE_TOKEN` не заданы, токен читается из файла или
создаётся новый.

## HTTP API

- `GET /api/sessions` — `{"sessions":[{"id":"..."}]}`;
- `POST /api/sessions` — создать сессию, `201 {"id":"..."}`;
- `DELETE /api/sessions/{id}` — закрыть сессию вместе с PTY;
- `GET /ws?session=<id>&cols=<n>&rows=<n>` — WebSocket.

Вывод терминала идёт бинарными кадрами: первый байт `1`, дальше сырые байты
PTY. Управление — JSON: `{"type":"input","data":"<base64>"}`,
`{"type":"resize","cols":...,"rows":...}`, `{"type":"net","interval":<мс>}`.

## Cloudflare Tunnel

Быстрый вариант (временный домен `*.trycloudflare.com`):

```bash
cloudflared tunnel --url http://127.0.0.1:7681
```

Откройте выданный адрес на телефоне и введите токен.

Постоянный вариант: создайте named tunnel, проксируйте hostname на порт и
запустите его:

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

Рекомендация: дополнительно закройте hostname через Cloudflare Access
(Zero Trust, бесплатный план, политика с email-OTP). Тогда даже утёкший токен
term-share не даст доступ без прохождения Access.

## Автозапуск (systemd, user unit)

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

## Шрифты

- `static/fonts/jetbrains-mono-nerd-mono.woff2` — сабсет JetBrainsMono Nerd
  Font Mono;
- `static/fonts/term-share-symbols.woff2` — только символы, которых нет в
  JetBrains, из Adwaita Mono (одинаковая ширина 600/1000).

Оба шрифта распространяются по SIL OFL 1.1, тексты лицензий лежат рядом в
`static/fonts/`. Сабсет собран `pyftsubset` и `woff2_compress`.

## Обновление xterm.js

```bash
npm pack @xterm/xterm @xterm/addon-fit
```

Из архивов нужны `lib/xterm.js`, `css/xterm.css`, `lib/addon-fit.js`; положите
их в `static/vendor/` вместе с лицензиями.

Текущая версия: @xterm/xterm 6.0.0, @xterm/addon-fit 0.11.0 (MIT).
