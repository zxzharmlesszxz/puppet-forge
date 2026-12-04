# Архітектура

Авторизований точний фільтр колекції V3 спершу забезпечує наявність upstream-
каталогу. Схема SQL 11 фіксує його завершення в `upstream_catalogs` атомарно
з новими посиланнями на версії та вибором latest. Рядка модуля недостатньо для
визначення завершення. Суто локальні модулі не змінюються, без точного фільтра
upstream не перебирається. Старі неповні каталоги доповнюються один раз;
metadata завантажується лише для релізів повернутої сторінки.

Лідер тримає SQL-lease `upstream-catalog-<sha256>`, але не SQL-транзакцію чи
зарезервоване з'єднання під час HTTP. Бюджет запиту — 20 секунд, lease діє
хвилину. Commit під звичайним module lock повторно перевіряє lease та lifecycle.
Конкурентна відповідь не відновлює явно заблоковані модулі та релізи. Rollback прибирає і часткові записи, і позначку завершення. Порожні
завершені каталоги оновлюються у фоні; позначки завершення не залежать від
наявності рядка модуля, але Delete скидає їх для повторного індексування.

Відповідь з архівом використовує один незмінний знімок релізу для шляху об'єкта,
ETag, розміру та повного або часткового вмісту. Заміна тієї самої версії
адміністратором не перемикає вже підготовлену відповідь на новий об'єкт.
Перед відкриттям знімка перевірка доступності lifecycle залишається обов'язковою.

Модерація перевіряє права на namespace та походження upstream під тим самим
блокуванням модуля, що й зміна стану. Попередньої HTTP-перевірки недостатньо:
конкурентний імпорт може додати до локального модуля upstream-реліз.

Звичайні та пакетні списки релізів отримують lifecycle-стан через SQL JOIN;
старі записи без окремого стану вважаються Available. Публічні каталоги
фільтруються в цих запитах. Додавання версій не збільшує кількість окремих
запитів стану; адміністративні списки зберігають недоступні стани для модерації.

Колекція `/v3/releases` фільтрується та розбивається на сторінки в SQL, зі
семантичним порядком версій через індексований ключ `version_order`. Міграція
заповнює ключі наявних релізів обмеженими пакетами; сторінка не завантажує весь
каталог і не виконує окремий запит метаданих для кожного результату.

Адміністративна публікація/заміна релізу, видалення модуля/релізу та зміни команд,
токенів і конфігурації доступу зберігають успішну подію аудиту в тій самій SQL
транзакції, що й мутацію. Помилка запису аудиту відкочує мутацію. Подія містить
actor, request ID, ціль, обґрунтування та diff доступів; відключення клієнта після
commit не видаляє подію. Ідемпотентна публікація записує подію без перезапису
релізу. Невдалі спроби й події автентифікації мають окремі обмежені в часі записи
аудиту.

Файли з архівів модулів отримують sandbox CSP без дозволу скриптів і форм,
незалежно від політики адмінки. Читання обмежує весь розпакований потік, включно
з пропущеними файлами, та враховує скасування контексту. GCS upload скасовує
writer перед закриттям у разі помилки джерела, щоб частковий об'єкт не став
cache hit. Hydration і запис checksum перед збереженням перевіряють актуальність
артефакту під module lock.

[English version](ARCHITECTURE.md)

> **Runtime-схеми та карта перевірок:** [SCHEMA.uk.md](SCHEMA.uk.md) показує
> топології одного й кількох екземплярів, послідовності запитів, координацію
> спільного стану, запобіжники та перевірки окремих вузлів.

## Огляд

`puppet-forge` — сервіс на Go, який зберігає внутрішні релізи Puppet-модулів,
надає невеликий HTML UI, власний і Forge V3-сумісний API, а нерозв'язані
`/v3/*`-запити проксіює до публічного Puppet Forge.

Сервіс розділяє:

- метадані модулів у SQL;
- артефакти релізів в об'єктному сховищі;
- проксі й кеш upstream Forge в окремому proxy layer.

