# Розробка та релізи

[Огляд проєкту](../README.uk.md) | [English version](DEVELOPMENT.md)

Локальна розробка, інтеграційні середовища, перевірки, CI та процес релізу.

## Структура HTML UI

UI рендериться на сервері через Go `html/template`. Шаблони й ресурси вбудовані
в бінарний файл; окремої збірки frontend немає.

- `internal/httpapi/templates/layout.gohtml` містить єдиний каркас документа.
  `manage-layout.gohtml` і `public-layout.gohtml` додають навігацію та ресурси
  відповідної групи сторінок; сторінка входу використовує каркас без навігації.
- Сторінка визначає title, вміст, необов'язкові заголовок і підзаголовок, CSS та
  скрипти. Кожна сторінка має окремий набір шаблонів, тому однойменні блоки
  різних сторінок не перезаписують один одного.
- Навігація, повідомлення, фільтри, пагінація з вибором кількості елементів,
  форми публікації та картки модулів є спільними компонентами.
- `internal/httpapi/assets/base.css` містить спільні змінні й елементи керування;
  `manage.css` і `public.css` задають стилі груп сторінок. Окремі CSS-файли
  сторінок містять лише специфічні правила та перевизначення. Компоненти
  керування використовують спільні класи `content-panel`, `list-panel`,
  `compact-fields` і `report-panel`; відступи та адаптивні відмінності
  залишаються у стилях відповідних сторінок.
- JavaScript зберігається в `internal/httpapi/assets/*.js`. Каркаси підключають
  спільні контролери один раз із `defer`; контролер розкривних блоків читає ключ
  зберігання з body замість підстановки Go-значень у JavaScript.
- `page-size-persistence.js` перевіряє налаштування та працює з cookie й
  localStorage; він завантажується перед `async-lists.js`. Усі поточні елементи
  пагінації працюють через асинхронні списки; другого контролера, який
  перезавантажує всю сторінку, немає. `clipboard.js` надає спільне копіювання
  та тимчасову індикацію результату на кнопках сторінок токенів і модулів.
- `/assets/` віддає вбудовані CSS і JavaScript без автентифікації, підтримує
  `GET`/`HEAD` та повертає `Cache-Control: no-cache` для перевірки актуальності
  після розгортання. Теги скриптів зберігають CSP nonce відповіді.

Спільну поведінку слід додавати до компонентів і контролерів, а не копіювати
шапки документів, стилі чи скрипти в нову сторінку. Тести шаблонів перевіряють
каркас і підключення ресурсів; браузерні тести перевіряють роботу контролерів.

## Локальний старт

```bash
go test ./...
go run ./cmd/server
```

Тести відповідності PostgreSQL запускаються окремо, щоб звичайний `go test ./...` не залежав від локального Docker/PostgreSQL. Для перевірки однакової поведінки SQLite і PostgreSQL задай DSN тестової бази:

```bash
make test-postgres
```

Інтеграційні тести об'єктних сховищ також запускаються окремо. Коли SeaweedFS та fake-gcs-server з локального набору Compose запущені, виконай:

```bash
make test-object-storage
```

Об'єднаний target запускає контракти S3 та GCS. Вони перевіряють незмінні create-only завантаження, потокове повне й діапазонне читання, отримання списку та ідемпотентне видалення; контракт S3 додатково перевіряє конкурентний запис одного ключа й очищення після скасування. Для одного backend використовуй `make test-s3-storage` або `make test-gcs-storage`; адреси інших ізольованих емуляторів передаються через відповідні змінні `PUPPET_FORGE_TEST_*_ENDPOINT`.

`make coverage-check` вимагає щонайменше 65% загального unit coverage та окремі мінімальні значення для критичної бізнес-логіки. Коли доступні PostgreSQL, SeaweedFS і fake-gcs-server, `make coverage-integration-check` запускає unit та integration suites, об'єднує їхні atomic coverage profiles без дублювання statements і вимагає 70% загального coverage, зберігаючи окремі мінімальні значення для пакетів. У CI профілі створюються в ізольованих jobs, після чого перевіряється їхній об'єднаний результат.

