# The witness

The witness is a small API, written once for each core with nothing but what a project can use. Its code lives in the
tests of the core. It has no other purpose than to be checked: every core answers the same to the same request.

## How it starts

The witness is a directory with an executable file named `program`. The suite runs `./program migrate` in this directory,
then `./program serve`. Some checks run `serve` alone, on an empty database or on one that does not answer. The settings
are in environment variables: `DATABASE_URL`, `TRUSTED_PROXIES`, `PORT`, `METRICS_PORT`,
`METRICS_WORKER_PORT`, `REQUESTS_PER_MINUTE`, `PATH` and `HOME`, and for some checks `ENVIRONMENT`, `LOG_LEVEL`, `SERVICE_NAME`, `SERVICE_VERSION`
and those named below.

- The API answers on `127.0.0.1`, on `PORT`, 20 seconds after the start at most, even when its database does not answer.
- `SIGTERM` must reach the server. A script ends with `exec`.
- The database exists, new and empty: a SQLite file for each server, or one MySQL or PostgreSQL database that all the
  servers share. Only `migrate` creates its tables: `serve` never does. Two servers can migrate and start at the same
  moment on the same database.
- `migrate` can run again on a database that already has its tables and its rows.
- The core creates no table by itself. The folder `migrations` also holds the files that `orbel new`, `orbel add idempotency`
  and `orbel add feature-flags` write, copied from the core: `…_create_rate_limits.sql`,
  `…_create_locks.sql`, `…_create_transaction_locks.sql`, `…_create_scheduled_tasks.sql`, `…_create_idempotency_keys.sql`
  and `…_create_feature_flags.sql`. The other witnesses hold those of `orbel new`, and those of `orbel add auth` when they
  open sessions: `…_create_user_sessions.sql`, `…_create_session_revocations.sql` and `…_create_session_store.sql`.
  `accounts` also holds those of the idempotency keys and of the feature flags.
- Its migrations are in the folder `migrations`. A check copies the witness and changes this folder: `program` must work
  from any place. A folder inside the witness that has its own `program` is another project: the copy leaves it out, so
  the witness never needs it.
- The other commands end by themselves: `./program migrate`, `./program backup`, `./program restore`, alone or with the
  name of a copy, `./program feature`, `./program feature preview on` and `./program run WriteNote text=hello`. They have
  the same settings as `serve`. `backup` writes one file in the folder `backups`, which the checks read. They keep
  its end, and give it the name `app-20270105-090000.db`, `app-20270105-090000.dump` or `app-20270105-090000.sql`, then
  run `./program restore` with this name. `backup.done` and
  `backup.failed` are lines of the logs, and the commands may also write for a person.
- `./program backup --daily` runs until it is stopped. The checks add files such as `app-20261229-030000.db` to the
  folder `backups`: their name and their date on the disk say the same moment, in UTC. They are not databases.
- Some checks give `BACKUP_DAYS`, or `BACKUP_STORE=s3` with the settings of S3 described with the witness `files`, to
  `serve`, `backup` and `restore`. The object of the bucket is the copy as it is, not compressed, and the last part of
  its key is the name of the copy. The checks rename it, damage it, or cut S3 during `backup`. They also delete the
  database and the folder `backups` before `restore`.
- Where the witness runs, the tools of PostgreSQL 18, `pg_dump`, `pg_restore` and `psql`, and those of MySQL 8.4,
  `mysqldump` and `mysql`, are installed.
- `./program worker` does the background work, until it is stopped. On the port `METRICS_WORKER_PORT`, the core
  answers at `/health/live`, `/health/ready` and `/metrics`. Only the witnesses `webhooks`, `files`,
  `jobs`, `schedules`, `background-calls`, `notifications`, `push`, `emails`, `auth` and `project-settings` need it. Two of them may
  run at the same time.
- `./program serve --with-worker` does what `serve` does, and the background work too.
- `./program jobs` lists what waits and what is set aside, with the name of each action or notification.
  `./program jobs retry --all`
  tries again everything that is set aside.
- Some checks give `SENTRY_DSN`, with `ALLOWED_PRIVATE_HOSTS` that names its host. The service that answers there reads
  the envelopes of Sentry, at `/api/42/envelope/`, not compressed or with `gzip` or `deflate`.
- When this service fails, or does not answer, the checks wait one minute at most for the line `sentry.failed`, at the
  level `warn`. For the traces, it is `otlp.failed`. The whole program writes each one once per minute at most, and never
  the key of `SENTRY_DSN`.
- Some checks give `OTEL_EXPORTER_OTLP_ENDPOINT`, the address of a service that reads the traces at `/v1/traces`, in
  protobuf or in JSON, with or without `gzip`. One check listens on the ports 4317 and 4318, which must be free, and gives
  no setting.
- In a trace, the checks find a span with the names of OpenTelemetry. The request has the kind `SERVER`, and the
  `span_id` of its line `http.request`. An SQL access has the kind `CLIENT` and `db.system.name`, an outgoing call the kind
  `CLIENT` and `http.request.method`. The name of the span of a step is the one of the page « Le cycle de vie »,
  such as `action`.
- One check gives `METRICS_HOST`, to `serve` and to `worker`. Another one gives neither `METRICS_PORT` nor
  `METRICS_WORKER_PORT`: the core then takes 9464 and 9465, which must be free.
- Some checks give more settings: `DATABASE_REPLICA_URL`, `DATABASE_CONNECTIONS`, `CACHE_STORE`, `RATE_LIMIT_STORE`,
  `LOCK_STORE`, `IDEMPOTENCY_STORE`, `REDIS_URL`, `MEMCACHED_URL`, `ALLOWED_PRIVATE_HOSTS`, `LOG_HIDDEN_FIELDS`,
  `ALLOWED_ORIGINS` and `MEMORY_LIMIT`, right or wrong. `program` gives them to the core as they are, and adds none.
- Several checks give `OPENAPI=public`, and read the documentation at `/openapi.json`, here and in other witnesses.
- The folder `later` holds the migration `20990101_000000_limit_open_parcels.sql`, which `program` does not read. A check
  copies it to `migrations`. It creates the unique key `sender_already_waits`, computed with `CASE`: a sender has one open
  parcel. The witness has the conflict of this name.
- The folders of `faults` are small witnesses that are wrong on purpose.
  Each has its own `program`, which must refuse to start.
- In `faults/missing` and `faults/double`, an action needs the contract `LabelPrinter`: nobody keeps it, or both
  `PaperPrinter` and `ScreenPrinter` do. In `faults/circle`, `LeftHand` and `RightHand` need each other.
- In `faults/limit-name`, a route is limited per `colour`, a field that nobody sends. In `faults/limit-text`, the limit
  of a route is written `ten per hour`.
- `faults/page-size`, `faults/body-size` and `faults/route-timeout` are the first witness, where one route asks for too
  much. In the first one, `GET /v1/parcels` allows a `limit` of 1,001. In the second one, `POST /v1/note-counts` accepts a
  body of 51 MB. In the third one, `GET /v1/long-pauses/{seconds}` has a maximum time of 301 seconds. The refusal names the
  address of the route.
- The folder `largest-limits` is the first witness with the largest limits on these three routes: a `limit` of 1,000, 50 MB
  and 300 seconds. It has its own `program` and its own `migrations`, and works when it is copied alone.
- In `faults/closed-route`, no action opens a session, and `POST /v1/secrets` is not public. In
  `faults/unlimited-sign-in`, `POST /v1/sessions` is public, its action `SignIn` opens a session, and the route does not
  say `limitSignInAttempts`. In `faults/not-a-guard`, the project has a right sign in, and the route
  `POST /v1/doors` names the guard `TeamOnly`, a class that does not keep the contract of a guard.
- In `faults/sessions-outside-action`, the action `SignIn`, at `POST /v1/sessions`, receives the class `SessionOpener`, which
  receives the sessions and opens one. The route is public, and says `limitSignInAttempts`.
- When the compiler of the language refuses one of these two last faults, `program` ends with this refusal, which names
  the class.
- In `faults/inner-class`, the action `OpenDoor`, at `POST /v1/doors`, receives the class `DoorKeeper`, which asks to receive
  the class with which the core finds who calls. The core builds this class and uses it at each request, but keeps it for
  itself. When the compiler of the language refuses it, `program` ends with this refusal, which names `DoorKeeper`.
- In `faults/both-kinds-of-keys`, the route `POST /v1/greetings` accepts both `ApiKeys` and
  `SignedRequests`. The refusal names the address of the route. The checks give
  `API_KEY_PREFIX` and `ENCRYPTION_KEY`, and the folder holds the migrations that both kinds of keys ask for.
- In `faults/feature-input` and `faults/feature-answer`, `GET /v1/quotes` is behind a feature and names another action for
  the time when it is closed. This action receives another input, or gives another answer.
- In `faults/scattered-middlewares`, two domains, `Doors` and `Windows`, each write a global middleware in
  their own file of routes. The refusal names both files.
- In `faults/missing-package`, the file `SignInMethods` of `EntryPoints` holds the line `SignInMethod::emailOtp()` of the
  package `auth`,
  which is not installed. In `faults/unread-file`, a file of `EntryPoints` has the name `Openings`: it holds a right
  route, but neither the core nor a package reads a file of this name. Nothing else is wrong
  in them. The refusal names the package, or the file. When the compiler of the language refuses it, or its `check`,
  `program` ends with this refusal.
- In `faults/tool-without-package`, the action `OpenShop`, at `POST /v1/shops`, answers 204. Its route is public and is a
  tool, with the sentence `Opens the shop.`, and the package `mcp` is not installed. The refusal gives the command
  `orbel add mcp`. Only step 15 starts this project.
- The folder `empty` is a project as `orbel new` gives it, with its own `program`: it has no domain, no address, and only the
  migrations of `orbel new`.
- The folder `unused-package` is the project `empty` with the package `auth` installed. It has no line of this package.
- From step 13, `migrate` refuses in production a code that nobody approved. Each witness whose tables the checks create
  then holds the file `approved.json` that `orbel approve` writes, except where the next lines say otherwise. Some checks add
  a migration to a copy: the code stays the approved one. They write the SHA-256 of the migration in
  `migrations`, under the bare name of its file, as `orbel approve` does. The two checks that expect a refusal do not.
  One check moves the approved migrations to a folder of their database, such as `migrations/sqlite/`.
- The three folders of `approvals` are the project `empty` with one domain and one action. `approved-code` holds its right
  `approved.json`. In `changed-code`, one line of the action changed after `orbel approve`, and a compiled program was built
  again. In `never-approved`, there is no `approved.json`. Each has its own `program` and its own `migrations`, and works when
  it is copied alone.
- The folders `accounts`, `request-order`, `cache`, `webhooks`, `api-keys`, `files`, `jobs`, `schedules`, `services`,
  `background-calls`, `notifications`, `push`, `emails`, `auth`, `jwt`, `mcp` and `project-settings` are other witnesses, with
  their own `program` and their own `migrations`. They are described at the end.
  The first witness has no users.
- Several servers run at the same time from the same directory: `program` writes nothing in it. Only two
  things do, and the checks give them their own copy of the directory: the witness `files`, in `data/files`, and `backup`.

## Its addresses

These are the addresses of the first witness. Everybody can call them: each route is public. Only the parcels, the
invoices and the measurements are stored.

### `POST /v1/visits`

Plans a visit, and answers 201 with it.

| Field | Type | Required | Limits | Refusal |
| --- | --- | --- | --- | --- |
| `startsAt` | Instant | Yes | | `invalid_date` |
| `phones` | List of `PhoneNumber`, a text of the domain: `^\+[1-9]\d{7,14}$` | Yes | None written | `phone_number_invalid` |
| `email` | `EmailAddress`, a text of the domain: something, `@`, then a domain with a dot | No | | `invalid_email` |
| `note` | Text | No | 1 to 20 characters | `wrong_length` |
| `guests` | Whole number | No, 1 | 1 to 50 | `out_of_range` |