## Структура пакетів

- `cmd/server` — точка входу процесу, завантаження конфігурації, налаштування
  logger і запуск HTTP-серверів.
- `internal/app` — збирання застосунку: storage backends, SQL store, auth,
  upstream proxy, фоновий refresh і router.
- `internal/httpapi` — HTTP-маршрути, JSON API handlers, HTML-сторінки,
  health/readiness і перевірки доступу.
- `internal/service` — нормалізація публікації, перевірка архіву, оркестрація
  upload, upstream indexing і читання релізів.
- `internal/store` — SQL-зберігання модулів, релізів, leases та access config;
  реалізації PostgreSQL і SQLite.
- `internal/storage` — GCS і S3-compatible backends для артефактів.
- `internal/proxy` — reverse proxy до API Puppet Forge та object-storage cache
  для завантажень.
- `internal/auth` — token-based API authorization для read, publish і
  admin-scoped delete.
- `internal/webauth` — необов'язкова OIDC session auth для HTML UI.
- `internal/observability` — метрики Prometheus і HTTP middleware logging.

## Потоки даних

### Публікація модуля

1. Клієнт надсилає `POST /api/v1/modules` із multipart-полем `file` і
   необов'язковим `space`, або PDK / puppet-blacksmith надсилають
   `POST /v3/releases` із Forge V3 JSON/base64-полем `file` чи multipart-полем
   `file` (без `space`).
2. `internal/httpapi` автентифікує principal до приймання завантаження.
3. `internal/service` перевіряє єдиний canonical root модуля, безпечні regular
   entries, обмежений розпакований розмір і рівно один `metadata.json` у root,
   після чого читає owner, name, version, description, README і metadata.
4. До запису у storage або БД `internal/httpapi` перевіряє право публікації для
   owner із metadata. Якщо `space` передано, сервіс також вимагає його збігу з
   namespace архіву.
5. Після декодування запиту перевірка архіву, checksum, upload і відповіді з
   артефактами використовують streaming readers, тому розмір архіву не стає
   heap-витратами одного запиту.
6. Сервіс обчислює MD5, SHA-256 і розмір, а потім серіалізує публікацію цієї
   identity між репліками.
7. Сховище створює `<prefix>/<owner>/<name>/<version>/<sha256>.tar.gz` із
   backend precondition, що не дозволяє перезаписати наявний об'єкт.
8. Публікація через bearer-токен створює локальний реліз лише за відсутності
   module/version. Повтор тих самих bytes ідемпотентний, а інші bytes повертають
   `409 Conflict`. Явна заміна через manage UI вимагає глобального права
   видалення або такого права команди-власника; SQL атомарно перемикає реліз на
   новий content-addressed path і ставить попередній локальний object у надійну
   чергу видалення.
9. Однозначна SQL-помилка видаляє незакомічений object і порожній module row.
   Якщо стан commit неможливо визначити, content-addressed object зберігається
   для reconciliation, щоб не видалити вже закомічені дані.
10. API повертає release payload. Ручні identity/metadata overrides відхиляються.

### Читання

1. Клієнт запитує metadata модуля або релізу через `/api/v1/modules/...`,
   локальний Forge V3-каталог чи UI.
2. SQL повертає локальні й індексовані upstream records. Запит конкретного
   невідомого upstream-модуля через `/v3/releases?module=...` індексує його
   каталог, після чого SQL застосовує початкові фільтри й пагінацію. Обов'язкова
   metadata доповнюється лише для релізів повернутої сторінки; індексування не
   завантажує всі архіви.
3. URL завантаження ведуть на авторизовані потокові endpoints Forge, а не
   безпосередньо в object storage. V3 `file_uri` та посилання пагінації відносні
   для сумісності зі стандартним installer.
4. `GET` конкретного архіву з іменованим збереженим access-токеном записує у
   shared SQL команду токена, його операторську назву й роль, а також запитану
   версію модуля. Metadata- та `HEAD`-запити не створюють таких спостережень.
