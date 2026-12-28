# The witness

The witness is a small API, written once for each core with nothing but what a project can use. Its code lives in the
tests of the core. It has no other purpose than to be checked: every core answers the same to the same request.

## How it starts

The witness is a directory with an executable file named `program`. The suite runs `./program serve` in this directory,
with its settings in environment variables: `DATABASE_URL`, `TRUSTED_PROXIES`, `PORT`, `METRICS_PORT`,
`REQUESTS_PER_MINUTE`, and for some checks `ENVIRONMENT`, `LOG_LEVEL`, `SERVICE_NAME` and `SERVICE_VERSION`. The only
other variables are `PATH` and `HOME`.

- The API answers on `127.0.0.1`, on `PORT`, 20 seconds after the start at most.
- `SIGTERM` must reach the server. A script ends with `exec`.
- The database is a new and empty SQLite file. If the core needs tables, `program` creates them before it serves.
- Several servers run at the same time from the same directory: `program` writes nothing in it.

## Its addresses

Everybody can call them: each route is public. Nothing is stored.

### `POST /v1/visits`

Plans a visit, and answers 201 with it.

| Field | Type | Required | Limits | Refusal |
| --- | --- | --- | --- | --- |
| `startsAt` | Instant | Yes | | `invalid_date` |
| `phones` | List of `PhoneNumber`, a text of the domain: `^\+[1-9]\d{7,14}$` | Yes | None written | `phone_number_invalid` |
| `email` | Email of the core | No | | `invalid_email` |
| `reminderOn` | Day of the core | No | | `invalid_date` |
| `note` | Text | No | 1 to 20 characters | `wrong_length` |
| `guests` | Whole number | No, 1 | 1 to 50 | `out_of_range` |

The answer has `id`, a new UUID version 7, then the same fields.

### `GET /v1/countries/{countryCode}`

`countryCode` is a text of the domain, `^[A-Z]{2}$`, refused with `country_code_invalid`. `guests` is a whole number
from 1 to 50, and 1 when it is absent. The answer is:

```json
{ "countryCode": "FR", "guests": 2, "price": { "amount": 2500, "currency": "EUR" } }
```

`price` is a value of the domain with two fields, in cents: 12.50 EUR for each guest. Two countries are refused by the domain:

| Country | Refusal |
| --- | --- |
| `XX` | A conflict, `country_closed` |
| `ZZ` | A thing that is missing, `country_not_found` |

### `POST /v1/failures`

Receives `text`, and always fails. The failure says `The stock is unreadable.`, and its cause says `The disk is full.`
It is thrown at the end of 40 functions that call each other, and each one receives `text`. In a language without
exceptions, the action returns the same error with its cause.

### `GET /v1/unwritable-answers`

Answers with a view that JSON cannot write, such as a text that is not UTF-8 or a number that is not finite.

### `GET /v1/pauses/{seconds}` and `GET /v1/long-pauses/{seconds}`

Wait for this number of seconds, then answer `{ "seconds": 5 }`. The second address has a maximum time of 40 seconds,
written on its route.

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