`note` has one example for the documentation, `Near the window`. The answer has `id`, a new UUID version 7, then the same
fields.

### `GET /v1/visit-lengths` and `POST /v1/visit-lengths`

Both receive `minutes`, required: the length of a visit, one of the three whole numbers 30, 60 and 90. `GET` reads it in the
query, and `POST` in the body. What is not a number is refused with `wrong_type`, and another number with `unknown_choice`.
Nothing is stored. Both answer 200:

```json
{ "minutes": 30 }
```

### `GET /v1/countries/{countryCode}`

`countryCode` is a text of the domain, `^[A-Z]{2}$`, refused with `country_code_invalid`. `guests` is a whole number
from 1 to 50, and 1 when it is absent. The answer is:

```json
{ "countryCode": "FR", "guests": 2, "price": { "amount": 2500, "currency": "EUR" } }
```

`price` is a value of the domain with two fields, in cents: 12.50 EUR for each guest. Two countries are refused by the
domain:

| Country | Refusal |
| --- | --- |
| `XX` | A conflict, `country_closed` |
| `ZZ` | A thing that is missing, `country_not_found` |

### `GET /v1/deprecated-countries/{countryCode}` and `GET /v1/soon-deprecated-countries/{countryCode}`

Public. They answer as `GET /v1/countries/{countryCode}`. Their routes say that they end, with `deprecated` and the guide
`https://example.com/countries-guide`. The days are in UTC:

| Address | `since` | `until` |
| --- | --- | --- |
| `/v1/deprecated-countries/{countryCode}` | 15 January 2026 | 30 June 2026 |
| `/v1/soon-deprecated-countries/{countryCode}` | 15 January 2098 | 30 June 2099 |

### `POST /v1/failures`

Receives `text`, and always fails. The failure says `The stock is unreadable.`, and its cause says `The disk is full.`
It is thrown at the end of 200 functions that call each other, and each one receives `text`. In a language without
exceptions, the action returns the same error with its cause.

### `GET /v1/unwritable-answers`

Answers with a view that JSON cannot write, such as a text that is not UTF-8 or a number that is not finite.

### `GET /v1/pauses/{seconds}` and `GET /v1/long-pauses/{seconds}`

Wait for this number of seconds, then answer `{ "seconds": 5 }`. The second address has a maximum time of 40 seconds,
written on its route.

### `POST /v1/pauses`

Receives `seconds`, a whole number from 0 to 10, required. Waits for this number of seconds, outside of a transaction,
then answers 204. The checks send large bodies there: they add spaces after the JSON.

### `POST /v1/note-counts`

Receives `title`, a required text without a written limit, and `text`, optional, of 6,000,000 characters at most. Its
route accepts a body of 5 MB. It answers 200 with the number of characters of each:

```json
{ "titleLength": 4, "textLength": 0 }
```

### `POST /v1/remarks`

Receives `text`, writes it in the logs four times, and answers 204. The events are `remark.debug`, `remark.info`,
`remark.warn` and `remark.error`, each at the level of its name, with the message `Remark written` and the field
`remark.text`.

### `POST /v1/library-messages`

Receives nothing, writes `Library message` at the level of a warning, and answers 204. The action writes as an installed
package does, not with the logs of the core: through PSR-3, `log/slog`, `tracing`, `console` in Node.js, or SLF4J.

### `POST /v1/private-remarks`

Receives `text`, writes one line at the level `info`, and answers 204. The event is `remark.private`, with the message
`Remark written`. Each of these fields holds the text: `user.password`, `client_secret`, `resetToken`, `Authorization`,
`session.cookie`, `credential`, `api_key`, `private_key`, `EMAIL`, `customer.phone`, `customerPhone`, `iban`,
`card_number`, `pin`, `otp`, `shipping.id` and `diagnosis`.

### `GET /v1/previews` and `GET /v1/quotes`

Both are behind the feature `preview`, and answer `{ "version": "new" }`. The second one names another action for the
time when the feature is closed, which answers `{ "version": "old" }`.

`ages/features.sql` holds SQL for PostgreSQL, written for the table `feature_flags` of the core. It moves one day back the
moment since when each feature is open to everybody. A check runs it several times, and its effects add up.
When 30 days have passed, the text of `./program feature` contains `remove`, with or without a capital, and at no other time.

### Three routes with a limit

They answer 204 and do nothing. The first two receive `contact`, a required text.

| Address | Limit |
| --- | --- |
| `POST /v1/invitations` | `3 per hour`, per `contact` |
| `POST /v1/guesses` | `3 per hour`, per `contact` and `ip` |
| `POST /v1/exports` | `3 per hour`, per caller. It has no body |

## The keys and the limits that grow old

Two files hold SQL for PostgreSQL, written for the tables of the core. `ages/idempotency-keys.sql` moves 23 hours back
every moment that the core compares with the 24 hours of an idempotency key, for all the rows. `ages/rate-limits.sql` does
the same for the 24 hours that follow the end of a limit. A check runs each file twice while a server runs, and its
effects add up.

## The parcels

`Parcel` is one aggregate, stored in the database by the repository that the core gives to a project. `parcelId` is its
identifier, a UUID version 7. An unknown parcel answers 404 `parcel_not_found`. Every address below answers with this
view, except when a line says something else:

```json
{
  "id": "01a2bebf-bad9-7eff-9eb7-f547342e8c61",
  "trackingNumber": "AB12CD34EF",
  "sender": "Ada",
  "label": "Books",
  "priority": 0,
  "grams": 0,
  "status": "open",
  "insurance": { "amount": 2500, "currency": "EUR" },
  "floor": 3,
  "lines": [{ "item": "book", "quantity": 2 }],
  "registeredAt": "2026-12-28T10:00:00.000Z"
}
```

`insurance` and `floor` are `null` when there is none. The version of the parcel travels in the header `ETag`, as `"1"`.

### `POST /v1/parcels`

Registers a parcel, and answers 201 with it.

| Field | Type | Required | Limits | Refusal |
| --- | --- | --- | --- | --- |
| `trackingNumber` | Text of the domain: `^[A-Z0-9]{10}$`, unique | Yes | | `tracking_number_invalid`, or a conflict `parcel_already_registered` |
| `sender` | Text | Yes | 1 to 40 characters | `wrong_length` |
| `label` | Text, searchable | Yes | 1 to 200 characters | `wrong_length` |
| `priority` | Whole number | No, 0 | 0 to 1000 | `out_of_range` |
| `insurance` | Value of the domain with two fields: `amount` in cents, 0 at least, and `currency`, `^[A-Z]{3}$` | No | | `invalid_money` |
| `floor` | Value of the domain with one field, a whole number from -5 to 200 | No | | `no_such_floor` |
| `lines` | List of a value of the domain: `item`, a text, and `quantity`, a whole number of 1 at least | No, empty | | `parcel_line_empty` |

The table is named `parcels`. The core names its columns: a check reads `insurance_amount`, `insurance_currency` and
`floor`, and writes wrong values in them.

The unique tracking number is kept by the database. The action does not look for it first.

### `GET /v1/parcels`

Lists the parcels of one sender, page after page, with `limit` and `cursor`.

| Field | Required | Values |
| --- | --- | --- |
| `sender` | Yes | The exact text |
| `status` | No | `open` or `closed` |
| `sort` | No, `-registeredAt` | `registeredAt`, `-registeredAt`, `priority`, `-priority`, `trackingNumber`, `label` |

### `POST /v1/parcels/search`

A search with a body: `sender`, required, then `label`, `limit` and `cursor`. `label` finds a part of the label without
its capitals and its accents. The answer has the form of the list, sorted by label.

### `GET`, `PATCH` and `DELETE /v1/parcels/{parcelId}`

`PATCH` receives `label` and `priority`, both optional, with the limits above. `DELETE` answers 204. Both ask for the
version that was read, in `If-Match`.

### `POST /v1/parcels/{parcelId}/weighings`

Receives `grams`, from 1 to 100,000, and `seconds`, from 0 to 20 and 0 when it is absent. The action reads the parcel,
waits for this number of seconds, adds the grams to those of the parcel, and saves it. It answers 200.

A weighing changes the row of the parcel in the table `parcels`. Two checks add a trigger to this table, in PostgreSQL. It
makes the `COMMIT` wait for 3 seconds, and the check cuts the connection meanwhile. Two others add a trigger that
makes the change of the row itself last for 30 seconds, in PostgreSQL and in MySQL.

### `POST /v1/parcels/{parcelId}/repack`

Receives `lines`, required, with the limits above. They replace the lines of the parcel. It answers 200 with the parcel.

### `POST /v1/parcels/{parcelId}/closings`

Closes the parcel, and answers 200. A closed parcel is refused with the conflict `parcel_already_closed`.

### Four routes that are wrong

Each one breaks a rule on purpose. The core answers 500 to each of them, and stores nothing.

| Address | What it does |
| --- | --- |
| `POST /v1/parcels/{parcelId}/breakages` | Closes the parcel, saves it, then fails |
| `POST /v1/parcels/{parcelId}/pairs` | Receives `otherParcelId`, adds one gram to both parcels, and saves both |
| `GET /v1/parcels/{parcelId}/changing-reads` | A read that runs an `UPDATE` on the parcel, then answers with it |
| `GET /v1/parcels/{parcelId}/changing-copies` | The same, on a route that reads the replica of the database |

### `POST /v1/parcels/{parcelId}/memory-exhaustions`

Closes the parcel, saves it, then takes memory until the process has none left. The action catches nothing. The core answers
500, or the server stops without an answer. When it stopped, the check starts it again. The checks give
`MEMORY_LIMIT=256MB`.

- In PHP, in Node.js and in Kotlin, the action keeps more and more objects that the limit of the language counts. In
  Node.js, it does not count a `Buffer`.
- In Go and in Rust, no limit of the language stops the process. The action asks for 64 TB at once, and writes in them. Linux
  refuses such a request, unless `vm.overcommit_memory` is 1.

### `GET /v1/parcels/{parcelId}/copies`

The same as `GET /v1/parcels/{parcelId}`, on a route that reads the replica of the database, `DATABASE_REPLICA_URL`.

### `GET /v1/parcel-counts` and `GET /v1/repeatable-parcel-counts`

Receive `sender`, required, and `seconds`, from 0 to 20 and 0 when it is absent. Each one counts the parcels of this
sender, waits, counts them again with a second statement, and answers `{ "first": 1, "second": 2 }`. The route of the
second address asks for the isolation `REPEATABLE READ`.

### `POST /v1/parcels/{parcelId}/serializable-closings`

Receives `seconds`. The action reads the parcel, then counts the open parcels of its sender. When there are less than
two, it refuses with the conflict `last_open_parcel`. Otherwise it waits, closes the parcel, saves it, and answers 204.
Its route asks for the isolation `SERIALIZABLE`.

### Short transactions and calls

These four answer 204 when nothing is refused. The first and the third are outside a transaction.

| Address | What the action does |
| --- | --- |
| `POST /v1/parcels/{parcelId}/units` | Receives `units`. `one` closes and saves the parcel in a `UnitOfWork`. `nested` does the same, then opens a second one inside. `none` closes and saves it without any |
| `POST /v1/parcels/{parcelId}/units-inside` | Closes and saves the parcel in a `UnitOfWork`, though the action already has its transaction |
| `POST /v1/parcels/{parcelId}/calls` | Receives `url`, and `inUnit`, false when it is absent. Calls this address with `POST`, in a `UnitOfWork` when `inUnit` is true |
| `POST /v1/parcels/{parcelId}/calls-inside` | Receives `url`. Reads the parcel, then calls this address, though the action has its transaction |