5. Для upstream-релізів сервіс може доповнити відсутні поля через upstream
   proxy integration.

### Upstream proxy

1. Клієнт звертається до `/v3/*` цього сервісу.
2. Router спочатку обслуговує підтримувані колекції, відомі details та
   артефакти з локального каталогу. Лише нерозв'язаний V3 read передається
   публічному Puppet Forge.
3. JSON-відповіді GET і HEAD кешуються в пам'яті на
   `UPSTREAM_PROXY_JSON_CACHE_TTL`.
4. Якщо upstream недоступний після завершення TTL, stale JSON може повертатися
   лише в межах `UPSTREAM_PROXY_JSON_STALE_TTL`.
5. Cold body для `/v3/files/*` передається потоково безпосередньо з upstream у
   create-only object під `upstream-cache/`. Розмір і `Content-Length`
   перевіряються під час цього потоку; лише після завершення запису сервіс
   відкриває object і потоково віддає його клієнту. Отже, артефакт не зберігається
   в request-sized byte slice у пам'яті, а клієнт не може побачити частковий
   cache object.
6. Свіжі metadata upstream-модулів індексуються локально для вебінтерфейсу та метрик.
   JSON cache hit не повторює індексацію module/releases і не записує стан використання.
   Використання фіксують точні v3-запити релізів і файлів, а всі локальні та upstream-шляхи
   об'єднують SQL-записи до одного на реліз за хвилину на кожній репліці через обмежений
   in-memory throttle на 10 000 ключів. Спільна SQL лишається джерелом active-release стану.
7. Для cold module response observer та SQL indexing завершуються до віддачі
   response. Observer від'єднує client cancellation, зберігає request values і
   має власний timeout 30 секунд, тому наступний запит r10k не може побачити
   частково індексовані releases або скасувати indexing operation.

### Фоновий refresh

1. Якщо задано `UPSTREAM_SYNC_INTERVAL`, застосунок запускає refresh loop.
2. Процес отримує lease у SQL, щоб одночасно не було кількох refresh leaders.
3. Репліка-лідер оновлює кешовані upstream-модулі із заданим інтервалом через обмежений пул воркерів `UPSTREAM_SYNC_CONCURRENCY`.

## Модель зберігання

Сервіс використовує два persistence layers:

- SQL для модулів, релізів, access/session state і leases;
- object storage для архівів модулів і кешованих upstream-файлів.

SQL backends:

- PostgreSQL через `postgres://...`;
- SQLite через `sqlite:///...`.

Artifact backends:

- Google Cloud Storage;
- S3-compatible storage.

GCS client і створені URL артефактів використовують налаштований HTTP(S)
`ARTIFACT_ENDPOINT` без зміни глобального emulator state процесу. Незмінний
create-only контракт S3 backend вимагає, щоб вибраний сервіс атомарно виконував
`If-None-Match: *` для `PutObject`; підтримувані backends перевіряє integration
test об'єктного сховища.

Видалення атомарно прибирає SQL metadata й додає зареєстровані локальні та
upstream-шляхи архівів у надійний `artifact_deletions` outbox. Обраний через
lease worker щохвилини повторює idempotent видалення й перевіряє актуальні
SQL-посилання під відповідною module/cache-координацією. Спільні об'єкти та
об'єкти з новими посиланнями зберігаються. Окремий щоденний worker знаходить
незареєстровані upstream-об'єкти без посилань, старші за
`UPSTREAM_ARTIFACT_ORPHAN_TTL`. Delete не є забороною: дозволений upstream-запит
повторно індексує каталог; локальний реліз потребує повторної публікації та
погодження. Явні записи Blocked переживають Delete.

Періодичні воркери refresh та cleanup є критичними компонентами процесу.
Очікувані операційні помилки логуються і повторюються, але неочікуваний panic
воркера не перехоплюється локально: процес завершується, щоб runtime перезапустив
повністю ініціалізований екземпляр замість Ready API з назавжди зупиненим cleanup.