Для самодостатнього локального запуску `make coverage-integration-docker` піднімає одноразові контейнери PostgreSQL, SeaweedFS, fake-gcs-server і Go runner в ізольованій Docker-мережі. Він використовує стандартні внутрішні порти сервісів, очікує їхньої готовності, запускає той самий об'єднаний gate і видаляє контейнери, анонімні volumes та мережу після успіху, помилки або переривання.

## Docker Compose

Для локального стенду:

```bash
docker compose up --build
```

Локальний набір відкриває:

- Puppet Forge на `http://localhost:8080`;
- Prometheus на `http://localhost:9091`;
- Grafana на `http://localhost:3001`, типово з обліковими даними `admin` / `admin`.

Grafana запускається з уже налаштованими джерелом даних Prometheus і дашбордом Puppet Forge. Порт можна перевизначити через `GRAFANA_PORT`, а локальні облікові дані через `GRAFANA_ADMIN_USER` та `GRAFANA_ADMIN_PASSWORD`.

Compose запускає:

- `app` з цим сервісом;
- `postgres`; сервіс сам створює потрібні таблиці при старті;
- `fake-gcs-server` як локальний емулятор GCS;
- `seaweedfs` для локального S3-сумісного сховища;
- `r10k` контейнер на базі `puppet/r10k`, який автоматично запускає `puppetfile install` і завершує роботу.

Локальне сховище можна перемикати так:

- `ARTIFACT_BACKEND=gcs` використовує `fake-gcs-server` через `ARTIFACT_ENDPOINT=http://gcs:4443`
- `ARTIFACT_BACKEND=s3` використовує `SeaweedFS` через `ARTIFACT_ENDPOINT=http://seaweedfs:8333`

Зафіксований образ SeaweedFS запускає `weed mini` з окремим volume `seaweedfs-data`.
Він створює bucket `puppet-forge-artifacts` і лише локальні credentials
`forge-local` / `forge-local-secret`; S3 доступний з хоста на `http://localhost:8333`.
WebDAV, адмінський UI, телеметрія, автоматичне створення bucket під час upload
і рекурсивне видалення непорожніх buckets вимкнені. Перед стартом Forge
перевіряється S3 `/readyz`. `S3_TEST_IMAGE` задає образ одноразового S3 для integration.

MinIO замінюється лише в development та CI; Forge залишається на загальному
S3-адаптері. Старі volumes MinIO не використовуються й не видаляються. Перед
перемиканням наявного S3-інстансу перенеси об'єкти через S3 API або використовуй
окрему development-базу: метадані не переносять артефакти автоматично.
Production GCS не змінюється. Контрактні тести перевіряють create-only записи
восьми незалежних клієнтів, range reads, метадані об'єктів, listing і видалення.

Окрема перевірка `r10k` через Compose:

1. Підніми стенд:

    ```bash
    docker compose up --build
    ```

2. Переконайся, що потрібні модулі доступні локально. Для зовнішніх модулів запит r10k на маршрут `/v3/*` сам проіндексує метадані й закешує артефакт.

3. У `testdata/r10k/Puppetfile` тримай лише зовнішні модулі для димової перевірки. Локальні приватні модулі треба спершу опублікувати у Forge, інакше r10k очікувано отримає `module does not exist`.

4. Запусти одноразовий контейнер `r10k`:

    ```bash
    docker compose up r10k
    ```

Після завершення:

```bash
docker compose logs r10k
```

Базова конфігурація в `docker-compose.yml` звертається до локального Forge за адресою `http://app`, тобто за іменем сервісу контейнера `app` у мережі Docker Compose, і передає локальний `ADMIN_TOKEN` як `authorization_token`, щоб димова перевірка працювала у приватному режимі `PUBLIC_MODULE_ACCESS=false`. Одноразовий контейнер установлює модулі в `/tmp/r10k-modules`, тому перевірка не залежить від прав на основній машині або іменованого тому.

### Локальний OIDC

