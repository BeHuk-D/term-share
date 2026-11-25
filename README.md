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
- Несколько вкладок, в каждой свой shell; порядок вкладок сохраняется,
  двойной тап по названию переименовывает вкладку.
- Сессии в tmux: shell переживает перезапуск сервера, после старта вкладки
  подхватываются автоматически.
- Сессия переживает обрыв связи и перезагрузку страницы: сервер держит PTY и
  буфер вывода (256 КиБ), при переподключении клиент получает ту же картину.
- Авто-переподключение клиента и авто-рестарт shell после `exit`.
- Профили сети Slow / Normal / Fast: сервер склеивает вывод и отдаёт его не
  чаще чем раз в 100 / 16 / 8 мс — от ~10 до ~125 обновлений в секунду.
- Свайпы по экрану листают скроллбэк, а в приложениях с mouse-режимом (vim,
  tmux, Claude Code и т.п.) работают как колесо мыши.
- Поиск по скроллбэку (кнопка Find или `Ctrl+Shift+F`), кнопка возврата вниз
  и масштабирование шрифта пинчем.
- Загрузка файлов кнопкой или вставкой из буфера: файл сохраняется на сервере,
  а в терминал вставляется готовый путь в кавычках.
- Уведомления: всплывающий toast в открытой вкладке, web push в браузере и
  системные уведомления в Android-приложении.
- Тот же канал уведомлений использует Claude Code: скрипт-хук присылает
  «закончил» и «требуется разрешение» прямо на телефон.
- QR-код для входа с другого устройства: одноразовая ссылка на 5 минут без
  ввода токена.
- Ссылка на сессию только для просмотра: зритель видит терминал, но не может
  печатать; доступ отзывается одной кнопкой.
- Ленивый запуск shell: PTY создаётся при первом подключении с реальными
  `cols`/`rows` устройства, поэтому приветствие shell не обрезается.
- Мобильный тулбар: Esc, Tab, липкие Ctrl/Alt, стрелки, профили сети, размер
  шрифта, поиск, файлы, уведомления, шаринг, выход.
- Встроенные шрифты JetBrainsMono Nerd Font Mono и Adwaita Mono: иконки и
  дингбаты рендерятся без внешних CDN.
- Вход по токену, HttpOnly-сессии, rate limit на логин.

## Требования

- Сервер: Linux amd64/arm64 (готовый бинарник) либо Go 1.22+ для сборки из
  исходников. Для сохранения сессий между перезапусками нужен `tmux`; без него
  сервер работает, но сессии живут только в памяти.
- Клиент: современный браузер. Android-приложению нужен Android 8.0+.
- Web push работает в HTTPS или на `localhost`; в остальных случаях остаются
  toast и уведомления Android-приложения.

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

Приложение перехватывает события term-share и показывает их в системном
уведомлении, включая сообщения от хуков Claude Code. Выбор файла на странице
открывает системный файловый диалог.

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
- `-token` — токен доступа (альтернатива: переменная `TERM_SHARE_TOKEN`);
- `-tmux` — запускать shell внутри tmux, по умолчанию `true`; `-tmux=false`
  отключает сохранение сессий между перезапусками.

Токен берётся из `-token`, `$TERM_SHARE_TOKEN` или файла
`~/.config/term-share/token`; если ничего не задано, создаётся новый.

## Использование

- Кнопка `+` создаёт вкладку, `×` закрывает её вместе с shell.
- Двойной тап по названию вкладки — переименование; имя хранится в браузере.
- Тулбар: Esc, Tab, Ctrl и Alt (липкие — действуют на следующую клавишу),
  стрелки, профили сети, размер шрифта, выход.
- Свайп вверх/вниз листает скроллбэк; если приложение включило mouse-режим,
  свайп отправляет ему события колеса мыши.
- Пинч двумя пальцами меняет размер шрифта (9–24 pt); он запоминается.
- Кнопка Find открывает поиск по скроллбэку, стрелки переходят между
  совпадениями. Когда экран прокручен вверх, появляется кнопка возврата вниз.