## The invoices

`Invoice` is one aggregate. Its `installments` are a list of `Installment`, entities with their own identifier, as in the
part « Une entité dans une autre » of the page « Écrire le métier ». The project creates the tables `invoices` and
`invoice_installments`, and `installment_reminders`, whose `installment_id` is a foreign key to an installment. This key has
no `ON DELETE`: the database refuses to remove an installment that has a reminder. The version of the invoice travels in
the header `ETag`, and none of these addresses asks for `If-Match`. Each one answers with this view, except when a line
says something else:

```json
{
  "id": "01a2bebf-bad9-7eff-9eb7-f547342e8c61",
  "installments": [{ "id": "01a2bebf-bad9-7eff-9eb7-f547342e8c62", "amount": 1, "paidAt": null }],
  "isPaid": false
}
```

| Address | What it does |
| --- | --- |
| `POST /v1/invoices` | Receives `installments`, required, a list of objects with an `amount` from 1 to 1000000. Answers 201 |
| `GET /v1/invoices/{invoiceId}` | Reads the invoice |
| `POST /v1/invoices/{invoiceId}/installments/{installmentId}/pay` | Its action receives `installmentId` in its input, filled from the address (E2), beside `seconds`, from 0 to 10 and 0 when it is absent. Reads the invoice, waits for this number of seconds, pays this installment at the time of the request, then saves the invoice. An installment that this invoice does not have is `installment_not_found`. The invoice is paid once all of them are. A second payment is the conflict `installment_already_paid` |
| `POST /v1/invoices/{invoiceId}/reschedule` | Receives `amount`, required, from 1 to 1000000. The first installment is removed, the others come in the opposite order, and a new one with this amount ends the list |
| `POST /v1/invoices/{invoiceId}/installments/{installmentId}/reminders` | Stores a reminder, another aggregate, that points to this installment. Answers 204 |

## The measurements

A measurement is an aggregate with an `id` and `kilograms`, a `Decimal` of the core. The project creates its table with the
type of column that the core asks for, and adds no rule to the number. The core refuses a number that
is too long when the project stores it.

| Address | What it does |
| --- | --- |
| `POST /v1/measurements` | Receives `kilograms`, required, stores the measurement, and answers 201 with its two fields |
| `GET /v1/measurements/{measurementId}` | Reads it in the database, and answers 200 with the same fields |

## The witness that has users

Its folder is `accounts`. The core keeps the sessions, and this project keeps its users, in a domain `Users`. The checks
give `ENCRYPTION_KEY`, and for some of them `SESSION_DAYS`, `SESSIONS_PER_USER`, `SIGN_INS_PER_IP`, `SESSION_STORE`,
`IDEMPOTENCY_STORE` and `REDIS_URL`.

- A user has an `email`, a password that the core hashes, and a `role`: `member`, `team` or `admin`. `email` is a text
  of the domain, with the format and the refusal of `EmailAddress` in the first witness. The database keeps it unique: a
  second user with the same email is the conflict `email_already_used`, and its sentence holds `already used`.
- The project stores the text that the core gives for a password, in the usual form of Argon2id:
  `$argon2id$v=19$m=19456,t=2,p=1$…`. A new password that the core refuses answers 422 `weak_password`.
- The identifier of an owner is a text: the notes of an action that `./program run` starts belong to `system`.
- The guard `TeamOnly` lets the roles `team` and `admin` in, and the guard `AdminOnly` the role `admin`.
- A check types `./program feature preview TeamOnly`, which opens the feature to those whom this guard lets in.
- `expiry/sessions.sql` is a file of SQL for PostgreSQL, written for the table of the core. A check runs it while the
  server runs. It moves the end of every session to the day before.

| Address | Who can call it | What it does |
| --- | --- | --- |
| `POST /v1/sessions` | Everybody | The action `SignIn`. Receives `email` and `password`, required, and `deviceName`, of 100 characters at most. The route says `limitSignInAttempts('email')`. The action looks for the user with a read that locks nothing, verifies the password even when there is no user, and opens the session with the core. A wrong password is the refusal `wrong_credentials` of the core |
| `POST /v1/password-changes` | A signed in user | Receives `currentPassword` and `newPassword`, required. A wrong current password answers 422 `wrong_password`. The action saves the new password, ends every session of the user, and only then refuses a password that is the same as before, with the conflict `password_unchanged`. Otherwise it answers 204 |
| `POST /v1/generated-passwords` | Everybody | Answers 200 with a `password` that the core generates |
| `POST /v1/users` | The guard `AdminOnly` | The action `CreateUser`. Receives `email`, `password` and `role`, required. Answers 201 with the `id` of the new user. The route has the limit `1 per hour` |
| `POST /v1/team-greetings` | The guard `TeamOnly` | Answers 204 |
| `POST /v1/team-admin-greetings` | The guards `TeamOnly`, then `AdminOnly` | Answers 204 |
| `POST /v1/admin-team-greetings` | The guards `AdminOnly`, then `TeamOnly` | Answers 204 |
| `POST /v1/greetings` | Everybody | Answers 204 |
| `POST /v1/pauses` | A signed in user | The same as `POST /v1/pauses` of the first witness |
| `POST /v1/preview-greetings` | A signed in user, behind the feature `preview` | Answers 204 |
| `POST /v1/notes` | A signed in user | The action `WriteNote`. Receives `text`, required. Stores a note, and answers 201 with `id`, `ownerId`, the identifier of the caller, and `text` |
| `POST /v1/refused-notes` | A signed in user | The action `WriteRefusedNote`. Stores a note in the same way, then refuses with the conflict `note_refused`, which says `This note is refused.` |
| `POST /v1/tagged-notes` | A signed in user | The action `WriteTaggedNote`. Receives `text`, required, and `tags`, an optional list of texts, empty when it is absent. Stores the text as `WriteNote` does, and answers in the same way |
| `POST /v1/authored-notes` | A signed in user | The action `WriteAuthoredNote`. The same with `author` instead of `tags`: an optional value of the domain with two fields, the texts `name` and `place` |
| `GET /v1/notes/{noteId}` | Its owner | Answers with the note. The query looks for the identifier and the owner together: the note of somebody else answers 404 `note_not_found` |
| `GET /v1/notes/{noteId}/copies` | Its owner | The same, on a route that reads the replica of the database |
| `GET /v1/note-counts` | Everybody | Receives `ownerId`, required, and answers with the `count` of its notes |
| `POST /v1/encryptions` | Everybody | Receives `text`, required, and answers 200 with this text `encrypted` by the core |
| `POST /v1/decryptions` | Everybody | Receives `encrypted`, required, and answers 200 with the `text`. The error of the core for a value that cannot be decrypted becomes the conflict `decryption_failed` |

The three other addresses of the sessions come from the core.

The checks run the actions `CreateUser`, `WriteNote` and `WriteRefusedNote` with `./program run`. They also ask for
`WriteTaggedNote` and `WriteAuthoredNote`, which the core refuses to run in this way. The domains `Users` and
`Notes` both have an action `Greet`: `POST /v1/greetings` names the one of `Notes`, and the four other greetings the one
of `Users`. The document of OpenAPI gives the names of classes: `CreateUser` receives a `CreateUserInput`, `WriteNote`
answers a `NoteView`, and the project declares its routes in the order of this table.

## The witness that shows the order of a request

Its folder is `request-order`. Each piece of the project leaves a checkpoint in the logs: a line at the level `info`, with
the event `checkpoint.passed`, the message `Checkpoint passed`, and its name in the field `checkpoint`. The core adds the
`request_id`, as on every line that a request writes, also when a guard writes it.

| Piece | Its checkpoints |
| --- | --- |
| The global middlewares `OuterMiddleware`, then `InnerMiddleware` | `OuterMiddleware before`, then `OuterMiddleware after 204` with the status of the answer. Then it adds the header `X-OuterMiddleware: seen`. The first line of `OuterMiddleware` also has `checkpoint.caller`, the identifier of the caller, and `checkpoint.route`, the path of the route |
| The middlewares of a route `RouteMiddleware`, then `LastMiddleware` | The same, with their own names |
| The guards `FirstGuard` and `SecondGuard`, which say yes, and `RefusingGuard`, which says no | The name of the guard |
| The action `PassCheckpoint` | `action`, as soon as it starts |
| `HeaderMiddleware` | `HeaderMiddleware reads X-App-Version=3.2.0 Authorization= Cookie= Proxy-Authorization=`, with the value that it reads of each header, or nothing when the core refuses to show it |

`PassCheckpoint` receives `outcome`, required. `done` answers 204. `refused` is the conflict `checkpoint_refused`. `failed`
fails in the same way as the action of `POST /v1/failures`. `slow` waits 600 ms, then answers 204. It also receives `door`,
a text that can be absent, and does nothing with it.

Every route below is a `POST` of this action. The checks call it with a session, except to see a 401.

| Address | Its guards, middlewares and limit |
| --- | --- |
| `/v1/checkpoints` | `FirstGuard`, `SecondGuard`, then `RouteMiddleware`, `LastMiddleware`, written in this order on the route |
| `/v1/reordered-checkpoints` | The same, and the limit `1 per hour`, per `ip`. The route writes them in the order limit, `RouteMiddleware`, `FirstGuard`, `LastMiddleware`, `SecondGuard` |
| `/v1/private-checkpoints` | None |
| `/v1/refused-checkpoints` | `RefusingGuard`, then `SecondGuard`. The limit is `1 per hour`, per `ip` |
| `/v1/limited-checkpoints` | The limit is `1 per hour`, per `ip` |
| `/v1/checkpoints-that-fail-before` | A middleware that fails before it continues, in the same way as the action. Its failure says `The middleware is broken.` |
| `/v1/checkpoints-that-fail-after` | A middleware that continues, then fails in the same way |
| `/v1/repeated-checkpoints` | `RepeatingMiddleware`, which leaves the checkpoint of its name, then continues twice |
| `/v1/checkpoints-that-never-continue` | `StoppingMiddleware`, which leaves the checkpoint of its name, then never continues and answers 403 itself. Where the core gives a project no way to make an answer, it continues |
| `/v1/slow-checkpoints` | `FirstGuard`, a middleware that waits 300 ms before it continues and 300 ms after, and the limit `10 per hour`, per `ip` |
| `/v1/checkpoints-with-headers` | The route says `header('X-Door', 'door')`. `HeaderMiddleware` is its middleware. After the action, it adds `X-Added: yes`, then tries to give another value to `Content-Type`, `Cache-Control`, `X-Request-Id` and `X-Content-Type-Options`, and goes on when the core refuses |

`POST /v1/sessions` is public. It receives `userId`, required, opens a session for it without a password, and answers 201
with the new session of the core, as in the witness `accounts`. Its action is `SignIn`, and its route says
`limitSignInAttempts('userId')`. `POST /v1/badge-sessions` does the same with the action `SignInWithBadge`, and
`POST /v1/door-openings` with `SignInWithStaffBadge`: the core reads these names. `POST /v1/entries` is not public.
It receives `userId` too. Its action `EnterWithBadge` opens a session, does not give it back, catches nothing, and answers
204: its name is not the one of a sign in.

## The witness that has a cache

Its folder is `cache`. It has no users, and each route is public. Its folder `migrations` also holds the file that
`orbel add cache` writes, `…_create_cache.sql`. The checks give `CACHE_STORE`, except the one that expects a refusal
without it.

A `Price` is an aggregate with an `amount`, a whole number from 0 to 1000000. Its `id` is an identifier of the core.
`PriceQueries` reads it through the cache of the core. Its view has `id`, `amount` and `reading`, a text at random that
the query makes each time it asks the database: two answers with the same `reading` come from one read. The repository
saves the price, and beside it asks the cache to forget what `GET /v1/prices/{priceId}` keeps, and nothing else.