## Модель маршрутів

Основні групи:

- `/api/v1/modules` — публікація та список модулів;
- `/api/v1/modules/{owner}/{name}` — читання й видалення модуля;
- `/api/v1/modules/{owner}/{name}/versions/{version}` — читання й видалення релізу;
- `/api/v1/modules/{owner}/{name}/versions/{version}/download` — завантаження;
- `/` — HTML-каталог;
- `/modules/...` — HTML-сторінки модуля й витягнутих файлів;
- `GET /v3/modules` і `GET /v3/releases` — Forge-сумісні колекції локального
  та індексованого upstream-каталогу;
- `POST /v3/releases` — PDK-сумісна JSON/base64- та puppet-blacksmith-сумісна
  multipart-публікація з авторизацією за owner із metadata;
- `GET /v3/modules/{slug}`, `GET /v3/releases/{slug}` і
  `GET|HEAD /v3/files/{filename}` — локально розв'язані Forge-сумісні details
  та артефакти;
- інші `/v3/*` — fallback proxy до upstream Forge;
- `/metrics` — Prometheus endpoint на окремому `METRICS_ADDR`, не на listener
  застосунку;
- `/healthz` — liveness процесу;
- `/readyz` — readiness залежностей;
- `/manage` — автентифікований read-only overview модулів і керованих команд;
- `/manage/modules` — cross-team publish, search, delete й upstream imports;
- `/manage/teams` і `/manage/teams/{team}/{access,tokens,modules}` — список команд
  та окремі team-scoped сторінки доступу, токенів і модулів;
- `/manage/admin/{access,spaces}` — глобальна конфігурація доступу та publish
  spaces лише для global admins.

Повна таблиця методів і дій міститься в [SCHEMA.uk.md](SCHEMA.uk.md).

## Модель доступу

API auth використовує access config у SQL. JSON seed path немає: база є source
of truth для teams, tokens, publish spaces та OIDC mappings. SQLite і PostgreSQL
створюють operational schema кодом під час старту.

- read token дозволяє read API, downloads і `/v3/*`;
- publish token дозволяє read/publish/update у налаштованих spaces;
- raw token після створення не зберігається й не повертається: SQL містить ID,
  prefix, HMAC-SHA256 digest з `ACCESS_TOKEN_PEPPER`, назву, роль і timestamps;
- успішна auth оновлює `last_used_at` не частіше разу на хвилину на репліку;
  SQL додатково відхиляє застарілі timestamp updates. Цей telemetry throttle
  обмежений 10 000 останніх token ID на репліку й за більшої cardinality видаляє
  найстаріший запис; він не бере участі в authorization;
- legacy plaintext tokens мігруються після налаштування pepper;
- Manage auth використовує opaque cookie IDs і SQL sessions. Token session
  містить HMAC ID, credential digest/ID, CSRF, timestamps і revocation;
  OIDC session — mapped identity claims та ті самі lifecycle/CSRF дані;
- OIDC state індексується HMAC, живе п'ять хвилин і споживається атомарно один
  раз між репліками. Flow використовує nonce і PKCE S256, callback суворо
  перевіряє signature, issuer, audience, algorithm, expiry та nonce;
- окремий `MANAGE_SESSION_SECRET` захищає token-session IDs,
  `ACCESS_TOKEN_PEPPER` використовується лише для access-token digests, а
  `OIDC_COOKIE_SECRET` захищає transient state cookie й OIDC session IDs.
  Кожне значення має бути стабільним та однаковим на всіх репліках;
- рання request boundary прибирає forwarded headers від недовірених peers.
  Forwarded host/proto/client приймаються лише після opt-in, CIDR, syntax і
  conflict checks; `ALLOWED_PUBLIC_HOSTS` обмежує effective hosts;
- global admins можуть видаляти в усіх spaces, team admins — лише у primary
  namespace керованої команди; додаткові простори не призначаються;
- `ADMIN_TOKEN` — runtime-only bootstrap/break-glass credential, не записується
  в SQL;
