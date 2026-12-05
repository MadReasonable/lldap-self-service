# lldap-self-service

A signup form that lets people create their own LLDAP account.
A signup creates the user in LLDAP with no password, adds the groups the config names, and runs the password step, which gives the person a way to set one: LLDAP's own reset email, Authelia's, a custom command, the password typed on the form, or nothing.
Cleanup deletes signups nobody approved, and custom commands can run before and after each signup and each deletion.

- `README.md` describes what the service does, for users.
- `ARCHITECTURE.md` maps the packages for people new to the code, and says where a change goes.
- `docs/agents-design.md` explains why it is built that way, the mechanisms behind each rule below, and the approaches already rejected. Read the section for the code you are changing before changing it.
- `config.example.yaml` is a complete example config.

## Working rules

- Make only the changes requested. No whitespace or formatting churn in untouched code. Do not edit or remove comments unrelated to the change.
- Ask a direct question when a requirement is unclear instead of guessing and burying the assumption.
- Keep scope tight: don't add config keys, abstractions or features for hypothetical needs.
- Before a change is done, `gofmt -l .` lists nothing, and `go vet ./...`, `staticcheck ./...` and `go test -race ./...` pass; CI runs all but staticcheck on every push to master and every pull request.
- A change to how the service talks to LLDAP or Authelia also passes the live tests, `mise run test-live`, which need Docker; CI runs them too. The unit tests' fakes only encode what was read from those services' source; the live tests check it against the real ones.

## Invariants

These hold everywhere, and the code relies on them.
Each has its reasoning in `docs/agents-design.md`, in the section named after it.