| Address | What it does |
| --- | --- |
| `POST /v1/prices` | Receives `amount`, required. Stores a price, and answers 201 with its `id` |
| `GET /v1/prices` | Lists the prices, the lowest `amount` first, page after page, with `limit` and `cursor`. Each page is kept for one hour, under a name that holds `limit` and `cursor`. Each item has `id` and `amount` |
| `GET /v1/prices/{priceId}` | Answers with the price, kept for one hour |
| `GET /v1/prices/{priceId}/brief-readings` | The same, under another name, kept for one second |
| `GET /v1/prices/{priceId}/long-readings` | The same, under another name, kept for 365 days |
| `GET /v1/prices/{priceId}/slow-readings` | The same, under another name, kept for one hour. The query waits one second before it asks the database |
| `GET /v1/prices/{priceId}/large-readings` | The same, under another name, kept for one hour, with a `description` of 100000 letters `é` |
| `GET /v1/prices/{priceId}/oversized-readings` | The same, under another name, kept for one hour, with a `description` of 3000000 letters and digits at random |
| `GET /v1/prices/{priceId}/listed-readings` | Answers with `prices`, a list of two views of the same price: the query asks the database twice, so the two `reading` differ. The cache keeps the list of views, under another name, for one hour |
| `GET /v1/prices/{priceId}/plain-readings` | The same as the price, under another name, kept for one hour |
| `GET /v1/prices/{priceId}/described-readings` | The same, with the `description` `described`: another view, which the cache keeps for one hour under the name of `plain-readings` |
| `GET /v1/prices/{priceId}/instant-readings` | The same as the price, under another name, kept for 0 seconds. The core refuses, and the answer is 500 `internal` |
| `GET /v1/prices/{priceId}/too-long-readings` | The same as the price, under another name, kept for 400 days. The core refuses, and the answer is 500 `internal` |
| `GET /v1/prices/{priceId}/copies` | The query of `GET /v1/prices/{priceId}`, with the same name in the cache, on a route that reads the replica. When the database does not have the price, the `amount` is 0, with a `reading` as usual |
| `POST /v1/prices/{priceId}/changes` | Receives `amount`, required, and `seconds`, from 0 to 10, 0 when it is absent. Saves the price, waits, then answers 204. It has the usual transaction, which ends after the wait |
| `POST /v1/prices/{priceId}/refused-changes` | Receives `amount`, required. Does the same without waiting, then refuses with the conflict `price_refused` |
| `POST /v1/price-imports` | Receives `seconds`, from 0 to 10, required. Outside a transaction, takes the lock `price-import` of the core for 4 seconds, does its work, releases the lock, then answers 204. The work waits for `seconds`, even when the lock ends before |

In `cache/faults/kept-text`, a project with its own `program` and its own `migrations`, which hold `…_create_cache.sql`,
the query of `GET /v1/price-texts` asks the cache to keep a `PriceText`, a class that is not a view. The core refuses: the
answer is 500 `internal`, and the failure in the logs names `PriceText`. When the compiler of the language refuses it,
`program` ends with this refusal, which names `PriceText`.

## The witness that receives and sends webhooks

Its folder is `webhooks`. It has no users, and each route is public. Its folder `migrations` also holds the files that
`orbel add webhooks` and `orbel add jobs` write, `…_create_received_webhooks.sql` and `…_create_background_jobs.sql`.
The checks give `CARD_WEBHOOK_SECRET`, `WALLET_WEBHOOK_SECRET`, `BANK_WEBHOOK_SECRET` and `WEBHOOK_SENDING_KEY`.

An `Order` is an aggregate with `paid`, a whole number that starts at 0, a confirmation, and what it keeps of its last
payment: `method`, a text, empty at the start, and `tip`, a `Decimal`, 0 at the start. Its `id` is an identifier of
the core.

| Address | What it does |
| --- | --- |
| `POST /v1/orders` | Receives nothing. Places an order that is not confirmed, and answers 201 with its `id`, `paid`, `method` and `tip` |
| `GET /v1/orders/{orderId}` | Answers with `id`, `paid`, `method` and `tip` |
| `POST /v1/orders/{orderId}/confirm` | Confirms the order. Answers 204 |

Three services send a webhook when an order receives a payment. Each address declares one type, `payment.succeeded`, and
gives it to the same action. It receives `orderId`, required, `amount`, required, from 1 to 1000000, `method`, a text that
is `card` when it is absent, and `tip`, a `Decimal` that is 0 when it is absent. The action adds the amount to `paid`, and
keeps the two others. An order that is not confirmed refuses it with the conflict `order_not_confirmed`. A webhook
that is received answers 204.

| Address | Its secret | How the service signs |
| --- | --- | --- |
| `POST /v1/webhooks/cards` | `CARD_WEBHOOK_SECRET` | Standard Webhooks |
| `POST /v1/webhooks/wallets` | `WALLET_WEBHOOK_SECRET` | Standard Webhooks |
| `POST /v1/webhooks/bank` | `BANK_WEBHOOK_SECRET` | `BankSignature`, a class of the project, as in the page « Briques communes »: the header `Bank-Timestamp` holds the time in seconds, and `Bank-Signature` the HMAC-SHA256, in hexadecimal, of this time, a dot, and the body. The secret is the key as it is written. The body holds `id`, the number of the message, then `type` and `data`. The class reads it with the JSON of the webhook that the core gives, which keeps every digit |

The folder `faults`, in the folder of this witness, holds three other projects, each with its own `program` and its own
`migrations`. Each one is this witness with one difference in the line of `/v1/webhooks/cards`, and must refuse to start.
The refusal names this address. When the compiler of the language refuses one of them, `program` ends with this refusal.

| Folder | Difference |
| --- | --- |
| `no-type` | The line declares no type |
| `type-written-twice` | The line declares `payment.succeeded` twice |
| `value-in-address` | The address is `/v1/webhooks/cards/{shop}` |

`ages/received-webhooks.sql`, in the folder of this witness, holds SQL for PostgreSQL. It moves 29 days back every moment
that the core compares with the 30 days of a received webhook, for all the rows. A check runs it twice, while the server runs or once
it is stopped, and its effects add up.

A `Subscriber` is an aggregate with `url`, where it receives the webhooks of the project, `isActive`, true at the start,
and the number of its secret, 1 at the start. Its `id` is an identifier of the core. When the core records `WebhookGone`
for a subscriber, the project listens, and the subscriber is no longer active. The checks receive the webhooks on
`http`, on a port of the machine that `ALLOWED_PRIVATE_HOSTS` names.

| Address | What it does |
| --- | --- |
| `POST /v1/subscribers` | Receives `url`, required, up to 2000 characters. Adds a subscriber, and answers 201 with its `id` and `isActive` |
| `GET /v1/subscribers/{subscriberId}` | Answers with `id` and `isActive` |
| `POST /v1/subscribers/{subscriberId}/show-secret` | Answers 200 with `secret`, what `secretFor` of the core gives for this subscriber |
| `POST /v1/subscribers/{subscriberId}/renew-secret` | Adds one to the number of its secret. Answers 204 |
| `POST /v1/announcements` | Receives `text`, required, up to 70000 characters, and `isRefused`, false when it is absent. Sends the webhook `announcement.published`, whose data is an object with `text`, to each active subscriber. Then, when `isRefused` is true, refuses with the conflict `announcement_refused`. Answers 204 |

## The witness that accepts API keys

Its folder is `api-keys`. The core keeps the sessions and the API keys, and this project keeps its users, in a domain
`Users`, and its transfers, in a domain `Transfers`. Its folder `migrations` also holds the files that `orbel add auth`,
`orbel add api-keys` and `orbel add idempotency` write: `…_create_api_keys.sql`, `…_create_signature_nonces.sql` and
`…_create_idempotency_keys.sql` included. The checks give `API_KEY_PREFIX` and `ENCRYPTION_KEY`, except those that
expect a refusal without them.

- A user has a `role`: `seller` or `admin`. The guard `AdminOnly` reads it at each request, and lets the role
  `admin` in.
- The project recognizes a badge by itself, with its class `BadgeCallers`, which keeps the contract `Callers` of the core.
  A badge arrives in `Authorization: Badge`, then the `id` of a user of the project. With any other text, the class recognizes nobody.
- `ages` holds files of SQL for PostgreSQL, written for the tables of the core. A check runs `session-store.sql` after
  `migrate` and before the server starts: a session that is older than this moment is over. It runs each of the two others
  several times while the server runs, and their effects add up. The core must then follow what the database says.

| File of `ages` | What it does |
| --- | --- |
| `session-store.sql` | Moves to the day before the moment since when the core keeps the sessions at this place |
| `session-starts.sql` | Moves the start of every session one minute back |
| `last-uses.sql` | Moves the last use of every API key 50 minutes back, and leaves empty one that is empty |

| Address | Who can call it | What it does |
| --- | --- | --- |
| `POST /v1/users` | Everybody | Receives `role`, required. Answers 201 with the `id` of the new user |
| `POST /v1/users/{userId}/change-role` | Everybody | Receives `role`, required. Answers 204 |
| `POST /v1/users/{userId}/end-sessions` | A signed in user | Ends every session of this user with the core. Answers 204 |
| `POST /v1/users/{userId}/suspend` | A signed in user | Receives `seconds`, from 0 to 10, 0 when it is absent, and `isRefused`, false when it is absent. Ends every session of this user, then every API key with `revokeAll` of the core, and waits inside its transaction. It writes nothing about the user, who can sign in again. Then, when `isRefused` is true, refuses with the conflict `suspension_refused`. Otherwise it answers 204 |
| `POST /v1/sessions` | Everybody | The action `SignIn`. Receives `userId`, required, and opens a session for it without a password, as in the witness `request-order`. The route says `limitSignInAttempts('userId')` |
| `GET /v1/profiles/current` | A signed in user, or an API key | Answers with the `id` of the caller |
| `GET /v1/private-profiles/current` | A signed in user | The same action |
| `POST /v1/profiles/current/close` | A signed in user. The route says `recentLogin` | Answers 204, and changes nothing |
| `POST /v1/admin-greetings` | The guard `AdminOnly`, with a session or an API key | Answers 204 |
| `GET /v1/badge-profiles/current` | A signed in user, or a badge | The same action as `GET /v1/profiles/current` |
| `POST /v1/badge-admin-greetings` | The guard `AdminOnly`, with a session or a badge | Answers 204 |
| `POST /v1/transfers` | A signed in user, or a signed request | Receives `amount`, an integer, required. The route also says `header('X-Reference', 'reference')`: a text, `null` by default, which changes nothing. Stores a transfer of the caller, then answers 201 with its `id` and `amount`. An amount under 1 is refused with the conflict `empty_transfer`, inside the transaction |
| `GET /v1/transfers` | A signed in user, or a signed request | A page of the transfers of the caller, with the same fields |
| `GET /v1/transfers/{transferId}` | A signed in user, or a signed request | One transfer of the caller |

The four addresses of `/v1/api-keys` come from the core, because some routes accept a program. The routes of the
transfers say `accepts(SignedRequests)`, the two that accept an API key say
`accepts(ApiKeys)`, and the two that accept a badge say `accepts(BadgeCallers)`.

Beside this folder, `plain-api-keys` holds the same project without its domain `Transfers`, with its own `program` and
`migrations`: no route accepts a signed request.

## The witness that stores files

Its folder is `files`. The core keeps the sessions, and this project keeps its documents, in a domain `Documents`. A
document is an aggregate with an identifier, its owner and one `FileId`, which its repository saves. Its folder
`migrations` also holds the files that `orbel add auth`, `orbel add idempotency` and `orbel add files` write. It does not hold those of `orbel add jobs`, and the worker must run without them. The
checks give `IDEMPOTENCY_STORE=database`.