Compose читає параметри OIDC зі змінних середовища або `.env`; типовим лишається
`WEB_AUTH_MODE=none`, щоб credentials не зберігались у YAML. Початковий приклад є
в [`.env.example`](../.env.example). Для локального Authentik використовуй hostname,
який відкривається у браузері, наприклад `forge.127.0.0.1.nip.io`, і зареєструй
точний redirect URI:

```text
http://forge.127.0.0.1.nip.io:8080/auth/callback
```

Issuer також має бути доступний із контейнера `app`. Якщо identity provider
запущений на основній машині через Docker Desktop, використовуй
`host.docker.internal` для issuer host, але лишай browser-facing URL Forge у
redirect URI.

## Діагностика автентифікації

Подія аудиту `oidc_login` фіксує успіх лише після перевірки ID token у callback
та створення локальної сесії. Actor визначається за непробільним claim
`preferred_username` із перевіреного ID token; fallback: ім'я/email, email, ім'я,
потім `subject:<sub>`. Атрибути аудиту зберігають `oidc_name`, `oidc_email`,
`oidc_email_verified`, `oidc_preferred_username` та `oidc_subject`; дані особи
видно в Technical context глобального й командного аудиту. Username є підписом,
а не унікальним ідентифікатором чи зіставленням прав. Початок входу не записується
як успішна автентифікація; старі записи `oidc_login_start` лишаються історичними.
Подія входу зберігає членство користувача в командах на момент входу в `actor_teams`.
Один запис відображається в глобальному аудиті та аудиті кожної відповідної команди.
Сама роль глобального адміністратора не означає членства в усіх командах.
Старі події без цього атрибута автоматично до команд не прив'язуються.

Помилки сховища OIDC логуються з назвою операції, `request_id` та початковою
помилкою БД. Прострочені, відкликані й відсутні сесії не створюють error-логів.
Для помилок протоколу записуються етап, тип помилки, HTTP-статус провайдера за
наявності та відомі коди OAuth. Сирі відповіді з токенами, коди авторизації, JWT
та cookies сесій до цієї діагностики не потрапляють.

Форми керування та асинхронні операції використовують однакову класифікацію
серверних помилок. Неочікувана помилка логується один раз на межі відповіді.
HTML показує загальне повідомлення з `request_id` замість деталей БД чи сховища;
асинхронна відповідь повертає відповідний статус та ID запиту у JSON.
Повідомлення валідації залишаються видимими й не створюють error-логів.

Помилки проксі й передачі артефактів містять ID запиту та доступні дані ресурсу;
для передачі також записуються результат і кількість переданих байтів.
Скасовані клієнтом завантаження й успішні запити `/healthz` та `/readyz`
логуються на DEBUG. Невдалі probes залишаються на INFO, а причина серверного
збою — на ERROR. Перехоплені panic містять стек на сервері, але не у відповіді.

## Makefile

Для стандартних локальних команд є [`Makefile`](../Makefile):

```bash
make help
make check
make test-browser
make test-postgres
make test-object-storage
make coverage-check
make coverage-integration-check
make compose-up
make http-smoke
make docker-smoke
make compose-smoke
make r10k
make oidc-preflight
make helm-package
```

`make http-smoke` перевіряє вже запущений HTTP-сервіс: `/healthz`, `/readyz`, окремий сервер метрик, публічний HTML-каталог, форму входу за токеном, політику API читання для `PUBLIC_MODULE_ACCESS` та читання і вхід за адміністративним токеном. Для нестандартних URL або токена використовуй `SMOKE_BASE_URL`, `SMOKE_METRICS_URL`, `SMOKE_PUBLIC_MODULE_ACCESS` і `SMOKE_ADMIN_TOKEN`.

