# Architecture

**A map of the code: what each package owns, how a signup moves through them, and where a change goes.**

This file is for people about to read or change the code.
The [README](README.md) describes what the service does.
[docs/agents-design.md](docs/agents-design.md) is the detailed account, written for coding agents: the reasoning behind each rule, the mechanisms that keep it, what was verified against which version of LLDAP and Authelia, and the approaches already rejected.
Read it too before changing a part whose reasons this file doesn't give.

## Bird's-eye view

lldap-self-service is an HTTP server that serves one form, over plain HTTP, HTTPS or both, and an LLDAP admin client behind it.
A signup moves through the packages in one direction:

```
browser -> form -> signup flow -> LLDAP          -> password step     -> post hook
           signup  signup         lldap            password            command
                   (pre hook,     (create user,    (lldap, authelia,
                    command)       add groups)      command, none)
```

The form reads and checks what the person typed, and the limits count the attempt.
The signup flow then runs the pre hook, creates the user and adds its groups through the LLDAP client, runs the password step, and runs the post hook; if a step after the user exists fails, it deletes the user again.
Cleanup runs beside the form, on a timer, and deletes signups that still match the pending rule after a set time.
`SIGHUP` rebuilds all of it from the config file and swaps it in whole, so a reload never leaves half the old config running.

Two rules shape every package.
Only `setup-lldap` changes LLDAP's schema or groups, so what `serve` may do to the directory is limited to the users it creates and deletes.
And the service fails to start only on a wrong config: whether LLDAP, Authelia or a program answers is checked at startup and again where it is needed, and reported, so the service can start before them.

## Code map

### `cmd/lldap-self-service`

The commands: `serve`, `setup-lldap`, `check`, `show-config`, `health` and `version`.
`run` reads the flags and hands each command to the package that does it: `serve`, `check` and `show-config` to `internal/serve` and `internal/config`, `setup-lldap` to `internal/setup`.
`health.go` is the `health` command, which the image's `HEALTHCHECK` runs against the form's `/health`, over HTTPS where only HTTPS is served.

### `internal/serve`

The running service.
`Build()` makes an `Instance` from the config file: the config, the LLDAP client, the password step, the form and its limits, and the certificate.
`Service` serves the instance that is current, over plain HTTP and HTTPS, and on `SIGHUP` builds a new one from the files and swaps it in, keeping the old one if any part fails; the limits keep their counts unless they changed, and cleanup restarts with the new instance.
`Check()` is what `check` reports and `serve` warns about: LLDAP's schema and groups, the password step's own check, and each program the config runs.

### `internal/listen`

Plain HTTP and HTTPS on one address: `Split()` tells each connection apart by its first byte, a TLS handshake's 0x16, and `RedirectToTLS()` sends plain requests to HTTPS where only HTTPS is served.
It is a copy of ai-model-facade's, kept the same.

### `internal/config`

Turns the YAML file into a `Config`: decode strictly, then `Complete()` fills in defaults and checks how the settings fit together, such as which keys a password method uses and whether the pending rule matches a new signup.
`fields.go` resolves `signup.form` into the form's fields, and `show.go` prints the config back for `show-config`, with each default marked; it reads the parsed YAML tree to tell what the file wrote from a default.

### `internal/signup`

The form and the signup flow.
`Signup.Handler()` serves the page and takes posts, refusing cross-origin ones; `read()` and `validate()` check the fields; the limiter (`limit.go`) counts attempts per address and in total; `create()` runs the steps.
`page.html` is the one embedded template, with one inline script that the Content-Security-Policy allows by its hash.
Its CSS is in two parts, the default styles, in a cascade layer that an installer's CSS overrides, and the rules the pages need in order to work; its variables, ids and classes are an interface (the README's "Styling the pages").
`stylesheet.go` reads the file `page.stylesheet.file` names, which the page puts after its own CSS, and with `page.stylesheet.mode: replace` in place of the default styles.
`contentSecurityPolicy()` builds that header for each instance, with the sources of images, fonts and stylesheets that `page.sources` lists (`config/sources.go` checks them).
`assets.go` serves the files in `page.assets.directory`, an installer's images, fonts and stylesheets, under `page.assets.url_path`.
`favicon.go` reads the icon `page.favicon` names and serves it at `/favicon.ico`, with the headers of an asset; the page links to it.
`text.go` holds the pieces of text the config can replace on each page (`config/page.go` lists them): it reads their files, tries each piece when the service starts, and fills in a person's values for the template.

### `internal/avatar`

Checks an upload is a JPEG or PNG within its limits, turns it upright from its EXIF orientation, scales it to fit 512 pixels, and encodes it as the JPEG LLDAP stores.

### `internal/password`

The password step: a `Step` interface with one implementation per `password.method`, and `New()` to pick it.
Each step also has `Healthy()`, which `check` runs: Authelia answering, LLDAP's reset being on, the program existing, or a sign-in to LLDAP's LDAP port working.

### `internal/command`

Runs one custom command: no shell, the user as JSON on standard input (`Input`), the first line of standard output as a message for the person, standard error into the error, and the program and what it started killed at the timeout (`command_unix.go`).

### `internal/cleanup`

`Once()` deletes the users due for deletion, with the cleanup hooks around each; `Run()` calls it on a timer.
It defines the small `Directory` it needs from LLDAP.

### `internal/pending`

The pending rule: conditions on groups and attributes, combined with `all` or `any`, and `Match()` for one user.

### `internal/setup`

`Prepare()`, for `setup-lldap`, creates the groups and attributes the config names and LLDAP lacks; `Check()` reports what is missing, for `check`, `serve`'s warnings and each cleanup run.

### `internal/lldap` and `internal/authelia`

The two clients.
`lldap.Client` signs in as an LLDAP admin, keeps its token until an hour before LLDAP's day-long token expires, and calls LLDAP's GraphQL API and its password reset.
`lldap.LDAP`, from `Client.LDAP()`, signs in to LLDAP's LDAP port as the same admin and sets a password there, for `password.method: form`, since LLDAP's web API takes passwords only as OPAQUE messages.
`authelia.Client` calls the one Authelia endpoint the service uses, the start of its password reset.

### `internal/directory`

The model of the directory every package shares: `User`, `NewUser`, the schema types, and LLDAP's rules for names, case-insensitive through `NameKey()`.

### `internal/testkit` and `internal/livetest`

`testkit` holds what the tests share: an in-memory LLDAP that refuses what the real one refuses, a fake password step, configs from a few lines of YAML, form posts, scripts standing in for custom commands, and test photos.
`livetest` runs the same code against a throwaway LLDAP, Authelia and Mailpit in Docker, started from `test-env/compose.yaml`, or against the services a deployment's config names.

## Where a change goes

- **A config key:** its field and its check in `internal/config`, its line in `show.go`, a row in the README's config tables, and its place in `config.example.yaml`; anything built from it is built in `serve.Build`, so a reload rebuilds it.
- **A form field LLDAP handles specially:** `builtinFields` in `internal/config/fields.go`, and its handling in `internal/signup`.
- **A password method:** a type in `internal/password`, its name in `config`'s method constants and checks, and the done page's text in `page.html`.
- **A new point for a hook:** its key in `config.HooksConfig`, its run in the flow that reaches it, and its event name in `command.Input`'s comment.
- **Something LLDAP or Authelia does that the code relies on:** the client, the fake in `testkit` to match, and a live test that shows the real service does it.