The checks read the folder `data/files`, where the core keeps the files without any setting. Each file is there once,
whole and unchanged, under any name that is not the one of the caller. The API itself erases, in a few seconds, the file
of an action that refuses or fails, and one that another file replaces. The worker erases, when it looks at them, the
files of `remove-file` and `remove`, and those that a killed server left. A file that is erased is `file_not_found`.

Some checks give `FILE_STORE=s3`, the five settings `S3_…` and `ALLOWED_PRIVATE_HOSTS`. Their bucket exists and is empty, on a service that
speaks like Amazon S3, in the region `auto`. It answers on `http`, on a port of the machine, and the name of the bucket
is the first part of the path. Each file is there once, whole and unchanged, and right after the answer the
whole folder of the project holds none, not even a temporary one. The worker receives the same settings. S3 is cut for a
moment in one check, and the worker goes on by itself. Other checks cut or freeze S3 before a request, or before
`migrate` and the start. Other ones start the witness with a setting missing or wrong, which it refuses, or with the settings `S3_…`
alone, which change nothing.

`ages/sqlite/files.sql`, `ages/postgresql/files.sql` and `ages/mysql/files.sql` hold SQL written for the tables of the core,
one for each database. Each one moves 23 hours back every moment that the core compares with the 24 hours of a file that no
action kept, for all the files. A check runs the file of its database as a migration, while no server runs.

An action that receives `outcome` ends with it, once it has done and saved everything else: `done` changes nothing,
`refused` is the conflict `document_refused`, `failed` fails in the same way as the action of `POST /v1/failures`, and
`slow` waits 10 seconds. It is `done` when it is absent.

| Address | What it does |
| --- | --- |
| `POST /v1/sessions` | The same as in the witness `request-order` |
| `POST /v1/documents` | Receives a form with `file`, a PDF or a PNG image of 1 megabyte at most, and `outcome`. Creates a document of the caller with this file. Answers 201 with the `id` of the document, then the `name`, the `type` and the `size` in bytes that the action received with the file. A core may keep only the end of a name that is a path |
| `POST /v1/archives` | The same with a `file` whose type is `application/zip`. The field says no size |
| `POST /v1/pictures` | The same with a `file` that is a JPEG, PNG, GIF, WebP or SVG image, or a PDF, of 1 megabyte at most |
| `GET /v1/pictures/{documentId}/file` | A public route of file: gives the `FileId` of a document, whoever its owner is |
| `POST /v1/reports` | Receives a JSON body with `content`, a text, required, and `outcome`. The action makes a `FileContent` named `report.csv`, of the type `text/csv`, with this content, adds it with `Files`, and creates a document with it. Answers as `POST /v1/documents` |
| `GET /v1/documents/{documentId}/file` | A route of file: gives the `FileId` of a document of the caller. The document of somebody else does not exist: `document_not_found` |
| `POST /v1/documents/{documentId}/replace-file` | Receives the same form as `POST /v1/documents`, but `file` is optional. Saves the document with this file instead of its own, and changes nothing without a file. Answers 204 |
| `POST /v1/documents/{documentId}/share-file` | Receives `outcome`. Creates another document of the caller with the `FileId` of this one, and saves it. The core refuses it |
| `POST /v1/documents/{documentId}/remove-file` | Receives `outcome`. Calls `remove` of `Files` with the file of the document, and does not save the document. Answers 204 |
| `POST /v1/documents/{documentId}/remove` | Receives `outcome`. Removes the document with its repository, and calls nothing of `Files`. Answers 204 |

Each address asks for a session, except `POST /v1/sessions` and the file of a picture. The document of somebody else is `document_not_found` for
all of them.

The folder `faults/guarded-public-file` of this witness is a copy of it, whose public route of file also names a guard: the
class `EveryUser`, which says yes to every user. It works when it is copied alone. The refusal names the address of the
route. When the compiler of the language refuses it, `program` ends with this refusal, which names the address too.

The folders `largest-limits` and `faults/file-size` are two more copies, each with its own `program` and its own
`migrations`. The field of `POST /v1/archives` accepts 50 megabytes in the first one, and 51 in the second one, which must
refuse to start. The refusal gives the limit, `50`.

## The witness that does background work

The folder `jobs` holds four domains: three of them listen to the first one. Its folder `migrations` also holds
the file that `orbel add jobs` writes. Every route is public.

An `Order` is an aggregate of the domain `Orders`. When it receives a note, it records the event `OrderNoteAdded`, with
`orderId`, `text` and `position`, 1 for its first note. No listener reads `position`.

| Address | What it does |
| --- | --- |
| `POST /v1/orders` | Creates an order, and answers 201 with its `id` |
| `GET /v1/orders/{orderId}` | Answers 200 with its `id` and its `noteCount`, the number of notes that it received, from the column `note_count` of the table `orders`: a check adds a migration that changes it |
| `POST /v1/orders/{orderId}/notes` | Receives `text`, required, up to 200 characters, and `isRefused`, false when it is absent. Adds the note to the order and stores it. Then, when `isRefused` is true, refuses with the conflict `note_refused`. Answers 204 |
| `GET /v1/printed-pages/{orderId}` | Answers 200 with `texts`, the texts that are printed for this order, in the order of their printing, with a comma between two of them, and `callerId`, the identifier of the caller of the last printing. Both are empty when nothing is printed |
| `GET /v1/note-counts/{orderId}` | Answers 200 with `total`, the number of notes that are counted for this order, 0 when there is none |
| `POST /v1/printer-states` | Receives `state`: `ready`, `jammed` or `locked`. Changes the state of the only printer, which is ready at the start. Answers 204 |

In the domain `Statistics`, the action `CountNote` listens to `OrderNoteAdded`. It adds one to the total of the order, with a limit
of 6 seconds.

In the domain `Printing`, the action `PrintNote` listens to `OrderNoteAdded` too, with a limit of 6 seconds. It receives
`orderId` in a type of its own domain. The printer belongs to this domain. In one transaction, the action reads the state
of the printer, does what the text of the note asks, then adds a new `PrintedText`, an aggregate that is never changed.
The texts of an order keep the order of their printing.

| Text | What it asks |
| --- | --- |
| `fragile` | Fails with an error that is not a refusal, when the printer is jammed. Refuses with the conflict `printer_locked`, when it is locked |
| `slow` | Writes the event `printer.busy` in the logs, at the level `info`, then waits 4 seconds. The line is out before the wait |
| `endless` | Does the same, but waits 10 minutes, unless the printer is ready |
| `deadly` | Writes the event `printer.broken` in the logs, at the level `error`, then kills its own process, as a lack of memory would do. The line is out before the end |
| `missing` | Reads a `PrintedText` with the `get` of its repository, for an identifier just created, which no printed text has. The action lets the error of the core pass, and writes no refusal of its own |

These waits stop when the core interrupts the job. Any other text asks for nothing.

In the domain `Archives`, the action `ArchiveNote` listens to `OrderNoteAdded` too, with a limit of 6 seconds and at
most 3 at the same time: `concurrency(3)`. It adds a new `ArchivedNote`, with the order and the text. When the text is
`bulky`, it first writes the event `archive.busy` in the logs, at the level `info`, then waits 4 seconds. The line is out
before the wait.

One check hides the table `background_jobs` of the core for a moment, under another name, while `serve` runs.

Five folders each hold another version of this witness, with its own `program` and its own copy of the same `migrations`,
not a link: a check adds a file to one of them. When a domain is missing, its tables stay. The checks run this witness and
one of the first three versions on the same database. Each of the five works when it is copied alone. When `migrate`
refuses because of a job, its message contains the name of the action, such as `PrintNote`.

| Folder | What changes |
| --- | --- |
| `jobs/without-statistics` | It has no domain `Statistics` |
| `jobs/without-printing` | It has no domain `Printing` |
| `jobs/with-note-language` | The event `OrderNoteAdded` also has `language`, a text, and `PrintNote` receives it, required, and does nothing with it. The orders give it the text `en` |
| `jobs/in-any-order` | `PrintNote` does not wait for the previous events: `anyOrder()` |
| `jobs/delayed-printing` | `PrintNote` comes 2 seconds after each event: `after('2 seconds')` |

## The witness that acts at fixed times

The folder `schedules` holds two domains, `Meters` and `Invoices`. Its folder `migrations` also holds the file that
`orbel add jobs` writes. Every route is public.

| Address | What it does |
| --- | --- |
| `POST /v1/meter-states` | Receives `state`: `ready`, `slow` or `broken`. Changes the state of the meter `main`, which is ready at the start. The two others have no state. Answers 204 |
| `GET /v1/readings` | A page of the readings, the last created first. Each has `meter`, `scheduledFor`, the time of the schedule that asked for it, and `callerId`, the identifier of the caller |
| `POST /v1/invoices` | Receives `isBlocked` and `isCancelled`, each false when it is absent. Creates an invoice that has no reminder, and answers 201 with its `id` and its `reminderCount` |
| `GET /v1/invoices/{invoiceId}` | Answers 200 with the same fields |
| `POST /v1/invoices/{invoiceId}/unblock` | The invoice is not blocked any more. Answers 204 |

| Action | When | What it does |
| --- | --- | --- |
| `ReadMeter` | Every minute, with a limit of 2 minutes | Reads the state of the meter, then adds a reading of the meter `main`. When the meter is slow, it first writes the event `meter.busy` in the logs, at the level `info`, then waits 90 seconds. The line is out before the wait. When the meter is broken, it writes the event `meter.broken`, at the level `error`, and fails with an error that is not a refusal |
| `RecordEvenHour` | Each minute of the hours 0, 2, 4 to 22, in the time zone `Asia/Tokyo` | Adds a reading of the meter `even-hours` |
| `RecordOddHour` | Each minute of the hours 1, 3, 5 to 23, in the time zone `Asia/Tokyo` | Adds a reading of the meter `odd-hours` |
| `RemindInvoice` | Every minute, once for each invoice that has no reminder yet | Adds one to `reminderCount`. Refuses a cancelled invoice with the conflict `invoice_cancelled`. Fails with an error that is not a refusal, when the invoice is blocked |

A reading is an aggregate that is never changed. The three actions that add one receive `scheduledFor`.

The query that `RemindInvoice` names gives every invoice that has no reminder, cancelled or not, in the order of
their `id`. The project puts no limit on it. The file `many-invoices.sql`, for PostgreSQL, creates 100,010 invoices that
have no reminder. Their `id` are `00000000-0000-7000-8000-000000000001`, then `…002`, and so on. All are cancelled, except
the first one.

The folder `schedules/on-even-minutes` is another version of this project, with its own `program` and its own `migrations`. Only
the schedule of `ReadMeter` is not the same: `*/2 * * * *`. It works when it is copied alone: nothing in it is a link. The
checks run the workers of both versions together, on one database.

In `schedules/faults/two-schedules`, a copy of this witness, a second line gives `ReadMeter` another schedule, every 2 minutes.

## The witness that has settings of its own

The folder `project-settings` holds one domain, `Deliveries`, which has no table. Its `migrations` hold the files of
`orbel new`, `orbel add jobs` and `orbel add feature-flags`, and from step 13 it has its `approved.json`. A class of its infrastructure reads three
settings when it is built, with the words that the core gives for this, and catches nothing:

| Setting | What it is |
| --- | --- |
| `DELIVERY_URL` | A text |
| `DELIVERY_ATTEMPTS` | A whole number from 1 to 5 |
| `DELIVERY_IS_TEST` | `true` or `false` |

`GET /v1/delivery-settings` is public, and answers 200 with what this class read: `url`, `attempts`, a number, and
`isTest`, true or false.

