# Orbel conformance

The tests that every core of Orbel must pass: PHP, Go, Rust, Node.js and Kotlin.

The rules of Orbel 4.0 promise that an API answers in the same way in the five languages. This suite checks it from the
outside. It starts a small application, the [witness](WITNESS.md), calls it, and reads its answers and its logs. It never
reads the code of a core.

## Run it

With Go, Docker from the step 4, and the witness of a core on your machine. From the step 9, three checks of `M10` read the
memory of the server in `/proc`, which only Linux has:

```bash
go run . -step 3 ../php-framework/tests/Witness
```

| Option | What it does |
| --- | --- |
| `-step 3` | Only the checks up to this step of the construction |
| `-from-step 11` | Only the checks from this step on. `-from-step 11 -step 11` does the step 11 alone. The step 14 is for the CI of the package `jwt`, and the step 15 for the one of `mcp` |
| `-shard 1/2` | Only the first of two parts of the checks, to share them between two machines: the other one does `-shard 2/2`. Each check is in exactly one part, and the checks with a long limit are spread. Give every machine the same commit and the same other options |
| `-rule H6` | Only the checks of this rule |
| `-short` | Leaves out each check that takes more than 10 minutes, and names it: today, the 25 minutes of `M10`. Do that check in a second command, with `-rule M10` and without `-short` |
| `-no-auth` | For the CI of a core, which has no witness of the package `auth`: leaves out each check that needs this package, and names it. The CI of the package never gives it |
| `-no-memory` | For a run that measures the coverage of a core, when its tool makes each server take more memory: leaves out each check that compares the memory of a server with a limit, and names it. The same CI must also do these checks, in a run without this option |
| `-no-write-interruption` | For PHP only, a known limit that the rules of its core accept: PHP cannot interrupt a write that a slow caller blocks. Leaves out the check that wants an answer cut 25 seconds after the order to stop, and names it. Another check still wants this cut, at most 30 seconds later |
| `-database postgresql://…` | One MySQL or PostgreSQL database for every server, instead of SQLite, for the first witness. It must be empty |
| `-no-container` | For Go, Rust and Node.js, which build their classes in plain code: the refusal of a circle need not name it all |

It prints one line for each check, with the rules that ask for it. When a check fails, the next line says what came and
what was expected, and the command ends with an error.

### Open the ports of a mail server

From the step 10, one check gives no port in the address of its mail server. The suite must have the right to open the ports
465 and 587, which nothing else uses. One suite at a time can open them.

### Play Google and Apple

From the step 11, the checks play Google and Apple, whose addresses no setting changes. With `-no-auth`, none does. On the
machine of the checks, their names must lead to this machine, and the suite must have the right to open the port 443, which
nothing else uses:

```bash
echo '127.0.0.1 accounts.google.com www.googleapis.com appleid.apple.com' | sudo tee -a /etc/hosts
```

A container receives the same names with `--add-host`. Do it on a machine that only runs checks: while the line is there,
nobody signs in with Google or Apple on it. One suite at a time can play them.

## What is checked

[rules/rules.txt](rules/rules.txt) lists the 284 rules that a common test must prove, each with its step. The tests of
this repository refuse a rule of a finished step that has no check. Steps 2 and 3 are finished: the settings, the logs,
and a request from its address to its answer. Step 5, the assembly, is finished too. Step 4, the database, and
step 6, the security, still have rules without a check.

## Add a check

1. Read the rule, never the code of a core. When the rule does not say what you need, ask: do not choose.
2. Write the function in `checks/`, and name its rule and its step.
3. Run it on a core that keeps the rule, then on the same core with the rule broken. It must fail the second time.

The [shared checks](https://github.com/orbelhq/.github) and `go test ./...` must pass too.

## License

Orbel is open source software licensed under the [MIT license](LICENSE).

[commonpasswords/list.txt](commonpasswords/list.txt) holds the passwords of 12 to 128 characters of the list
[100k-most-used-passwords-NCSC](https://github.com/danielmiessler/SecLists/blob/04314e6b06dc07e80da2f83175838c09f0bb0911/Passwords/Common-Credentials/100k-most-used-passwords-NCSC.txt)
of SecLists, under [its MIT license](commonpasswords/LICENSE). The list comes from the National Cyber Security Centre of
the United Kingdom.