- HTML-каталог `/` і сторінки опису модулів залишаються публічними незалежно від
  `PUBLIC_MODULE_ACCESS`; завантаження архівів, витягнуті файли й API читання
  зберігають окрему перевірку доступу;
- `PUBLIC_MODULE_ACCESS=true` обходить лише read auth для install/API routes;
- `PUBLIC_MODULE_ACCESS=false` вимагає read/publish/admin auth для цих routes.

OIDC UI вмикається через `WEB_AUTH_MODE=oidc`. `oidc_reader_groups` та
`oidc_reader_emails` дають читання й членство в команді,
`oidc_team_admin_emails` та `oidc_team_admin_groups` — delegated team admin, а
`oidc_admin_groups`, `oidc_admin_emails`, `oidc_admin_subjects` — global admin.
Team admin керує доступом, токенами й локальними ресурсами своєї команди.
Зміни upstream-ресурсів дозволені лише global admin, навіть за збігу owner із
назвою команди. Email mappings потребують `email_verified=true`; групові — ні.
`platform-admin` зарезервовано для global-admin configuration і не може
бути publishing team або module namespace.

Якщо одна OIDC identity збігається з кількома mappings, усі capabilities і team
scopes об'єднуються. Global admin має права читання й адміністрування в усіх
namespace, включно з аварійною вебпублікацією. OIDC-публікарів немає: звичайна
CI-публікація використовує токен namespace команди й потребує погодження
адміністратором до переходу релізу в Available.

`/manage/teams` показує доступні principal команди й підсумок spaces, modules,
tokens та OIDC mappings. Access, Tokens і Modules розділені на окремі сторінки;
backend authorization незалежно перевіряє кожну операцію.

Публічні й Manage-списки з пагінацією використовують єдиний progressive-enhancement
контракт. Сервер завжди формує канонічний HTML списку, а спільний browser-контролер
запитує потрібну сторінку та замінює лише відповідний блок разом із рядками,
лічильниками, `Per page` і посиланнями Previous/Next. Фільтри, незалежні списки на
одній сторінці та browser Back/Forward працюють через той самий механізм; звичайна
навігація лишається fallback у разі відсутності JavaScript або помилки fragment-запиту.
Розмір сторінки зберігається в same-site cookie й browser storage та підтримує 10, 20,
50 або 100 рядків. Manage-каталоги модулів застосовують owner/search-фільтрацію на
рівні SQL, а release/activity завантажуються лише для поточної сторінки одним bounded
batch query.

`/manage/admin/access` керує global OIDC access, `/manage/admin/spaces` —
огляд namespace. Повного HTTP replace access config немає. Global
admins створюють teams, керують global mappings і всіма teams.
Team admins керують власними token lifecycle та дозволеними OIDC mappings.
Підроблений team update не може змінити space assignments.

Token creation вимагає назву та роль `read`/`publish`. Активна пара name/role
унікальна в team, а immutable token ID є lifecycle identity. Raw value показується
один раз у `no-store` response. Active та inactive lists незалежно пагінуються,
початково по 20 записів, із запам'ятовуваним вибором 10, 20, 50 або 100;
`ACCESS_TOKEN_HISTORY_TTL` визначає retention revoked/expired records. Cleanup
асинхронно запускається під спільною SQL-lease одразу після старту й щодня, тому
readiness не очікує завершення retention. Невдалий cleanup повторюється через
стабільну для кожної репліки затримку 25–35 секунд, а після успіху worker чекає
повний налаштований interval. Primary team space створюється автоматично й
не може бути unassigned. Один namespace відповідає одній команді.
Bearer authorization отримує capabilities з атомарно прочитаного SQL snapshot, а
потім на кожному protected request перевіряє immutable token ID безпосередньо в
SQL. При помилці refresh застаріла access configuration використовується не довше
30 секунд, після чого protected requests отримують `503`; примусовий manage refresh
відмовляє одразу. Тому revoke та expiration закривають доступ на всіх replicas
одразу після database commit без повного перечитування всіх teams.