## The witness `services`

A project that only calls other services, with the client of the core. The settings name each service in
`ALLOWED_PRIVATE_HOSTS`. Each route is public, and out of a transaction. This witness has no users, and creates no table of
its own.

`POST /v1/calls` calls a service once, and answers 200 with `{ "status": 200, "body": "…" }`: what the service answered.
`POST /v1/long-calls` does the same, on a route that says `timeout('20 seconds')`.

| Field | Type | Required | What it says |
| --- | --- | --- | --- |
| `method` | `GET`, `HEAD`, `POST`, `PUT`, `PATCH` or `DELETE` | Yes | The method of the call |
| `url` | Text | Yes | The address of the call |
| `headers` | List of `{ "name": "…", "value": "…" }` | No, none | The headers that the project gives, as they are |
| `body` | One of the values below | No, `none` | The body of the call |
| `hasFallback` | Yes or no | No, no | When no, the project catches nothing. When yes, the gateway catches `ServiceUnavailable`, and the answer is `{ "status": 0, "body": "fallback" }` |

The text of each body is `Café & co`, in UTF-8:

| `body` | What the project gives to the client |
| --- | --- |
| `none` | Nothing |
| `json` | The JSON object `{ "text": "Café & co" }` |
| `form` | A form with the field `text` |
| `file` | The file `letter.txt`, of the type `text/plain`, in the field `document` |
| `text` | The text, with the type `text/csv` |
| `json_and_form` | The JSON object, and the form too |

Where the language lets nobody write a call, such as one with two bodies, the action fails as the one of
`POST /v1/failures`, and calls nothing.

`GET /v1/deliveries` receives `url` in its query, asks this address with `GET`, and reads the answer with a type of the
project that has these fields. The project gives no other name to them, and catches nothing. The answer has the first five
fields, and `labelCount`, how many `labels` there are. `price` is a text without a useless zero: `"0.1"` for `0.10`. When the
service gives `null` in a field that is not required, the core puts the default: the project does nothing for it.

| Field | Type | Required |
| --- | --- | --- |
| `trackingNumber` | Text | Yes |
| `grams` | Whole number | Yes |
| `note` | Text | No, `null` by default |
| `price` | `Decimal` of the core | No, `null` by default |
| `currency` | Text | No, `EUR` by default |
| `labels` | List of `{ "text": "…" }` | No, empty by default. `text` is required |

## The witness `background-calls`

A project that calls other services in its background work. Its folder `migrations` also holds the file that
`orbel add jobs` writes. The settings name each service in `ALLOWED_PRIVATE_HOSTS`. Every route is public.

Its folder `ages` holds two files of SQL for PostgreSQL, written for the table of the jobs. A check runs them several times
while the worker runs. They change every job that waits for its next try, and no other one: not one that a worker does, nor
one that is set aside.

| File of `ages` | What it does |
| --- | --- |
| `next-tries.sql` | Makes the next try due now |
| `first-tries.sql` | Moves the moment of the first try one hour back. Its effects add up |

| Address | What it does |
| --- | --- |
| `POST /v1/calls` | Keeps a new `Call`, which records an event, and answers 201 with its `id` |
| `GET /v1/answers/{callId}` | Answers 200 with `count`, how many answers are kept for this call, and `bytes`, the size of the body of the first one. Both are 0 when there is none |

`POST /v1/calls` receives:

| Field | Type | Required | What it says |
| --- | --- | --- | --- |
| `method` | `GET`, `POST` or `PATCH` | Yes | The method of the call |
| `url` | Text | Yes | The address of the call |
| `nextUrl` | Text | No, empty | An address that the same job calls after the first one, with the same method |
| `idempotencyKey` | Text | No, empty | When it is not empty, the project gives it itself in the header `Idempotency-Key` of its calls |
| `isLong` | Yes or no | No, no | Whether the call needs more time and more room. Then only `url` counts |
| `keepsEachAnswer` | Yes or no | No, no | Whether the job keeps the answer of each address at once, and calls it no more in another try |

`Call` belongs to the domain `Calls`. It records the event `CallRequested`, with `callId` and all these fields except
`isLong`. When `isLong` is true, it records `CallRequestedWithMoreTime` instead, with `callId` and `url` only.

`Answer` belongs to the domain `Services`: it has the identifier of the call, the address and the size of the body. Two
actions of this domain listen to the events, both outside a transaction:

| Action | Limit of the job | What it does |
| --- | --- | --- |
| `SendCall` | 6 seconds | Calls `url`, then `nextUrl` when there is one, without a body. Then keeps one `Answer`, the one of `url`. When `keepsEachAnswer` is true, it keeps an `Answer` after each call instead, and skips an address that already has one |
| `SendLongCall` | 40 seconds | Calls `url` with `POST` and without a body, with 30 seconds and 3 MB for this call: `withTimeout` and `withMaxMegabytes`. Then keeps the `Answer` |

An `Answer` is kept in a unit of work. No action catches the error of a service.

## The witness `notifications`

A project that writes to its customers. Its folder `migrations` also holds the file that `orbel add jobs` writes. Every
route is public. The settings name each company in `ALLOWED_PRIVATE_HOSTS`.

| Address | What it does |
| --- | --- |
| `POST /v1/orders` | Receives `phone`, a text that can be absent. Keeps a new `Order`, and answers 201 with its `id` |
| `POST /v1/orders/{orderId}/phones` | Receives the same field. Changes the phone number of the order, or takes it away, and answers 204 |
| `POST /v1/orders/{orderId}/shipments` | Receives nothing. Adds 1 to the shipments of the order, which records the event `OrderShipped`, and answers 204 |
| `POST /v1/orders/{orderId}/payments` | Receives nothing. The order records the event `OrderPaid`. Answers 204 |
| `GET /v1/shipment-counts/{orderId}` | Answers 200 with `total`, how many times `OrderShipped` was listened to for this order |

`Order` belongs to the domain `Orders`. It has its phone number and the number of its shipments. Both events have only
`orderId`. The domain `Statistics` listens to `OrderShipped`, and keeps one line for each.

Two notifications of `Orders` read the phone number of the order with its `Queries`. Without a number, `to` is null:

| Notification | Event | Channels | Text |
| --- | --- | --- | --- |
| `OrderShippedNotification` | `OrderShipped` | SMS, and `toWhatsapp`, a channel that the project adds | `Your order {orderId} left.` |
| `OrderPaidNotification` | `OrderPaid`, `within('3 seconds')` | SMS | `Your order {orderId} is paid.` |

The message of `toWhatsapp` is `WhatsappMessage`, a class of the project in the layer `application` of the domain
`Notifications`, with `to` and `text`. The faulty projects have it at the same place.

The jobs of `OrderShippedNotification` have a limit of 20 seconds.

Five companies carry the messages. Each class receives its setting in its constructor, and catches nothing. To send, it
calls the address of this setting with `POST` and the JSON `{ "to": "…", "text": "…" }`:

| Class | Setting |
| --- | --- |
| `AlphaSms` | `ALPHA_SMS_URL` |
| `BetaSms` | `BETA_SMS_URL` |
| `GammaSms` | `GAMMA_SMS_URL` |
| `MetaWhatsapp` | `META_WHATSAPP_URL` |
| `DeltaSms` | `DELTA_SMS_URL` |

`DeltaSms` makes two calls for each message, as a company that wants a token does. The first one asks for the token: it
goes to the same address, with `POST` and the JSON `{ "ask": "token" }`. The witness does not read the body of the answer.
When this call fails, the error goes up, and no message is sent. The second call sends the message, and nothing is called
after it.

`Channels` has these lines for the SMS, in this order, and one for `toWhatsapp`, with `MetaWhatsapp`:

| `forPrefix` | Companies | How they share the messages |
| --- | --- | --- |
| `+225` | `AlphaSms`, `BetaSms` | `failover` |
| `+226`, `+2257` | `AlphaSms`, `BetaSms`, `GammaSms` | `weights` 3, 2 and 1 |
| `+227` | `AlphaSms`, `BetaSms`, `GammaSms` | `sticky` |
| `+229` | `DeltaSms`, `AlphaSms` | `failover` |
| None | `AlphaSms`, `BetaSms`, `GammaSms` | Each has its turn |

The folder `notifications/faults` holds other projects, each with its own `program` and its own `migrations`. Each one
also works when it is copied alone. It is the project `notifications`, with the same line for `toWhatsapp` and other
lines for the SMS:

| Folder | Lines for the SMS |
| --- | --- |
| `no-company` | None |
| `two-lines` | One with `AlphaSms`, one with `BetaSms`, both without `forPrefix` |
| `too-many-weights` | `AlphaSms` and `BetaSms`, with the `weights` 3, 2 and 1 |
| `too-few-weights` | `AlphaSms` and `BetaSms`, with one weight, 3 |
| `failover-and-weights` | `AlphaSms` and `BetaSms`, with `failover`, then the `weights` 1 and 1 |
| `failover-and-sticky` | `AlphaSms` and `BetaSms`, with `failover`, then `sticky` |
| `sticky-and-weights` | `AlphaSms` and `BetaSms`, with `sticky`, then the `weights` 1 and 1 |
| `prefix-on-last-line` | `AlphaSms`, only for `+225` |
| `wrong-company` | `MetaWhatsapp`, which does not carry SMS |

`notifications/faults/scheduled-notification` is one more of these projects, with the same lines as `notifications` for
the SMS. The domain `Orders` has one more notification there, `ShopOpeningNotification`. Its only channel is `toSms`, which
receives no field of an event: `to` is `+22890000000`, and `text` is `The shop is open.` No event leads to it. The file
`OrderSchedules`, in the `EntryPoints` of `Orders`, holds one line,
`Schedule::daily('08:00', ShopOpeningNotification::class)`.

`no-company` must refuse to start in production. With `ENVIRONMENT=local` it starts, and its worker shows the text of
each SMS in its terminal. The others must always refuse to start. When the compiler of the language refuses one of
them, `program` ends with this refusal.

## The witness `push`

The project `accounts` with what `orbel add jobs` and `orbel add push` write in `migrations`, the last one in the file
`…_create_push_devices.sql`, and one more domain, `Reminders`. Its `expiry/sessions.sql` also moves the end of a session
where the core keeps a copy of it for a device. `POST /v1/reminders` is for a signed in user, and receives nothing. It keeps a new `Reminder` of this user, which
records the event `ReminderWritten` with only `reminderId`, and answers 201 with its `id`. `ReminderNotification` listens
to this event. Its only channel is `toPush`: `to` is the identifier of the user, `title` is `Reminder`, and `text` is
`Reminder {reminderId} is waiting.`

Two classes carry the pushes, `AlphaPush` with the setting `ALPHA_PUSH_URL`, and `BetaPush` with `BETA_PUSH_URL`. To send,
each one calls the address of its setting with `POST` and the JSON `{ "to": "…", "title": "…", "text": "…" }`, where `to` is
one device. When the answer is 404 with the JSON `{ "error": "unregistered" }`, it throws `UnknownDevice`. It lets every
other error go up as it is, also when the answer has no JSON. `Channels` has one line for the pushes, with `AlphaPush`. The settings name both companies in
`ALLOWED_PRIVATE_HOSTS`.

The folder `push/two-companies` holds the same project, which works when it is copied alone: its line
has `AlphaPush`, then `BetaPush`. The folder `push/faults` holds other ones, each with its own `program` and its own
`migrations`. Each one also works when it is copied alone, has another line, and must refuse to start. When the compiler of the language refuses one of them, `program` ends with this refusal.