`make docker-smoke` збирає фінальний scratch-образ і перевіряє фактичні non-root
UID/GID, тимчасове сховище, CA bundle, вбудовану версію, довідку та OCI-мітку версії.
Перед створенням тимчасових файлів `/tmp` має бути справжнім каталогом (не symlink),
належати `0:0` і мати права `1777`, включно зі sticky bit. Потім перевіряється
створення й запис файлів від UID/GID `10001:10001`.
Окремий статичний probe монтується лише на час тесту: без зовнішньої мережі він
перевіряє вбудований healthcheck на локальних HTTP/HTTPS fixtures, відхиляє
редиректи, відповіді не-200 та недовірені сертифікати, приймає змонтований CA bundle.
Перевірка виконується з writable `/tmp` образу та з read-only кореневою файловою
системою і tmpfs у `/tmp`. Probe не потрапляє до образу.
`make compose-smoke` запускає локальний набір Compose у фоновому режимі, виконує
димові перевірки HTTP та одноразовий запуск r10k, а код завершення r10k повертає
до Makefile.

За замовчуванням Makefile використовує `go`, `gofmt` і `golangci-lint` з `PATH`. Інструменти можна перевизначати через змінні:

Потрібен Go 1.27.4 або новіший із виправленнями GO-2026-6809 та GO-2026-6859
у стандартній бібліотеці (race HTTP/1-заголовків у `MaxBytesReader`).
Docker-збірки, integration runners та CI використовують однакову patch-версію.

```bash
GO=go GOLANGCI_LINT=golangci-lint make check
```

`GOSEC_VERSION` фіксує тегований реліз `v2.30.0` із
`golang.org/x/tools v0.52.0`, який підтримує export data Go 1.27.
Він замінює тимчасову фіксацію upstream-коміту, потрібну для старіших релізів.
Помилки завантаження пакетів або SSA означають провал сканування, навіть якщо
підсумок показує нуль знахідок.

`make helm-lint` перевіряє нерелізний код чарту з development values matrix; ці
values не призначені для production-розгортання.

Trivy misconfiguration scan поєднує `values-gcs.yaml` із `values-dev.yaml`, щоб
задати обов'язковий backend артефактів і перевірити Helm-маніфести, а не пропустити
чарт. Це лише параметри рендерингу; з'єднання з GCS не виконується.

`make test-browser` запускає Go fixture для рендерингу на основній машині, а браузерні
тести виконує в зафіксованому офіційному Docker image Playwright. Залежності
встановлюються в тимчасовій файловій системі контейнера, тому локальні Node.js, npm і
Chromium не потрібні, а версії браузера й test runner лишаються узгодженими локально та в CI.
Кожен запуск збирає свіжий бінарний файл fixture, займає вільний порт і завершує
цей процес під час очищення; наявний сервер не використовується неявно. Для
зовнішнього fixture явно задай обидві адреси: `BROWSER_FIXTURE_URL` для хоста та
`BROWSER_CONTAINER_FIXTURE_URL` для контейнера.

## GitHub Actions

Процес [`CI`](../.github/workflows/ci.yml) запускається для запитів на злиття та надсилання змін до будь-якої гілки. Він викликає повторно використовуваний процес [`Checks`](../.github/workflows/checks.yml), який перевіряє форматування, `go vet`, `golangci-lint`, поріг покриття, browser-регресії Playwright, сумісність із PostgreSQL, інтеграцію з об'єктним сховищем, конфігурацію Docker Compose, перевірку й пакування Helm, окремі та згенеровані Helm-правила Prometheus, димову перевірку архівів релізу, пробну збірку Docker-образу, тести перегонів даних, `govulncheck`, `gosec` і сканування файлової системи та образу через Trivy.

Процес [`Release`](../.github/workflows/release.yml) запускається тільки для тегів `v*.*.*`. Перед публікацією він викликає той самий повторно використовуваний процес перевірок, але без локальної перевірки конфігурації Docker Compose, а для тегу `v1.2.3` будує:

- файли GitHub Release з бінарними архівами в `dist/*.tar.gz`, `dist/checksums.txt` і CycloneDX SBOM у `dist/sbom.cdx.json`;
- підписаний багатоплатформний Docker-образ `ghcr.io/<owner>/<repo>:v1.2.3` з BuildKit SBOM/provenance attestations; `:latest` просувається з цієї версії лише після успішної публікації бінарного релізу, версійного образу та Helm chart;
- Helm-чарт `puppet-forge-1.2.3.tgz` із `appVersion: v1.2.3`;
- індекс репозиторію Helm у GitHub Pages через `helm/chart-releaser-action`. Чарт публікується через репозиторій Helm, а не як файл GitHub Release.

Процес спочатку перевіряє, що committed Helm `version` та `appVersion` відповідають тегу релізу. Потім він створює чернетку GitHub Release, публікує та підписує незмінну версію Docker image і публікує незмінений chart із tagged commit. Лише коли всі версійні компоненти успішні, процес просуває `:latest` і робить GitHub Release публічним.

Усі кроки публікації можна безпечно повторити для того самого тегу: GitHub Release редагується на місці, версійний image лишається адресованим за вмістом, а chart-releaser пропускає вже наявний пакет чарту. Не створюй тег повторно й не збирай під тією самою версією інші артефакти.

Перед публікацією онови `deploy/puppet-forge/Chart.yaml`: `version` має дорівнювати версії релізу без початкової `v`, а `appVersion` — повному тегу. Закоміть цю зміну, а потім запусти повний локальний release gate із тією самою канонічною версією. Gate сам піднімає ізольовані контейнери PostgreSQL, SeaweedFS та fake-gcs-server для перевірки об'єднаного integration coverage і завжди видаляє їх після завершення:

```bash
make release-preflight VERSION=v1.2.3
```

Після успішної перевірки захищений release-таргет вимагає чисту робочу директорію в `main`, відхиляє наявний локальний або віддалений тег, надсилає `main`, звіряє віддалений коміт, створює анотований тег і надсилає його для запуску процесу Release:

```bash
make push-release VERSION=v1.2.3
```

Release workflow публікує індекс і пакет чарту до налаштованої гілки `gh-pages`.
Опублікований реліз можна перевірити так:

```bash
helm repo update puppet-forge
helm search repo puppet-forge/puppet-forge --versions
```

## Тести Installer OpenVox 8 і 9