- Кнопка File открывает выбор файла; файлы можно и просто вставить из буфера
  обмена. Сервер сохраняет их и вставляет в терминал путь в кавычках — дальше
  его можно передать любой команде (`cat`, `ssh`, `scp`, …).
- Кнопка Notify включает web push для этого браузера; повторное нажатие
  выключает. Пока вкладка открыта, уведомления приходят toast-сообщением.
- Кнопка Share создаёт ссылку только для просмотра и QR-код к ней. Зритель
  видит терминал в реальном времени, но не может печатать, создавать вкладки
  или загружать файлы. Кнопка Revoke отключает ссылку и уже подключённых
  зрителей.
- Кнопка Link создаёт одноразовую ссылку входа на 5 минут: откройте её или
  отсканируйте QR-код на другом устройстве, и оно войдёт без ввода токена.
- Профиль сети выбирается по качеству канала: Slow для слабого мобильного
  интернета, Fast для хорошего. Выбор запоминается в браузере.

## Уведомления из Claude Code

`scripts/claude-notify.sh` превращает события [хуков Claude
Code](https://docs.anthropic.com/en/docs/claude-code/hooks) в уведомления
term-share. Скрипт читает JSON хука из stdin, берёт токен из
`~/.config/term-share/token` (или `TERM_SHARE_TOKEN`) и отправляет
`POST /api/notify` на `http://127.0.0.1:7681` (или `TERM_SHARE_URL`).

Добавьте в `~/.claude/settings.json`:

```json
{
  "hooks": {
    "Stop": [
      {
        "hooks": [
          { "type": "command", "command": "/path/to/term-share/scripts/claude-notify.sh" }
        ]
      }
    ],
    "Notification": [
      {
        "hooks": [
          { "type": "command", "command": "/path/to/term-share/scripts/claude-notify.sh" }
        ]
      }
    ]
  }
}
```

`Stop` присылает «Finished in <проект>», `Notification` — текст запроса
(например, «Claude needs your permission to use Bash»). Скрипт всегда
завершается с кодом 0 и молчит, если сервер недоступен, поэтому на работу
Claude Code он не влияет.

Уведомления доходят до всех открытых вкладок term-share и до подписанных
браузеров через web push. Сервер должен быть перезапущен с новой версией,
чтобы в нём появился `/api/notify`.

## HTTP API

- `GET /api/session` — `{"readOnly":false}` или
  `{"readOnly":true,"session":"<id>"}`;
- `POST /api/login` — `{"token":"..."}`, `{"code":"..."}` или
  `{"share":"..."}`; успех — `204` и cookie;
- `POST /api/logout` — завершить сессию;
- `GET /api/sessions` — `{"sessions":[{"id":"..."}]}`; для read-only
  зрителя — только его сессия;
- `POST /api/sessions` — создать сессию, `201 {"id":"..."}`;
- `DELETE /api/sessions/{id}` — закрыть сессию вместе с shell;
- `POST /api/sessions/{id}/share` — `{"token":"..."}`, ссылка только для
  просмотра (предыдущая ссылка этой сессии отзывается);
- `DELETE /api/sessions/{id}/share` — отозвать ссылку и отключить зрителей;
- `POST /api/upload` — multipart, поле `file` (до 64 МиБ на файл),
  ответ `{"files":["/abs/path", ...]}`;
- `POST /api/link` — `{"code":"...","ttl":300}`, одноразовый код входа;
- `GET /api/notifications?since=<id>` — журнал уведомлений и последний id;
- `POST /api/notify` — `{"title":"...","body":"..."}`; авторизация по
  `Authorization: Bearer <токен>` или owner-cookie;
- `GET /api/push/key` — публичный VAPID-ключ;
- `POST /api/push/subscribe`, `POST /api/push/unsubscribe` — управление
  push-подписками браузера;
- `GET /ws?session=<id>&cols=<n>&rows=<n>` — WebSocket.

Вывод терминала идёт бинарными кадрами: первый байт `1`, дальше сырые байты
PTY. Управление — JSON: `{"type":"input","data":"<base64>"}`,
`{"type":"resize","cols":...,"rows":...}`, `{"type":"net","interval":<мс>}`.
Уведомления приходят текстовыми кадрами:
`{"type":"notify","id":1,"title":"...","body":"..."}`.

## Устройство

Один Go-бинарник со встроенным фронтендом (`//go:embed static`). Сервер держит
сессии в памяти: PTY (или tmux-клиент), буфер вывода и подписчиков WebSocket.
Клиент — xterm.js + addon-fit + addon-search; вкладки и настройки хранятся в
браузере. Service worker принимает web push.

- `main.go` — флаги, роутинг, заголовки безопасности;
- `auth.go` — токен, cookie-сессии, одноразовые коды, ссылки просмотра;
- `manager.go`, `session.go` — реестр сессий, PTY и tmux;
- `client.go` — WebSocket-клиент, буфер и склейка вывода;
- `upload.go` — приём файлов;
- `push.go` — VAPID и web push;
- `notify.go` — ссылки просмотра и приём уведомлений;
- `scripts/claude-notify.sh` — хук для Claude Code;
- `android/` — WebView-обёртка с экраном первичной настройки и уведомлениями.

## Безопасность

- Сервер по умолчанию слушает только `127.0.0.1`; наружу его стоит публиковать
  через туннель или реверс-прокси с HTTPS. Не используйте `-addr 0.0.0.0`, если
  не понимаете последствия.
- Токен сравнивается constant-time; после 10 неудачных попыток за 5 минут
  логин временно блокируется.
- Сессии живут в памяти (30 дней), cookie — HttpOnly, SameSite=Lax, Secure за
  HTTPS. Перезапуск сервера завершает сессии (сами shell в tmux при этом
  остаются).
- Ссылка просмотра даёт только наблюдение: сервер игнорирует ввод и resize от
  read-only клиентов. Новая ссылка на ту же сессию отзывает старую; Revoke
  удаляет и живые подключения.
- Одноразовые ссылки входа действуют 5 минут и сгорают после первого
  использования.
- Загруженные файлы лежат в `~/.config/term-share/uploads` (права 0700/0600);
  загрузка доступна только владельцу.
- Уведомления принимаются только с токеном или owner-cookie; push-подписки
  хранятся в `~/.config/term-share/push.json`.
- CSP, `nosniff`, запрет фреймов.

Ссылка вместе с токеном даёт полный доступ к shell — не пересылайте их.

## Сборка из исходников

Сервер (Go 1.22+):

```bash
go build -o term-share .
```

xterm.js, addon-fit, addon-search и qrcode-generator уже завендорены в
`static/vendor` — npm для сборки не нужен.

Тесты (запускают настоящий bash в PTY; тесты tmux требуют установленного
`tmux`):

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

- [@xterm/xterm](https://github.com/xtermjs/xterm.js) 6.0.0,
  [@xterm/addon-fit](https://github.com/xtermjs/xterm.js) 0.11.0 и
  [@xterm/addon-search](https://github.com/xtermjs/xterm.js) 0.16.0 — MIT;
- [qrcode-generator](https://github.com/kazuhikoarase/qrcode-generator)
  2.0.4 — MIT;
- [gorilla/websocket](https://github.com/gorilla/websocket) — BSD-3-Clause,
  [creack/pty](https://github.com/creack/pty) — MIT,
  [SherClockHolmes/webpush-go](https://github.com/SherClockHolmes/webpush-go) —
  MIT;
- шрифты `static/fonts/jetbrains-mono-nerd-mono.woff2` и
  `static/fonts/term-share-symbols.woff2` — SIL OFL 1.1, тексты лицензий рядом
  в `static/fonts/`. Сабсет собран `pyftsubset` и `woff2_compress`.

Обновление фронтенд-зависимостей: возьмите `lib/xterm.js`, `css/xterm.css`,
`lib/addon-fit.js`, `lib/addon-search.js` и `lib/qrcode.js` из npm-пакетов
(`npm pack @xterm/xterm @xterm/addon-fit @xterm/addon-search qrcode-generator`)
и положите в `static/vendor/` вместе с лицензиями.