| Folder | Line for the pushes |
| --- | --- |
| `no-company` | There is no file `Channels`. It must refuse to start in production |
| `failover` | `AlphaPush` and `BetaPush`, with `failover` |
| `weights` | `AlphaPush` and `BetaPush`, with the `weights` 1 and 1 |
| `sticky` | `AlphaPush` and `BetaPush`, with `sticky` |
| `for-prefix` | `AlphaPush` and `BetaPush`, only for `+225` |
| `wrong-company` | `AlphaSms` of the witness `notifications`, which does not carry pushes |

One check starts `push/two-companies`, then `push` on the same database: both folders `migrations` hold the same files.

The folder `push/own-phones` holds the project `push` of a team that keeps the phones itself. It works when it is copied
alone, and needs no folder `expiry`. Nobody ran `orbel add push` there: `migrations` holds a file of the project for its
phones instead of `…_create_push_devices.sql`. All that follows is in the domain `Notifications`.

- `POST /v1/phones` is for a signed in user. It receives `deviceId`, and `provider`, which is optional. The project keeps
  this phone for this user, takes any `provider`, and answers 204.
- `SqlPushAddresses`, in the layer `infrastructure`, follows the contract `PushAddresses`. `listByUser` gives every phone of
  the user, with the `provider` that the project received, and none when it received none. `forget` removes this phone.
- It does not remove the phones when a session ends: no check asks for it. A real project must do it.

The folder `push/own-phones-and-two-companies` holds the same project, which works when it is copied alone too: its line has
`AlphaPush`, then `BetaPush`.

## The witness `emails`

A project that writes to its guests by e-mail, with the SMTP of the core and no class for a company. Its folder
`migrations` also holds the file that `orbel add jobs` writes.

`POST /v1/invitations` is public. It receives `email`, `subject` and `text`, three texts of up to 1,000 characters that the
project takes as they are, line breaks included. It keeps a new `Invitation`, which records the event `InvitationCreated`
with only its identifier, and answers 201 with its `id`. `InvitationNotification` listens to this event. Its only channel
is `toEmail`: it reads the invitation with the `Queries`, and gives these three texts to the `EmailMessage`.

`EMAIL_URL` is `smtps://shop:s3cret%40of-the-mail@127.0.0.1:41025`, with another port each time, and `EMAIL_FROM` is
`shop@example.com`. The password holds an `@`, written `%40` as in any address. `ALLOWED_PRIVATE_HOSTS` names this server
with its port, even when `EMAIL_URL` has none. `SSL_CERT_FILE` names a file in the PEM format: the certificate of the only
authority to trust. `program` makes the language trust it with the usual setting of this language, and gives nothing about
it to the core.

Some checks change these settings, and the project does nothing for them:

- The address begins with `smtp://`. The server encrypts when the core asks for it with `STARTTLS`, refuses to do it,
  or cannot encrypt.
- The address has no port. The server then listens on the port 465 with `smtps://`, and 587 with `smtp://`.
- `EMAIL_FROM` is `Épicerie de Grâce <shop@example.com>`.
- The server shows a certificate of another authority, or one for another name.
- `EMAIL_URL` or `EMAIL_FROM` is absent or badly written, and the project must refuse to start.

These checks give no `SSL_CERT_FILE`: the one with a server that cannot encrypt, those where the project must refuse to
start, and one with `ENVIRONMENT=local` and neither `EMAIL_URL` nor `EMAIL_FROM`, where the worker shows the text of the
e-mail in its terminal.

## The witness `auth`

A project whose users sign in with a password, or with a code that arrives by e-mail. It is the domain `Users` that
`orbel add auth` writes, without the roles, and with the package `auth`. Its file `SignInMethods` holds one line,
`SignInMethod::emailOtp()`. Its folder `migrations` also holds the files that `orbel add auth` and `orbel add jobs` write.
They also hold the file that `orbel add idempotency` writes.

- A user has an `email`, with the format and the refusals of the witness `accounts`, and a password that can be absent.
  Without one, the user is invited.
- `POST /v1/users` is public. It receives `email` and `password`, which is optional, and answers 201 with the `id` of the
  user.
- `POST /v1/sessions` is the sign in with a password of the witness `accounts`. A user without a password gets the refusal
  of a wrong password.
- The project gives its other addresses to the actions of the package: `POST /v1/password/forgot` to `ForgotPassword`,
  `POST /v1/password/reset` to `ResetPassword`, `POST /v1/password/change` to `ChangePassword`, `POST /v1/email/change` to
  `ChangeEmail` and `POST /v1/email/confirm` to `ConfirmEmail`. They answer 202, 204, 204, 202 and 204. The first two are
  public.
- The class `AuthUserProvider` follows `UserProvider`, and no class follows `UserCreator`. A user who does not exist is
  the refusal `user_not_found`, with the status 404.
- `ages` holds files of SQL for PostgreSQL: `session-store.sql` and `session-starts.sql`, which do and are used as in the
  witness `api-keys`, and `codes.sql`, which makes every code one minute older while the server runs.

The checks give the settings of the witness `emails`, with the same mail server. They also give `AUTH_KEY` and
`SERVICE_NAME`, and for some of them `OTPS_PER_IP` or `IDEMPOTENCY_STORE`. The e-mail of a code holds
the value of `SERVICE_NAME`, the number `10` in digits, and only one group of 8 digits: the code. The e-mail that tells the
old email about a change holds no group of 8 digits.

The folder `auth/pins` holds another project, which works when it is copied alone: it has its own `program`, `migrations`
and `ages`. It is the project `auth` with a second line in `SignInMethods`, `SignInMethod::pin()`. The witness `auth`
itself has no PIN.

The folder `auth/mfa` holds a third project, which works when it is copied alone too. It is the project `auth/pins` with a
third line, `SignInMethod::mfa()->exceptAfter(SignInWithPin::class)`, and with what `orbel add auth --with mfa` writes.

- Its folder `migrations` holds the files of `auth/pins`, with the same names, and others after them: one check starts
  `auth/pins`, then `auth/mfa` on the same database.
- `POST /v1/users/{userId}/reset-mfa` is public, and names the action `ResetMfa` of the package. It answers 200 with
  the `enrollmentCode` that this action gives. The checks also run this action with `./program run`.
- Some checks start two servers on the same database, each with its own order of the keys in `AUTH_KEY`.
- The project writes two sign ins, `SignInWithBadge` at `POST /v1/badge-sessions` and `SignInWithPinPad` at
  `POST /v1/pin-pad-sessions`. Both are public, receive `userId`, count the tries with `limitSignInAttempts('userId')`, and
  open a session of this user without another proof: they answer 201 with the session, or 202 with the sign in that waits.
  Only the route of the first one says `withoutMfa()`.
- `ages` holds two more files for PostgreSQL. `waiting-sign-ins.sql` makes every sign in that waits one minute older, and
  `enrollment-codes.sql` makes every code of the team one hour older.

The folder `auth/sms` holds a fourth project, which works when it is copied alone too: it has its own `program`,
`migrations` and `ages`. It is the project `auth` with a second line in `SignInMethods`,
`SignInMethod::smsOtp('CI', 'CA', 'FR')->perDay(12)`. Its file `Channels` holds one line, `Channel::sms(AlphaSms::class)`,
with this class of the witness `notifications` and its setting `ALPHA_SMS_URL`. `ALLOWED_PRIVATE_HOSTS` then names this
company and the mail server. The package gives the addresses `POST /v1/phone/change` and
`POST /v1/phone/confirm`. The SMS of a code holds what its e-mail holds. The SMS that tells the old phone about a change
holds no group of 8 digits.

The folder `auth/new-accounts` holds a fifth project, which works when it is copied alone too. It is the project
`auth/sms`, with `createsAccount()` on its two lines. Its class `AuthUserCreator` follows `UserCreator`: it keeps a new user
without a password, with the email that it receives. A user who came with a phone has no email. When another user has this
email already, `create` lets the refusal of the project through.

The folder `auth/passkeys` holds a sixth project, which works when it is copied alone too. It is the project `auth` with a
second line in `SignInMethods`, `SignInMethod::passkey()`. The checks give `PASSKEY_DOMAIN`, `ALLOWED_ORIGINS` and
`PASSKEY_ANDROID_CERTIFICATES`, or none of them with `ENVIRONMENT=local`. Without this last setting, `PASSKEY_DOMAIN` that
is absent, or that holds an address, must stop the start. `ages` holds one more file for PostgreSQL,
`passkey-challenges.sql`: it makes every request to sign with a passkey one minute older, to add it or to sign in.

The folder `auth/passkeys-with-mfa` is the project `auth/passkeys` with a third line,
`SignInMethod::mfa()->exceptAfter(SignInWithPasskey::class)`, and with what `orbel add auth --with mfa` writes. Its folder
`migrations` holds the files of `auth/passkeys`, with the same names, and others after them: one check starts the first
project, then this one on the same database.

The folder `auth/passkeys-as-only-line` holds an eighth project, which works when it is copied alone too. It is the project
`auth/passkeys` with `SignInMethod::passkey()` as its only line, and with three routes: `POST /v1/sessions` to `SignIn`,
`POST /v1/users` to `CreateUser`, and `POST /v1/users/{userId}/suspend` to `SuspendUser`. This last action, for a signed in
user, ends every session of the user with the class `Sessions`, and answers 204. It never opens one: it is not a way to
sign in. The project must start, because the password opens the first session.

The folder `auth/google-and-apple` holds a ninth project, which works when it is copied alone too. It is the project
`auth` with three lines in `SignInMethods`: `emailOtp()`, `google()->createsAccount()` and `apple()->createsAccount()`. Its
class `AuthUserCreator` is the one of `auth/new-accounts`: a user can have no email. `ages` holds one more file for
PostgreSQL, `id-token-nonces.sql`, which makes every nonce one minute older.

- The checks give `GOOGLE_CLIENT_IDS`, `APPLE_CLIENT_IDS`, `APPLE_TEAM_ID`, `APPLE_KEY_ID` and `APPLE_PRIVATE_KEY`, which
  holds the whole file `.p8`, with its lines, or with `\n` in their place for one check. The start must refuse the
  absence of each one, except the three last ones with `ENVIRONMENT=local`.