Звичайне видалення releases, активних у межах
`ACTIVE_RELEASE_TTL`, повертає `409`; module delete так само відхиляється, якщо є
protected releases. Адміністратор команди-власника або глобальний адміністратор
може явно примусово видалити такий release через окрему сторінку підтвердження
після введення причини й точного `owner/name@version`. Примусове видалення module
доступне адміністратору команди-власника та глобальному адміністратору, використовує окрему сторінку
й вимагає підтвердження `owner/name`. Видалення latest
призначає найвищу remaining semantic version, а видалення останнього release
прибирає module. Адміністративні зміни створюють structured security-audit events
одночасно в application logs і постійному SQL-журналі. Сторінка
`/manage/admin/audit`, доступна лише глобальному адміністратору, показує повну
історію. `/manage/teams/{team}/audit` доступна адміністраторам цієї команди та
глобальним адміністраторам і на backend обмежує журнал командою та всіма її
namespace. Scope визначається цільовим ресурсом, тому команда
бачить також дії глобального адміністратора над її налаштуваннями, токенами,
модулями й релізами. Обидві сторінки дають пошук і пагінацію за виконавцем, дією,
ресурсом, результатом, diff налаштувань доступу та поясненням примусового
видалення. Access diff містить лише змінені OIDC mappings і ніколи не включає
значення чи hashes токенів або session secrets. Retention
release usage запускається асинхронно під спільною SQL lease
`release-usage-cleanup` одразу після старту й щодня, тому read paths не виконують
cleanup writes. Delete прибирає дані без постійної заборони. Upstream повертається
за запитом, local — після повторної публікації та погодження. Лише явний Blocked
зберігає заборону після видалення; публікація й імпорт її не скасовують. Схема 11
прибирає старі Deleted та tombstone, зберігаючи аудит і Blocked. `module_origins`
утримує мінімальне походження для прав доступу й захисту від підміни видаленого
local однойменним upstream. `DELETED_RELEASE_TTL` залишений для сумісності;
нові видалення не створюють tombstone. Якщо в SQL немає
жодного effective credential, startup вимагає `ADMIN_TOKEN` для початкового
налаштування через `/manage/teams`, `/manage/admin/spaces` і
`/manage/admin/access`.

## Поведінка при відмовах

Periodic upstream refresh — singleton job із lease у спільній таблиці
`app_leases`. Інша replica отримує lease після expiry або release. Cycle має
bounded context та idempotent upserts, тому partial cycle можна повторити.

Ліміти OIDC login/callback, token login і publish зберігаються в SQL та спільні
для всіх реплік. Вони fail closed, якщо shared limiter недоступний. Ліміти
search, download і v3 reads залишаються обмеженими та process-local. Expiry
обробляється bounded priority queue без повного сканування всіх client buckets
на кожному запиті. При заповненні витісняється bucket із найближчим reset, тому
хвиля нових клієнтів не блокує раніше невідомі адреси назавжди. Ingress/API
gateway має бути додатковою межею для adversarial traffic; read-ліміти не є
strict cluster-wide quota.

- SQL initialization failure не дозволяє сервісу стартувати;
- artifact storage initialization failure не дозволяє старт;
- upstream proxy initialization failure не дозволяє старт;
- невалідний publish archive повертає `400`;
- відсутня або недостатня auth повертає `401` чи `403`;
- `/healthz` показує liveness процесу;
- `/readyz` перевіряє SQL метаданих і виконує кешовану capability-перевірку object storage: create-if-absent, читання та видалення унікального об'єкта під `.readiness-probes/`. Успішний результат повторно використовується п'ять хвилин, щоб обмежити навантаження від probes.

## Спостережуваність

Сервіс експортує structured HTTP logs, Prometheus HTTP/operation/inventory
metrics і збережені метрики споживачів версій за іменованими токенами для
пошуку користувачів legacy-модулів. Канонічний контракт метрик описано в
[METRICS.uk.md](METRICS.uk.md).