`make test-openvox`, `make release-preflight` і `make push-release` вимагають
обидві перевірки стандартного installer OpenVox 8 та 9. Спільний CI запускає
окремі обов'язкові matrix jobs; помилка однієї не скасовує другу. Прямий push
тегу не обходить ці релізні gates.
`OPENVOX_TEST_IMAGE` типово містить образ
`ghcr.io/openvoxproject/openvoxagent:8.31.0`, зафіксований digest у `Makefile.mk`; можна вказати інший
[офіційний образ агента OpenVox](https://github.com/OpenVoxProject/container-openvoxagent)
версії 8, бажано з digest.

Офіційний контейнерний репозиторій агента ще не публікує образ дев'ятки.
`make openvox9-image` збирає окремий non-root тестовий образ за
`testdata/openvox/Dockerfile`: Debian 13 із digest, bootstrap-пакет репозиторію
з перевіркою SHA-256 та OpenVox `9.5.0-1+debian13` з офіційного підписаного APT.
`OPENVOX9_PACKAGE_VERSION` фіксує версію пакета; `OPENVOX9_TEST_IMAGE` типово
вказує відповідний локальний тег. Інший образ пропускає цю збірку, але installer
у ньому повинен бути версії 9.x. Образ використовується лише для тестів,
не як runtime Forge. Порожні перевизначення образів завершуються помилкою,
а не пропускають gate. Обидві перевірки звіряють фактичну major-версію контейнера.

Wrapper створює приватний writable `HOME` до першого `puppet --version`, тому
числовий non-root UID не намагається ініціалізувати `/.puppetlabs`.
HOME та конфігурація installer видаляються при завершенні, зокрема при
невідповідній версії; shell-регресія охоплює обидві major-версії без Docker.

Тест підіймає тимчасовий авторизований Forge та upstream JSON fixture і запускає
незмінений installer у Docker:

```bash
make test-openvox
make test-openvox8
make test-openvox9
```

Fixture містить валідні синтетичні архіви Common 1.0.0, apt 11.4.0 та stdlib
10.1.0 із залежностями та requirement `openvox`, що допускає обидві major-версії.
Це синтетичні fixtures, а не твердження про підтримку дев'ятки справжніми
версіями цих модулів. Upstream-модулі початково відсутні в SQL, а їхні архіви —
в об'єктному сховищі. Fixture відхиляє анонімний V3-доступ і перевіряє індексування
за першим запитом, завантаження архівів та встановлення з теплого кешу в нові каталоги.
Контейнери, listener і SQL fixture прибираються після тесту. Це перевірка
протоколу, а не вмісту справжніх upstream-модулів чи приватного Common.
Звичайні Go-перевірки пропускають цей тест без
`PUPPET_FORGE_TEST_OPENVOX_IMAGE` (8) або `PUPPET_FORGE_TEST_OPENVOX9_IMAGE` (9).
Кожна major-версія має власний чистий fixture. Docker Desktop має дозволяти доступ до
`host.docker.internal`; тимчасовий fixture слухає випадковий порт хоста й
вимагає випадковий токен.

Для справжніх модулів через уже запущений локальний Forge із
`PUBLIC_MODULE_ACCESS=false`:

```bash
export OPENVOX_READ_TOKEN='<read-token>'
export OPENVOX_COMMON_MODULE='<owner-common>'
make openvox-smoke OPENVOX_TEST_IMAGE=ghcr.io/openvoxproject/openvoxagent:8.31.0
```

Для дев'ятки спочатку збери тестовий образ, потім використовуй його тег із
`OPENVOX_EXPECTED_MAJOR=9` у середовищі. Smoke-скрипт типово очікує major 8
та відхиляє іншу фактичну версію installer. Для справжніх модулів перевіряється
опублікована metadata, без розширення заявленої сумісності.

`OPENVOX_FORGE_URL` у контейнері типово дорівнює
`http://host.docker.internal:8080`; можна задати інший доступний origin Forge.
`OPENVOX_COMMON_VERSION` змінює типову версію 1.0.0. Без Common скрипт явно
повідомляє про пропущений приймальний сценарій приватного модуля.
Використовується штатний `forge_authorization`, перевіряється встановлена
metadata, не вимикаються залежності чи checksum і не підміняється Ruby-код.
Облікові дані зберігаються лише в тимчасовому приватному конфігураційному файлі.

Повний check sshd із порогом 100% resource coverage залишається окремою
перевіркою в репозиторії відповідного модуля. Fixture і smoke не підтверджують
цей результат. Періодичні `503` досліджуйте окремо за request ID та серверними
логами, без приховування повторними спробами чи непідтверджених висновків.

Регресії каталогів працюють на SQLite та, із `PUPPET_FORGE_TEST_POSTGRES_DSN`,
в ізольованих PostgreSQL-схемах із незалежними пулами двох реплік.
`make test-postgres` і PostgreSQL integration coverage включають ці HTTP-сценарії
та store parity: rollback до позначки завершення, прострочену або замінену lease,
конкурентну модерацію під час HTTP-запиту, фільтри версії та offset, повторні
спроби й збереження локальних релізів. Додавання тестів не означає їх виконання.

## Додаткова документація

- Журнал змін: [CHANGELOG.uk.md](CHANGELOG.uk.md)

- Схеми роботи одного та кількох екземплярів: [SCHEMA.uk.md](SCHEMA.uk.md)
- Метрики: [METRICS.uk.md](METRICS.uk.md)
- Архітектура: [ARCHITECTURE.uk.md](ARCHITECTURE.uk.md)
- Резервне копіювання та відновлення: [BACKUP_RESTORE.uk.md](BACKUP_RESTORE.uk.md)
- Grafana dashboard: [examples/grafana/puppet-forge-dashboard.json](../examples/grafana/puppet-forge-dashboard.json)
- Prometheus rules: [examples/prometheus/alerts/puppet-forge.yml](../examples/prometheus/alerts/puppet-forge.yml)