- No setting changes the address of Google or of Apple. The names `accounts.google.com`, `www.googleapis.com` and
  `appleid.apple.com` lead to the machine of the checks, as the [README](README.md#play-google-and-apple) says, and
  `ALLOWED_PRIVATE_HOSTS` names them with the port 443. The checks answer there at the real addresses:
  `https://www.googleapis.com/oauth2/v3/certs` and `https://appleid.apple.com/auth/keys` for the keys, and
  `/.well-known/openid-configuration` of both issuers for the discovery document of OpenID Connect. One check makes the
  addresses of the keys answer 503. `SSL_CERT_FILE` holds the authority of their certificates.

The folder `auth/google-for-known-users` holds a tenth project, which works when it is copied alone too. It is the project
`auth/google-and-apple` with `SignInMethod::google()` as its only line, without `createsAccount()`, and without
`AuthUserCreator`. Its routes are `POST /v1/sessions` to `SignIn`, `POST /v1/users` to `CreateUser`, and
`POST /v1/users/{userId}/suspend` to `SuspendUser`.

`auth/google-and-apple`, `auth/google-with-mfa`, `auth/google-and-devices` and `auth/without-google-and-apple` have three
routes more, for a signed in user:

| Route | Answers |
| --- | --- |
| `POST /v1/users/{userId}/suspend` | Receives nothing. Keeps that this user is suspended, ends every session of this user, then answers 204. From then on, `checkCanSignIn` refuses with the conflict `user_suspended` |
| `POST /v1/users/{userId}/resume` | Receives nothing. The user can sign in again. Answers 204 |
| `POST /v1/users/{userId}/erase` | Receives `isRefused`, false when it is absent. In one transaction, ends every session of the user, removes all that the package keeps with `$credentials->removeAll(...)`, and deletes the user, then answers 204. When `isRefused` is true, it refuses with the conflict `erasure_refused` inside the transaction, once all this is done: nothing is erased |

- In every project with Google or Apple, the class that follows `UserProvider` answers `hasPassword` from the password that
  the user keeps.
- With an ID token of Apple, the checks can send `authorizationCode` to `POST /v1/id-token-sessions`. They play
  `https://appleid.apple.com/auth/token`, which gives a refresh token once for each code, and
  `https://appleid.apple.com/auth/revoke`, and can leave a request without an answer.
- These two addresses check who asks. `client_id` is the application that the ID token names. `client_secret` is a JWT that
  `APPLE_PRIVATE_KEY` signs with `ES256`, with `APPLE_KEY_ID` as `kid`, `APPLE_TEAM_ID` as `iss`, the application as `sub`,
  the text `https://appleid.apple.com` as `aud`, and `iat` and `exp` in whole seconds, with 15,777,000 seconds at most
  before the end.

The folder `auth/google-with-mfa` holds an eleventh project, which works when it is copied alone too. It is the project
`auth/google-and-apple` with a fourth line, `SignInMethod::mfa()`, and with what `orbel add auth --with mfa` writes.

The folder `auth/google-and-devices` holds a twelfth project, which works when it is copied alone too. It is the project
`auth/google-and-apple`, but the four lines of its `SignInMethods` are `smsOtp('CI', 'CA', 'FR')->perDay(12)`,
`google()->createsAccount()`, `passkey()` and `pin()`, with their tables. It has no line for Apple, and no code by email:
the email of a user is not a way to sign in. Its file `Channels` is the one of `auth/sms`. The checks give `ALPHA_SMS_URL`,
the settings of `auth/passkeys`, and all the settings of Google and Apple.

The folder `auth/without-google-and-apple` holds a thirteenth project, which works when it is copied alone too. It is the
project `auth/google-and-apple` with `SignInMethod::emailOtp()` as its only line, and without `AuthUserCreator`. Its folder
`migrations` holds the same files, with the same names: one check starts the first project, then this one on the same
database. It then has `APPLE_TEAM_ID`, `APPLE_KEY_ID` and `APPLE_PRIVATE_KEY`, but neither `GOOGLE_CLIENT_IDS` nor
`APPLE_CLIENT_IDS`.

The folder `auth/faults` holds other projects, each with its own `program` and its own `migrations`. Each one is the
project `auth` with one difference, or the project that its line names, and must refuse to start. Those named `sms-…` are
the project `auth/sms`, and those named `passkey-…` are `auth/passkeys-as-only-line`. When the compiler of the language
refuses one of them, `program` ends with this refusal.

| Folder | Difference |
| --- | --- |
| `method-written-twice` | `SignInMethods` holds the same line twice |
| `no-user-provider` | No class follows `UserProvider` |
| `two-user-providers` | Two classes follow it: `AuthUserProvider` and `OtherUserProvider` |
| `mfa-exemption-without-route` | A second line, `SignInMethod::mfa()->exceptAfter(SignInWithPin::class)`, and no `SignInMethod::pin()` |
| `mfa-exemption-for-google` | The project is `auth/google-with-mfa`, and its last line is `SignInMethod::mfa()->exceptAfter(SignInWithIdToken::class)`. The refusal names this action |
| `no-user-creator` | The line is `SignInMethod::emailOtp()->createsAccount()` |
| `sms-to-nowhere` | The second line is `SignInMethod::smsOtp()`. The refusal speaks of the countries |
| `sms-to-unknown-country` | The second line is `SignInMethod::smsOtp('CI', 'XX')` |
| `sms-without-company` | There is no file `Channels`: nothing says who carries the SMS |
| `passkey-alone` | The action `SignIn` and its route are absent: nobody can sign in a first time |
| `passkey-and-pin` | As `passkey-alone`, with a second line, `SignInMethod::pin()`, and its table in `migrations` |

## The witness `jwt`

A project whose users have their account in the sign in service of a company, with the package `jwt`. It keeps no user, no
session and no phone. Its folder `migrations` holds only what `orbel new` writes. Its file `OutsideAccounts` holds one line,
`OutsideAccounts::from('COMPANY_LOGIN_URL', audience: 'depot')`.

| Address | Who can call it | What it does |
| --- | --- | --- |
| `GET /v1/sender` | A user of the company. The route says nothing about it | Answers 200 with the `id` of the caller |
| `GET /v1/team-sender` | The guard `TeamOnly`, which lets in only the user `grace` | The same action |
| `GET /v1/visitor` | Everybody | The same action, which can answer without an `id` |

- `COMPANY_LOGIN_URL` is an address such as `https://127.0.0.1:41443/realms/staff`, with another port each time. The checks
  play this service there, and name it in `ALLOWED_PRIVATE_HOSTS`, except in one check. Two checks give an address in
  `http`, with `ENVIRONMENT=local`.
- In production, the project must refuse to start when this setting is absent, in `http`, or without a scheme. The refusal
  names it.
- `SSL_CERT_FILE` names the only authority to trust, and `program` does with it what it does in the witness `emails`. It is
  absent in the checks where the address is in `http`, in those where the project must refuse to start, and in one check
  where the project must not believe the service.

The folder `jwt/own-phones` holds the same project, which works when it is copied alone. Its file `Channels` has one line for
the pushes, with the class `AlphaPush` of the witness `push` and its setting `ALPHA_PUSH_URL`. No notification uses it. The
project also has what `orbel add jobs` writes. Nobody ran `orbel add push`: the class `ProjectPushAddresses` follows the
contract `PushAddresses`, and gives no phone.

The folder `jwt/faults` holds other projects, each with its own `program` and its own `migrations`. Each one is the project
`jwt` with one difference, or the project that its line names, and must refuse to start. The refusal holds the word of the
last column. When the compiler of the language refuses one of them, `program` ends with this refusal, which holds it too.

| Folder | Difference | Word |
| --- | --- | --- |
| `no-audience` | The line gives no `audience` | `OutsideAccounts` |
| `empty-audience` | The line gives an empty text as `audience` | `OutsideAccounts` |
| `two-companies` | A second line, `OutsideAccounts::from('PARTNER_LOGIN_URL', audience: 'depot')` | `OutsideAccounts` |
| `sign-in` | One more action, `SignIn`, with its route and the tables of the sessions. It is the one of the witness `request-order` | `OutsideAccounts` |
| `recent-login` | The route of `/v1/sender` says `recentLogin`. The tables of the sessions are there | `/v1/sender` |
| `api-keys` | The route of `/v1/sender` says `accepts(ApiKeys)`. The tables of the sessions and of the API keys are there, and the checks give `API_KEY_PREFIX` and `ENCRYPTION_KEY` | `/v1/sender` |
| `signed-requests` | The same, with `accepts(SignedRequests)` | `/v1/sender` |
| `pushes` | The project is `jwt/own-phones`, without `ProjectPushAddresses`, and with the table that `orbel add push` writes | `PushAddresses` |

## The witness `mcp`

The project `api-keys` with the package `mcp` and one more domain, `Orders`. Its folder `migrations` also holds the file that
`orbel add feature-flags` writes, `…_create_feature_flags.sql`. The checks give the settings of `api-keys`, and never
`PUBLIC_URL`. An order belongs to the user who places it.

Each address of this table accepts a session, an API key and a badge, except the public ones and the three others that say so.
The name of a tool is the one of its action, or of the method that reads. Each route that is a tool has a sentence. Where
the table gives none, the project chooses it.

| Address | Tool | What it does |
| --- | --- | --- |
| `POST /v1/orders` | `placeOrder`: `Places an order for the person who is signed in.` | Receives `product`, a text of 1 to 40 characters, required, `quantity`, an integer from 1 to 100, 1 by default, and `shop`, a text, `null` by default. The route also says `header('X-Shop', 'shop')`. Answers 201 with the order: `id`, `product`, `quantity`, `shop`, `version`. The product `moon` is refused with the conflict `out_of_stock` |
| `GET /v1/orders` | `listOrders`: `Lists the orders of the person who is signed in.` | A page of the orders of the caller, filtered by `product`, a text, when it is given |
| `GET /v1/orders/{orderId}` | `showOrder` | One order of the caller. The route says `etag('version')` |
| `PATCH /v1/orders/{orderId}` | `changeQuantity` | Receives `quantity`, an integer from 1 to 100, required. Answers with the order. The route says `etag('version')` |
| `DELETE /v1/orders/{orderId}` | `cancelOrder` | Removes one order of the caller, and answers 204. As the change of the quantity, it asks for `If-Match` |
| `POST /v1/orders/{orderId}/refund` | `refundOrder` | The guard `AdminOnly`. `orderId` is an identifier of the core, so `last` is refused. Receives `amount`, an integer from 1 to 100, required. Reads no order, changes nothing, and answers 204 |
| `POST /v1/orders/last/refund` | None | The action `RefundLastOrder`, without a guard, for a session only. Receives `amount` too, changes nothing, and answers 204 |
| `POST /v1/reminders` | `sendReminder` | The route says `limit('2 per minute')` and has the middleware `CountReminders`, which writes a line at the level `info`, with the event `reminder.received` and the message `Reminder received`, then continues. The action changes nothing, and answers 204 |
| `POST /v1/closings` | `closeShop` | The guard `AdminOnly`. The action throws an error that nobody expects, with the message `The blue door is blocked.` |
| `GET /v1/prices` | `showPrices`: `Shows the prices of the shop.` | Public. Answers 200 with an `amount`, an integer |
| `GET /v1/sales` | `showSales` | The same answer. The route is public, and also has the guard `AdminOnly`. This guard knows the person of a session, and nobody behind a key, which a public route ignores (J11) |
| `GET /v1/discounts` | `showDiscounts` | The same answer, behind the feature `preview` |
| `GET /v1/order-counts` | None | The method `countOrders`, for a session only, with the same answer |
| `GET /v1/transfers` | `listTransfers` | The address of `api-keys`, which still accepts a signed request, and now is a tool too |

No other address is a tool. Two more projects are in this folder, each with its own `program` and its own `migrations`:

- `mcp/public-tools` is the project `mcp`, where `showPrices` is the only tool.
- `mcp/company` is the project `jwt` with the package `mcp`. `GET /v1/sender` is its only tool, `showSender`. Its
  `migrations` are those of `jwt`. The checks start it without `PUBLIC_URL`, then with
  `api.example.com`: it must refuse to start, and name this setting. With `https://api.example.com`, where nothing listens, it
  starts, and tells an application to sign in for this address.

The folder `mcp/faults` holds other projects, each with its own `program` and its own `migrations`. Each one is the project
`mcp` with one difference, and must refuse to start. The refusal holds the word of the last column. When the compiler of the
language refuses one of them, `program` ends with this refusal, which holds it too.

| Folder | Difference | Word |
| --- | --- | --- |
| `same-name` | One more route, `GET /v1/open-orders`, names the same read as `GET /v1/orders`, and is a tool | `listOrders` |
| `empty-sentence` | The sentence of `placeOrder` is an empty text | `/v1/orders` |
| `sign-in` | `POST /v1/sessions` is a tool | `/v1/sessions` |
| `recent-login` | `POST /v1/profiles/current/close`, which says `recentLogin`, is a tool | `/v1/profiles/current/close` |
| `received-file` | One more route, `POST /v1/pictures`, receives a file and is a tool. The table that `orbel add files` writes is there | `/v1/pictures` |
| `sent-file` | One more route, `GET /v1/documents/{documentId}/file`, sends a file and is a tool. The same table is there | `/v1/documents/{documentId}/file` |
| `version-field` | `quantity` is no longer the only field of `PATCH /v1/orders/{orderId}`: it also receives an integer `version` | `/v1/orders/{orderId}` |