1. **A signup is all or nothing** (Signups are all or nothing). If a step after the user is created fails, the user is deleted again, with a context of its own so a closed page can't stop it. The only exception is a password step or post hook whose `on_failure` is `keep`.
2. **Only `setup-lldap` changes LLDAP's schema or groups** (The service and LLDAP). `serve` creates users, adds them to the configured groups, sets the password of a user it just created with `password.method: form`, and deletes users it created; it never creates an attribute or a group.
3. **Fail only on a wrong config** (Starting despite unready backends). Unknown keys, bad values, and settings that contradict each other are startup errors. Anything that depends on LLDAP, Authelia or a program being up and current is a warning in `serve` and an error in `check`.
4. **Every key is used** (The password step). The config is read strictly, so a misspelled key is an error, and a key the chosen settings don't use, such as `authelia.url` with `method: lldap`, is an error too.
5. **Cleanup deletes only what it may** (Pending signups and cleanup). A user is deleted only if it has a time in `signup.time_attribute` older than `cleanup.after` and matches the pending rule, and never if it is in one of LLDAP's own groups. Each run first checks that LLDAP has everything the rule names, and deletes nothing if not.
6. **Each attribute has one source** (The form's fields). An attribute is filled by a form field, by `signup.attributes`, or as the signup time, never by two; and a rule with cleanup on never tests an attribute a person can fill in.
7. **Names compare as LLDAP compares them** (The rule). Group and attribute names match in any case, and only through `directory.NameKey` and the types built on it; no other code compares them.
8. **Commands run with no shell** (Running a program). A custom command is a program and its arguments, given the user as JSON on standard input, killed with what it started at its timeout, and detached from the request's context.
9. **No secrets in the config** (Configuration). The LLDAP password is read from the file `lldap.password_file` names, so the config, and what `show-config` prints, can be shown.
10. **A reload is all or nothing** (Reloading the config). `SIGHUP` builds a complete `serve.Instance` from the files, and swaps it in only if every part builds; every request and TLS handshake reads the instance running then. `listen` and `tls.listen` change only on restart.

## Pitfalls

Mistakes that compile, pass the nearby tests, and break a rule elsewhere:

- **Adding a config key without its other homes.** A key needs its row in the README's config tables, its place in `config.example.yaml`, and its line in `show-config`'s printer (`internal/config/show.go`). `TestShowPrintsEveryKey` fails until the printer has the key and a config in `showConfigs` sets it, but nothing checks the README or the example config.
- **Adding a piece of page text in one place.** A piece is the text at one place on a page that the config can replace, such as its title. In the code it is its two keys in the page's config type, its line in `PageConfig.pieces` (`internal/config/page.go`), its field in `pageText` and `shownText` and its line in `loadTexts` (`internal/signup/text.go`), and its place in `page.html`; the printer and `Load` follow `pieces`. A value added to `signup.Values` is one installers' files will name, so it cannot be renamed later.
- **Comparing group or attribute names with `==`.** Use `directory.SameName`, or the lookup types, so `Pending` and `pending` are the same group, as in LLDAP.
- **Running a command, or the undo after a failure, on the request's context.** A person closing the page would stop it halfway; commands run under `context.WithoutCancel`, and the undo under a context of its own.
- **Giving `os/exec` a writer that embeds `bytes.Buffer`.** It inherits `ReadFrom`, which `io.Copy` uses in place of `Write`, so a cap in `Write` never applies (Running a program).
- **Changing what a fake LLDAP or Authelia does without a live test.** A fake that accepts what the real service refuses hides the bug it was meant to catch; the fake refuses whatever the real one was seen to refuse.
- **Giving the password a place it can leave from.** With `password.method: form`, the password travels only in `submission.password` and `command.Input.Password`, which is tagged `json:"-"`; putting it in `submission.values`, a log attribute or an encoded field would send it back to the browser, into the log, or to every hook (The service and LLDAP's LDAP port).
- **Printing or logging from a map in iteration order.** Go randomizes it, so sort first, as `show-config` does for `signup.attributes`.
- **Keeping state, or starting a goroutine, outside the instance.** A reload replaces `serve.Instance`, so anything built from the config belongs in it and is built in `serve.Build`, and anything it starts stops in its `stop`, as cleanup does; a value cached elsewhere keeps the old config after a reload.
- **Renaming a part of the page.** The CSS variables, ids, classes and `data-` attributes in `page.html` are what installers' stylesheets select by, listed in the README's "Styling the pages"; renaming or removing one breaks their pages with no error anywhere. A rule about appearance goes in the default styles, inside `@layer defaults`, and one the page needs in order to work goes outside it, because `page.stylesheet.mode: replace` leaves the default styles out (Styling the pages).
- **Changing the page's inline script.** The Content-Security-Policy allows it by its hash, which `contentSecurityPolicy` computes from `pageScript`; keep the script in that constant, and a test checks the page sends the same text.

## Code map

In the order a signup passes through; `ARCHITECTURE.md` has the longer version.

- `cmd/lldap-self-service`: the commands: `serve`, `setup-lldap`, `check`, `show-config`, `health` and `version`.
- `internal/serve`: building an instance of the service from the config files, serving it over plain HTTP and HTTPS, and reloading it on `SIGHUP`; `Check`, what `check` reports and `serve` warns about.
- `internal/listen`: plain HTTP and HTTPS on one address, told apart by each connection's first byte.
- `internal/config`: parsing and checking the config, the form's fields, the defaults each key takes, and `show-config`'s printer.
- `internal/signup`: the form, its page and its limits, and the signup flow: pre hook, create, groups, password step, post hook.
- `internal/avatar`: turning an uploaded photo into LLDAP's avatar.
- `internal/password`: the password step's five methods behind one interface.
- `internal/command`: running a custom command.
- `internal/cleanup`: deleting signups nobody approved.
- `internal/pending`: the pending rule cleanup tests users against.
- `internal/setup`: `setup-lldap` and `check`, against LLDAP's schema and groups.
- `internal/lldap`, `internal/authelia`: the two clients; `lldap.LDAP` sets passwords through LLDAP's LDAP port.
- `internal/directory`: users, the schema, and LLDAP's rules for names, shared by every package.
- `internal/testkit`: the fakes and helpers the tests share.
- `internal/livetest`: the live tests, against Docker (`-live.docker`) or a deployment's config (`-live.config`).

## Program commands

Each reads the config file `-config` names, `/etc/lldap-self-service/config.yaml` by default.

- `serve` serves the form, over HTTPS too with `tls`, and runs cleanup if `cleanup.after` is set; `SIGHUP` reloads the config and the certificate. It warns and starts if LLDAP, Authelia or a program is missing.
- `setup-lldap` creates in LLDAP the attributes and groups the config names and LLDAP lacks, and leaves the rest as they are.
- `check` checks the config, LLDAP, the password step and every program the config runs, and exits non-zero on any problem.
- `show-config` prints the config as the service uses it, defaults and derived values marked; it reads only the file.
- `health` exits 0 if the service answers its own `/health` at the config's `listen` address, over HTTPS where only HTTPS is served; the image's `HEALTHCHECK` uses it. It contacts no LLDAP or Authelia.
- `version` prints the version the build set with `-ldflags "-X main.version=..."`, else the one Go records from the tag or commit.

## Code style

The aim is code a reader can follow top to bottom, arriving at one function with no context, and predict what it does without opening other files.

- `gofmt`. Variables and functions: `camelCase`. Types: `PascalCase`. Go identifiers keep initialisms uppercase (`ID`, `URL`).
- Config keys are `snake_case` (`time_attribute`, `on_failure`), and LLDAP attributes keep LLDAP's names (`user_id`, `mail`).
- A name says what the value is in its context, not how it is stored. Short names only in short scopes.
- Check and return early, so the main path stays unindented.
- A comment states what the code can't: the constraint being kept, the reason for a shape that isn't obvious, or an outside fact the code depends on, with its source ("LLDAP 0.6.3, from source"). Never the code restated in words. Match the surrounding comment density.
- An error or log message names what is wrong, where (config key, user, program), and what would be right when that is known. Names are in single quotes, because double quotes get escaped in logs. Log lines use `slog` key=value attributes; never log a secret.

## Commit messages

The reader knows the code as of the parent commit.

- Subject: what was done, stated plainly, under about 60 characters.
- Body: the situation in which the change matters, then one paragraph per part of the change, each opening with what that part of the code is for. Minor extras go in a final "Also:" paragraph.
- Don't restate what the diff shows, and don't describe how the problem was found.
- Wrap the body at 72 columns.

## Tests

Tests live in the package they test, beside its code; `internal/testkit` holds the in-memory LLDAP, the fake password step, configs built from a few lines of YAML, and scripts that stand in for custom commands.
A package that `testkit` imports, `config` or `command`, has its tests in an external test package (`config_test`), so they use only what other packages can.
The live tests in `internal/livetest` run the same code against a real LLDAP, Authelia and Mailpit; they are skipped unless given `-live.docker` or `-live.config`, so `go test ./...` never reaches a real service.

## Dependencies

Standard library first.
The only third-party modules are `go.yaml.in/yaml/v3`, `golang.org/x/image`, for scaling photos, and `github.com/go-ldap/ldap/v3`, for setting passwords through LLDAP's LDAP port; add nothing else without asking.
The page is one embedded template with no build step; the only files it takes are the HTML files the config names for its text, the stylesheet `page.stylesheet.file` names and the icon `page.favicon` names, and the only ones it serves are the icon and those in the directory `page.assets.directory` names.
The image is a static binary on distroless, which has no shell.
