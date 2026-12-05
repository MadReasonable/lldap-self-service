# lldap-self-service design

**Why lldap-self-service is built the way it is: the rules it keeps, the mechanisms behind them, and the approaches it rejected.**

This document is for coding agents about to change the code; people should start with `ARCHITECTURE.md`, the map of the packages.
The README says what it does and how to run it; this document assumes that and keeps the reasoning, including the alternatives that lost, so a change can keep the rules the rest of the code relies on.

Facts marked "from source" were read from LLDAP 0.6.3's and Authelia 4.39.28's code; "unit tests" means covered by this repository's tests against fakes; "live tests" means covered by its live tests against those versions running (see "Live tests"), first run 2026-12-01.

## Problem

LLDAP holds users and groups, and Authelia signs people in against it, but neither lets a person create their own account: LLDAP has no signup, and Authelia has no registration.
An admin creates each user and either passes on a password or sets a random one and has the person reset it.

The missing piece is small: create the user, then start the reset that the admin would otherwise have started by hand.
Authelia, and LLDAP itself, already own an email, a link and a page where a person chooses a password, so a signup service that reuses them needs no mail settings, no tokens and no password handling of its own.

## Concept

A signup is a user created in LLDAP, through its GraphQL API, with no password, followed by the password step, which gives the person a way to set one:

1. create the user in LLDAP, with no password;
2. add the groups the config names;
3. run the password step, which `password.method` chooses: Authelia's reset email, LLDAP's own reset email, a custom command, the password typed on the form, or nothing.

Hooks, custom commands, can run before and after a signup, and before and after each deletion by cleanup.

The service keeps no state.
Everything it knows about a signup is in LLDAP: the user, their groups, and an attribute recording when they signed up.

Decided against, setting the password in the form: the service would handle passwords, and would need to prove the email address some other way before the account could be used; a reset link does both.

## Architecture

### The service and LLDAP

The service signs in to LLDAP as a member of `lldap_admin`, because LLDAP lets only admins create and delete users (`create_user` requires the admin handler, from source).
That account can change anything in the directory, so the service is shaped to make what it does with it predictable:

- `serve` only creates users, adds them to the configured groups, sets the password of a user it just created with `password.method: form`, and deletes users it created; it never changes LLDAP's schema or groups.
- `setup-lldap` is the only command that changes the schema or groups, and only to create what the config names and LLDAP lacks.
  The smallest config names nothing, and uses only LLDAP's built-in attributes, so a first deployment changes nothing in LLDAP but the users it creates.
- Cleanup deletes only users that carry the signup time attribute, which only this service sets.

The command is named `setup-lldap`, since it is the one command that changes LLDAP, and the name says so.
Decided against, `init`, its first name: in most tools `init` creates a config file or a project, not changes to another service.
Decided against, `serve` creating missing attributes and groups at startup: it would save running `setup-lldap`, but a service that changes the directory's schema on its own is harder to audit, and a typo in the config would create a stray attribute or group instead of failing.

LLDAP stores a refresh token in its database at every sign-in to `/auth/simple/login`, and issues tokens valid for a day (from source).
The client keeps its token for 23 hours and signs in again then, or at once if LLDAP refuses the token, as it does after a restart with a new JWT secret; it retries a refused request once.
A sign-in per request would add a refresh token to LLDAP's database for every signup (unit tests).

### The password step

The password step is everything between a user existing with no password and the person being able to sign in.
Authelia's reset was the first and only one; an installation without Authelia, or one that gives out passwords some other way, had no use for the service, so the step became a choice of methods:

- `authelia`, Authelia's reset email (see "The service and Authelia");
- `lldap`, LLDAP's own reset email (see "The service and LLDAP's reset");
- `command`, a custom command (see "Programs and hooks"), which can do anything the first two cannot, such as mail of its own or a ticket for an admin;
- `form`, the password the person types on the form, set through LLDAP's LDAP port (see "The service and LLDAP's LDAP port");
- `none`, which leaves the account for an admin to give a password, for an installation that approves every signup by hand.

`password.Step` is the interface the signup calls, with one implementation per method, so `Signup` does not know which method runs.
Only the two email based methods, `lldap` and `authelia`, prove that the person owns the address; with `command` that is the program's job, and with `form` and `none` nothing proves it.

`password.method` has no default.
Decided against, defaulting to `authelia`: a config without the key would then need Authelia, and a config naming only `lldap.url` would fail with a message about `authelia.url`, a setting the installer never chose.

What a failed step does is `password.on_failure`, `undo` by default.
`undo` deletes the user, as every failure did before, so the person can try again; `keep` leaves the user with no way to set a password, for an installation where an admin would rather fix the account than lose the signup.
A kept user keeps its username, so the person cannot sign up again with it until an admin gives it a password or deletes it, or cleanup deletes it; the page tells the person setting up the password failed.
`on_failure` applies to every method but `none`, which cannot fail, so the Authelia rate limit, an LLDAP mail failure and a failed program all follow it.

Every key under `password` must be one the chosen method uses, and `authelia.url` is allowed only with `authelia`, so a setting that would do nothing is an error at startup.
`authelia.url` was also the form's sign-in link, which every method needs and only Authelia's address could give; the link is now `login_url`, and with a method other than `authelia` it has no default, so the page shows no link unless it is set (the project was unreleased, so the change of config was not kept compatible).
Decided against, keeping `authelia.url` as the link for every method: a config with `method: lldap` and an `authelia` section would read as if Authelia were used.

With `authelia`, Authelia's address is both where the service asks for a reset and, usually, where people sign in, so either key fills in for the other: `login_url` defaults to `authelia.url`, and `authelia.url` to `login_url` without its query and fragment.
The query is dropped because a link to Authelia's sign-in page may carry where to send people afterwards, as `?rd=`, which is no part of Authelia's address; the path is kept, for an Authelia served under one (in the code; the live tests serve Authelia at the root only).
Both are set only when the link goes somewhere other than Authelia, such as a homepage in front of it, or the sign-in page of an app that checks LLDAP itself.
If `login_url` is such a page and `authelia.url` is left out, the service calls that page as Authelia; `check` reports it unless the page also answers Authelia's health check, `/api/health`, with status 200, and every signup fails until `authelia.url` is set.
Decided against, one key, `login_url`, that is also Authelia's address with the `authelia` method: the form's link could then never go to a page other than Authelia's.

The done page says what happens next for each method: check your email for `authelia` and `lldap`, sign in with the password you chose for `form`, an account with no password yet for `none`, and a plain "created" for `command`, whose program knows what it did and can say so (see "Programs and hooks").

### The service and Authelia

With `password.method: authelia`, the service calls `POST /api/reset-password/identity/start` with the username, as Authelia's reset page does.
Three facts about that endpoint shape the design (from source and live tests):

- Authelia builds the link from the address it was called at, so the service must call it at the address people use. `authelia.url` is that address, or `login_url` without its query if `authelia.url` is left out (see "The password step"), so it is one setting rather than an internal and a public one.
- Authelia accepts the request only at an address that matches an `authelia_url` in its session cookie configuration, port included, and answers `KO` with "Operation failed" otherwise, before looking up the user.
  The live tests first called it at `https://auth.example.test:<port>` against an `authelia_url` with no port and got exactly that, so the service's error for a `KO` names this as the thing to check.
- Authelia answers OK whether or not it found the user, so that its reset page cannot be used to probe for usernames.
  The service cannot tell a sent email from a user Authelia could not find, such as one its `users_filter` excludes; the README warns against that filter for this reason.

Authelia's default rate limit for this endpoint is 5 requests in 10 minutes, then 10 in 15 and 15 in 30, per client address (from source, 4.39.28; rate limits are new in 4.39).
Every request comes from the service's address, so the limit applies to all signups together.
The service treats Authelia's 429 as its own outcome, `reset-limited`, undoes the signup and asks the person to try again in a few minutes.

Decided against, forwarding the person's address to Authelia in `X-Forwarded-For` so its limit counts per person: it depends on how the proxies in front of Authelia handle the header, and the service's own limits already count per person.

Authelia's reset link is valid for 5 minutes by default, set by `identity_validation.reset_password.jwt_lifespan` (from source).
The service cannot change it, so the README tells installers to raise it, and the page shown after a signup says how to ask for a new link.

### The service and LLDAP's reset

With `password.method: lldap`, the service calls `POST /auth/reset/step1/{user_id}`, the endpoint LLDAP's "Forgot your password?" link calls (LLDAP 0.6.3, from source; the live tests cover the email and its link, not the 404, the 500 or the expiry):

- It needs no sign-in, so the service sends no token.
- LLDAP sends the email with its own SMTP settings, and builds the link from its own `http_url` setting, not from the address it was called at, so `lldap.url` can stay an internal address.
- It answers 200 with no body whether or not it found the user, as Authelia does; 404 when `smtp_options.enable_password_reset` is off; and 500 with the reason when the email cannot be sent.
- Its link is valid for 10 minutes, fixed in LLDAP's code, and leads to LLDAP's web interface, where the person chooses a password.
- It has no rate limit of its own.

`check` finds out whether the reset is on by asking for a reset of a user ID no user can have, `lldap-self-service check@example.invalid`: LLDAP looks a reset up by user ID or email, and this is neither a username the form accepts nor an address that receives mail, so LLDAP answers 200 and sends nothing if the reset is on, and 404 if it is off.

LLDAP's web interface is often kept for admins, which is why `authelia` came first; an installation that uses LLDAP's reset lets people reach that page.

### The service and LLDAP's LDAP port

With `password.method: form`, the person types a password on the form, and the service sets it.
LLDAP's web API never takes a password in plain form: `/auth/opaque/register/start` and `finish` take only the messages of OPAQUE, a protocol in which the client derives what LLDAP stores, so LLDAP never sees the password (LLDAP 0.6.3, from source).
Its LDAP port takes the standard Password Modify operation (RFC 3062) with the password in plain form, and runs OPAQUE's client side itself, so the service uses that, through `go-ldap`, at `lldap.ldap_url` (from source; live tests).
Decided against, running OPAQUE in the service: LLDAP uses opaque-ke 0.7 with Ristretto255, TripleDH, SHA-512 and Argon2id at 50 MB, and no Go library matches that suite, so the service would carry its own implementation of a cryptographic protocol to save one config key.
Decided against, a hand-written LDAP client: a bind and one operation are about 150 lines of BER, but `ldaps://` and the replies' error cases make `go-ldap` the smaller risk.

Each password opens a connection of its own, reads the base DN from the root DSE, binds as `lldap.username` with the same password file, sends the operation, and closes.
LLDAP names users `uid=ID,ou=people,BASE`, with BASE its `ldap_base_dn` setting, and answers the root DSE before a bind, so the config needs no base DN (from source; live tests).
An admin may set any user's password; a member of `lldap_password_manager` may set any but an admin's (from source).
`check` and `serve`'s startup warning connect and bind the same way, without setting anything.

`ldap://` sends the password unencrypted, so it suits LLDAP on the same host or a private network, and `ldaps://`, which LLDAP serves when `ldaps_options` is on, is for a password that crosses a network; the service checks an `ldaps://` certificate against the system's trusted roots and the URL's host (live tests).
A certificate from a private CA needs that CA among the system's roots; on Linux, `SSL_CERT_FILE` names a bundle to use in place of the system's, which is the way to give the image one; it replaces the bundle for every TLS connection, so it must also hold the CAs for Authelia's address, if that is HTTPS.
Decided against, an `lldap.ca_file` key: `SSL_CERT_FILE` already does it for every TLS connection the service makes, and a key would cover only this one.
A failed password step, from an LDAP port that does not answer, a wrong admin password or a certificate that does not match, is reported by `check` and undoes the signup as every method's failure does (live tests).
Decided against, a default from `lldap.url`'s host with port 3890: the LDAP port is often on another address or not published, and a guess would send a password somewhere the installer never named.

The form's password is a `password` entry in `signup.form`, required in the list with `form` and a config error with any other method, so the installer places it like any other field; the default form ends with it.
Decided against, adding the fields after the listed ones by itself: the installer could not place them, and `signup.form` would no longer be the complete list of what the page asks.
It is not an attribute: LLDAP keeps passwords apart from attributes, and the entry shows a password box and a "Repeat password" box, named `password_repeat`, which no attribute can be, since LLDAP refuses an underscore in a new attribute's name.
The service checks the two boxes match and the password has at least 8 characters, the minimum LLDAP's own pages and its `set-password` tool require; LLDAP's LDAP port checks no length (from source).
The password is taken as typed, spaces at either end included, unlike every other field (live tests).
It is kept out of the submission's values, so a page shown again after an error never sends it back to the browser, and `command.Input` carries it in a field that is never encoded, so no hook or program is given it (unit tests).
With `form`, the email field has no hint, since its usual hint says a password link is sent there.

Nothing checks the email address with `form`, which is what lets an installation with no real email use it.
Someone can sign up with an address that isn't theirs; LLDAP allows each address on one account, so its owner can't sign up, and can take the account over through "Forgot your password?".
The README says so beside the method, and approval through groups, with cleanup, still decides what a signup reaches.

### Signups are all or nothing

A signup either completes or leaves nothing behind.
If adding a group, the password step or the post hook fails, the service deletes the user it just created, with a context of its own so a person closing the page does not stop the deletion (unit tests).
Without this, a failed signup would leave a user with no password whose username nobody could take again.
The exception is a password step or post hook whose `on_failure` is `keep`, which the installer chose for that step; adding groups is part of creating the user, so it is always undone.

The signup groups are looked up before the user is created, so a missing group fails the signup with nothing to undo.
The username and email address are checked before creating, so the form can say which one is taken; LLDAP's unique index on lower-cased email (from source) still catches a race between two signups, as a `failed` outcome.
LLDAP's `mail` filter compares its lower-cased copy of each address with the lower-cased value (from source), so an address that differs only in case from an existing one gets the dialog below; the address is stored as typed.

### Revealing that an email address has an account

An email address that already has an account gets a dialog pointing to the sign-in page, if `login_url` gives one, because that person most likely forgot they had signed up and needs to sign in or reset a password.
The dialog is an `<dialog open>` element with a `<form method="dialog">` Cancel button, so it closes without a script, which the page's Content-Security-Policy forbids; an open dialog without a script is not modal, so the page gives it a shadow in place of a backdrop.

The dialog tells anyone who types an address whether it has an account, which Authelia's reset page deliberately does not.
Decided against, showing the same "check your email" page for a taken address and sending that account's reset link instead: the username gives it away, since a second signup with the same username finds it taken only if the first one created an account.
Hiding both would mean verifying the address before creating anything: the form always answers "check your email", and the email holds either a link that finishes the signup or a pointer to the existing account.
Authelia only emails users that exist, so that needs mail settings and signed links of the service's own.
Decided: the service does not verify an address before creating the account, which would need mail settings of its own.
Invites are to come later instead (see "Open decisions"), and `password.method: form` lets an installation on a closed network, with no real email, start without any mail at all.

### The form's fields

The form is an ordered list, `signup.form`, and each entry's one key, `field`, names the LLDAP user attribute it fills, by LLDAP's own name.
In LLDAP every value a user has is an attribute (LLDAP 0.6.3, from source): `user_id`, `mail` and `display_name` are hardcoded, `first_name`, `last_name` and `avatar` are attributes LLDAP creates in every database, and an admin adds the rest.
The service handles those six by name, with the username rule, the address check, the display name's default, the photo and the browser's autofill hints, and fills any other attribute from a line of text.
So a built-in attribute and an installer's own are written the same way, and an admin who knows LLDAP's schema reads the config without a translation.

Decided against, separate keys for the two kinds, `field: email` for an attribute the service handles and `attribute: nickname` for the rest, the first design: the split was this project's own, and its names for the built-in ones, `username` and `email`, were not LLDAP's.
`username` and `email` are config errors that give LLDAP's names, not aliases, so each field has one name; without that error they would read as new text attributes that `setup-lldap` would create.
Decided against, choosing each field's input by the attribute's type in LLDAP's schema, so that any `JPEG_PHOTO` attribute got a photo upload: the form's shape would then depend on LLDAP's schema at runtime, which `serve` does not require to be right at startup.

Left out, the list is the default form.
The username and the email address, `user_id` and `mail`, must be in every list and cannot be optional: LLDAP cannot create a user without them, the reset email has nowhere else to go, and their place in the list is their place on the page, so they are not added silently.
The page adds the parentheses around a hint, so every hint looks the same whoever wrote it; they come from the page's default styles, in CSS, so a stylesheet can show a hint another way (see "Styling the pages").
Each field's input on the page is named by its attribute, lower-cased; LLDAP keeps attribute names unique regardless of case, so no two fields share an input.

Each attribute has one source.
The service refuses to start if a field fills an attribute that `signup.attributes` or `signup.time_attribute` also sets, and, with cleanup on, if a field fills an attribute the pending rule tests: a person could otherwise approve their own signup by typing `yes` into a field named `approved`.
A field may not name `uuid`, `creation_date`, `modified_date` or `password_modified_date`, which LLDAP sets itself.

A text field is a line of up to 100 characters, stored in a text attribute that `setup-lldap` creates if LLDAP lacks it.
Decided against for now, typed inputs such as numbers, dates or a choice from a list: each needs its own input and validation, and none has been asked for.
Decided against, the names `schema` and `login-schema` for the list: the docs use "schema" for LLDAP's attribute schema, which `setup-lldap` changes and this list does not, and the form is for signing up.
The list sits under `signup` so that a later self-edit page can take a list of its own, `edit.form`, in the same shape.

### The photo

LLDAP's built-in `avatar` attribute is a JPEG, sent to its API as base64 (live tests).
A phone photo is several megabytes and thousands of pixels a side, so the service accepts a JPEG or PNG of up to 10 MB and 50 megapixels, scales it to fit 512 pixels a side without enlarging or cropping, turns it upright, and stores the result as a JPEG.
Scaling uses `golang.org/x/image/draw`, the Go team's image module and the project's second dependency; it adds about 270 KiB to a binary of about 10 MB (measured 2026-12-01).
The module is pinned at v0.45.0, the newest release that builds with Go 1.25; later ones require Go 1.26.

Cameras store a photo as the sensor saw it and record how to turn it in the EXIF orientation tag, which Go's decoder does not apply, so a portrait phone photo would be stored on its side; the `avatar` package reads that one tag itself and applies it.
A PNG's transparent areas become white, since JPEG has no transparency.

The upload's header is checked with the other fields, which is cheap; decoding and scaling, the one costly step, happen only after the signup limits have counted the attempt.
The form is a file-upload form only if it has the photo field, and a request larger than the form's text plus one photo is not read: the form is shown again with an error, with status 413.

Decided against, storing the upload as it came, JPEG only and within a size limit: no library, but most phone photos would be an error on the form.
Decided against, cropping to a square: where to crop is a choice about someone's face that a server cannot make.

### Names

Of the default form's names, only the first name is required: not everyone has a last name, and a blank display name becomes the username as typed, as it does on a form without the display name field.
The username is stored lower-cased, as LLDAP stores user IDs, but the display name keeps the capitals the person typed, so `AliceB` signs in as `aliceb` and is shown as `AliceB`.
The pages also show the username as typed, in `{{.Username}}` and the built-in confirmation messages, where they showed the lower-cased ID until 2026-12-04: Lloyd chose that a person sees the name they typed and learns later that it is stored in lower case, over seeing a name they did not type and not knowing why. The log and the hooks' JSON have the lower-cased ID, as LLDAP does.
The default is applied only when the user is created, so a form shown again after an error keeps the display name field blank as the person left it.
The field shows the username as its placeholder, so a blank field shows what it will become: the server sets it when it shows the form again, and a small inline script keeps it in step with the username field while the person types.
The page's Content-Security-Policy allows that one script by its SHA-256 hash and no other, and a unit test checks that the script the page sends matches the hash; without scripts the form works the same, without the live placeholder.
The display name is LLDAP's `displayName`, which Authelia sends to applications as the `name` claim; the first and last names are LLDAP's built-in `first_name` and `last_name` attributes, sent as attributes because LLDAP 0.6.3 deprecates the `firstName` and `lastName` fields of `createUser` (from source).
Names need not be unique, since people share them.

The username field is marked `autocomplete="off"`, not `username`.
On a signup form, a browser fills a `username` field with the identity it has saved for the person, often an email address, which never passes the username rule (seen with Chrome, 2026-12-01).
Some browsers ignore `off`; the field's hint and its error message then say what a username may contain.

### The pages' text

An installer wants the pages to match their own site: its name at the top, a word of welcome, their own wording on the button.
Each page therefore has a fixed set of places where the config can replace the text: its title, a header above the title, the label of its button, and so on.
This document and the code call the text at one such place a piece.
Each piece has a key under its page's key, `page.signup` or `page.signup_confirmation`: the key's value is plain text, and the same key with `_file` added is the path of a file of HTML to use instead.
The pages are named for what they do, so a later self-edit page takes `page.edit` and `page.edit_confirmation` in the same shape; those keys wait for that page, since a key nothing uses is a config error.

One rule covers every piece: the config holds words, and files hold markup.
Text is escaped, so it cannot break the page, and HTML is never written inside YAML, where quoting it is error-prone.
`browser_title` is the exception with a reason: a browser's tab shows only text, so it has no file, and it follows `title` unless the heading is a file.
Decided against, HTML in a config string: it would give markup two homes.

Text and files are both Go templates over `signup.Values`: the username, the email address, the display name, `login_url`, and `CommandMessage`, the line the password program wrote for the person (see "Messages for the person").
Text goes through `text/template` and its entire result is then escaped; a file goes through `html/template`, which escapes each value for the place the file puts it, so the file's own HTML is trusted and a person's input is not.
`Values` is the only interface between an installer's files and the service, which is why it is five fields and not the page's own data: a field there can never be renamed.

A placeholder that names no value fails when the template runs, not when it is parsed, so `signup.New` runs every piece twice as it loads it, with a sample person and with no values, the two ways a page is shown.
A piece that fails either is an error from `serve.Build`, so it stops a start, fails `check`, and makes a reload keep the running config (see "Reloading the config"); the error names the piece's key, and for a file its path and line.
A branch neither run takes can still fail in front of a person; the page then leaves that piece out and logs the error.
This is a wrong config, not an unready backend (see "Starting despite unready backends"): the files are the installer's, beside the config, like the certificate.

The line the password program writes is a value, `CommandMessage`, and not text that outranks the installer's.
With no `page.signup_confirmation.message` the confirmation page shows the line as its message, as it did before pieces existed; with one, the page shows the installer's message, and the line only where that message has `{{.CommandMessage}}`.
A message without the placeholder never shows the line, even one that holds the person's password, and nothing reports it: the installer wrote both the program and the message (Lloyd, 2026-12-04).
Decided against, refusing such a config at start, which would make an installer whose program writes nothing add a placeholder that is always empty; and showing the line in place of a message that lacks the placeholder, which was the first build's rule and gave the installer no say over where the line goes.
`CommandMessage` is filled only on the confirmation page; the line a pre hook writes when it refuses a signup is an error above the form, not a value.

Three kinds of text are not pieces.
A field's label and hint are already settings of the field, in `signup.form`.
The message for an account kept after a failed password step is about one signup, so it is shown in place of `page.signup_confirmation.message`; an installer's message that hid a failure would leave the person waiting for an email that is not coming.
The messages the form shows for a wrong field or a signup that was not created are fixed, in Go: the only reason to change them is translation, which is not a goal yet, and they would be seventeen more keys.

The confirmation page's heading defaults to "Account created" for every password method.
Decided against, a default per method, such as "Check your email" for the two that send a link: an account kept after its password step failed would then need a third heading, and the message under the heading already says what to do.

`page.signup.signin` as text has no link, because text is only ever text; a link needs `signin_file`, where `{{.LoginURL}}` goes in an `href`.
Decided against, making the text itself the link: it would be the one piece where text and a file differ in more than escaping.

Decided against for now, a template that replaces the entire page: with every piece able to be a file, it would add only the ability to rearrange the page, and it would stop an installer's page from following the built-in one when a release adds to it.

### The pages' Content-Security-Policy

Every page is sent with a `Content-Security-Policy` header, which tells the browser what the page may load and run; the browser refuses the rest.
It is there so that markup which reached the page against the service's intent, through a bug in escaping, could not run a script or send what a person typed to another address.
`contentSecurityPolicy()` builds it once per instance, from the config:

- `default-src 'none'` refuses every kind of load the policy does not name, such as frames and media.
- `script-src` allows the page's one script by its hash (see "Names") and no other; an installer's file cannot add a script, and no setting changes that.
- `style-src 'unsafe-inline'` allows the page's own `<style>`, and a `<style>` in an installer's file, since the page's rules are inline and a hash per file would break on every edit.
- `form-action 'self'` lets the form post only to the service.
- `img-src`, `font-src` and the rest of `style-src` hold the sources in `page.sources.images`, `fonts` and `stylesheets`.

The policy was in the first commit with nothing listed for images, fonts or linked stylesheets, which `default-src 'none'` then refused; that was not a decision of Lloyd's, and the lists are what he decided once pieces could be files of HTML (2026-12-04).
Each list defaults to `[self]`, the page's own origin, and an empty list allows none, so an installer can close what the default opens.
`self` reaches the files the service serves from `page.assets.directory` (see "Files beside the pages"), the icon (see "The pages' icon"), and any file a proxy serves under the same name; without either it reaches nothing, and no guard stops an installer from listing it anyway (Lloyd).

A source is `self`, an origin, or `data`.
An origin is a scheme, host and optional port, `http://` or `https://`, checked by one pattern in `config/sources.go`; a path, a wildcard, and anything with a space, quote or semicolon are config errors, because the sources are written into a header and a looser pattern could add a directive to it.
`http://` is accepted although a page served over HTTPS will not load a font or stylesheet from it: the service cannot know what scheme a proxy in front serves, so the browser decides (Lloyd).
`data` allows `data:` URLs for images and fonts, where the bytes are written in place of an address, as stylesheets often embed small images; such a load makes no request and an image cannot run a script, so it adds no way out of the page. It is refused for stylesheets, which have no use for it with inline styles allowed.
`data` is not in the defaults, to keep the default policy the smallest that is useful (Claude's call).

A listed source is trusted: its stylesheet can restyle the form, and it sees the address of everyone who opens a page.
The service sends no `Referrer-Policy`, so such a source also sees the page's URL; adding one was raised and not asked for (2026-12-04).
The config words are `self` and `data`, not the header's `'self'` and `data:`, so a list reads as YAML with no quoting.
Decided against, a list for scripts: an installer's script could read the password as it is typed, and nothing an installer has asked for needs one.

### Files beside the pages

`page.assets.directory` names a directory whose files the service serves under `page.assets.url_path`, `/assets` by default, so an installer's HTML can use a logo, a font or a stylesheet with no proxy and no second server.
The two keys and the mapping are Lloyd's (2026-12-04): he wanted the URL path to be the installer's to choose, such as `/public`.
The files are served from the pages' own origin, so the default `[self]` in `page.sources` already allows them.

`url_path` is matched against requests, so only plain segments with slashes between are accepted, and `/health`, which is the service's own, is a config error.
It may be written without the slash at its start or with one at its end, `public`, `public/` or `/public/`, and is stored as `/public`: each is an obvious way to write the same path, and making three of them config errors helped nobody (Lloyd, 2026-12-04).
An installer's HTML should name a file relatively, `assets/logo.png`, so the address holds behind a proxy that serves the pages under a path; the service cannot check that, and the README says it.

The directory's files share the form's origin, which is the reason for each rule in `signup/assets.go`:

- A file is opened with `os.OpenInRoot`, which refuses a name, or a link inside the directory, that leads outside it.
- Only regular files are served, so no directory is listed.
- A name with a segment that starts with a dot gets a 404, so an editor's swap file or a `.git` directory left there is not public.
- The `Content-Type` comes from a list the service carries, by the name's ending, because the image is distroless and has no system list for Go's `mime` package to read. The list holds stylesheets, images and fonts; everything else is `application/octet-stream`, which a browser downloads, so an HTML or script file in the directory is not shown or run.
- `X-Content-Type-Options: nosniff` stops a browser from treating a file as a type its ending does not say.
- Every file is sent with a policy of its own, `default-src 'none'; style-src 'unsafe-inline'; sandbox`, so a file opened as a page, an SVG being the case that matters, cannot run a script at the form's origin. A file a page loads as an image, font or stylesheet is not affected by it.

A file is read on each request, with `Last-Modified` from the file, so an installer changes a logo without a reload.
The directory itself is checked in `signup.New`: one that is missing is a wrong config, like a missing certificate, not an unready backend (see "Starting despite unready backends").
The rules in the list above and reading per request are Claude's calls. Lloyd saw them before building, except the 404 for dot names and for links that lead outside, which were added while building (2026-12-04).
Decided against, serving the directory at `/`, beside the pages: a file named like a future route would shadow it.

### Styling the pages

The pages' markup and CSS are written to be styled by an installer, because once an installer's CSS selects a part of the page, that part's name cannot change without breaking their CSS.
The interface is the eleven variables on `:root` and the selectors in the README's "Styling the pages"; a change to any of them is a breaking change.

The CSS in `page.html` is two `<style>` elements, split by what a rule is for:

- **The default styles** are everything about appearance: colours, spacing, widths, the button's shape. They are the first `<style>` element, and all of it is one CSS cascade layer, `@layer defaults`. A rule outside a layer wins over every rule inside one, whatever their selectors. So an installer's `input { ... }` beats the built-in `.field input { ... }`, which it would otherwise lose to on specificity; without the layer every override would need a selector at least as specific as the one it replaces.
- **What the pages need in order to work** is the second `<style>` element, outside the layer: showing the busy label and spinner in place of the button's label while a signup is sent, and placing the email-in-use dialog over the form with its backdrop. Its selectors start from an id, so a general rule of an installer's, such as one for every `span`, does not undo them, while a rule that names the id still can.

The split exists so that `page.stylesheet.mode: replace` can leave the default styles out and keep the rest.

`page.stylesheet.file` names a file of CSS, and `page.stylesheet.mode` says what becomes of the default styles (keys and modes decided with Lloyd, 2026-12-04):

- `merge`, used if `mode` is not set, keeps the default styles. The file's CSS goes into a third `<style>` element after the page's two, outside any layer, so each of its rules wins over them.
- `replace` leaves the default styles, the first `<style>` element, out of the page. The variables go with them, since they are set there, and so do the hints' parentheses and `color-scheme`, which is what makes the pages follow the browser's dark theme.

The stylesheet goes into the page, not beside it as a file the page links to, so it needs no assets directory and no entry in `page.sources.stylesheets`, and it applies before the page is first drawn.
`signup.New()` reads it, so a start, `check` and a reload each see the file as it is then, and a file that cannot be read is an error there, like a page text file.
The CSS is the installer's own, like a file of page text, and goes in as written, as `template.CSS`.
One thing cannot go in: the text `</style`, in any case, ends the element wherever it stands, in a comment or a string too, and what followed it would be HTML in the page; `loadStylesheet()` returns an error for a file that has it (Claude's call, not raised by Lloyd).
`mode` without `file` is an error, as a key the config does not use.

The markup the selectors rely on:

- `<body data-page>` names the page, `signup` or `signup_confirmation`, the keys the config uses, so one stylesheet can treat the pages differently.
- `<main>` holds everything between an installer's `<header>` and `<footer>`.
- `<div class="fields">` holds the form's fields and not its button, so a stylesheet can lay the fields out, or draw a box around them, apart from the button. Nothing in the default styles uses it; it is there from the start because adding it later would take the fields out from under any `#signup` an installer had made a grid (Lloyd, 2026-12-04).
- Each field is a `<div class="field" data-field="...">` around its label, input and error, with the class `invalid` when it is wrong. The password and its repeat are a field each, both marked when the password is wrong, and the message is under the second; a `<div class="field-group" data-group="password">` holds the two, so a stylesheet can move them or set them side by side as one (Lloyd, 2026-12-04).
- Built-in and custom text share their markup: the confirmation message is in `div.confirmation` and the sign-in line in `div.signin` whichever it is.
- The rules in the default styles are scoped to these parts (`.field input`, not `input`), so an `<input>` in an installer's header keeps the browser's appearance.

The variables are named for what they set, and a colour's name ends in `-color`, as CSS's own properties do; Lloyd chose `--accent-color` and `--accent-text-color` (2026-12-04). `--accent-text-color` is the colour of text whose background is `--accent-color`, today the Sign up button's, as `--text-color` is to `--background-color`; it replaced `--on-accent-color`, Material Design's form of the name, which needed explaining.
`--background-color` and `--text-color` default to the system colours `Canvas` and `CanvasText`, which is what the pages showed before they had variables.
The button's shades for hover and pressed are mixed from `--accent-color` with `color-mix()`, so an installer sets one colour; the message's and the dialog's corners are `--radius` in proportion, as they were before.
`--button-width` is `100%`, and a narrower button is centred (Lloyd).
The text boxes keep the browser's own appearance, so the colour variables do not reach them; giving them a border and background in the default styles would change the pages' appearance with no custom CSS, which the restructure was not to do.

The restructure changed nothing an eye can see: screenshots of thirteen states of the pages, in the light and the dark theme, were compared before and after in headless Chrome 2026-12-04. The confirmation pages were identical to the pixel; on the form, only the hints differed, in the smoothing of their edges, because their colour is now `--muted-color` where it was the text at 75% opacity.
The button's hover and pressed shades are not in those screenshots, and differ slightly from the fixed colours they replaced.
`color-mix()` and cascade layers need a browser from 2023 or later; an older one shows the pages unstyled but working.

### The pages' icon

`page.favicon` names an icon file, which the service serves at `/favicon.ico` and both pages link to as `favicon.ico`, relatively.
Serving it at that address, rather than only linking to a file elsewhere, is what lets a request that reads no page find it: a browser opening a response without a `<head>`, or a tool that fetches a site's icon by convention (Lloyd, 2026-12-04).
The relative link keeps the icon working behind a proxy at a path, where the host's `/favicon.ico` belongs to the proxy (Claude's call).
The file keeps its own type whatever its name, since browsers go by `Content-Type`, so the address says `.ico` and the file can be any image in the assets list of types (`assetTypes`, the one home of that list; Claude's call, wider than the six endings first proposed).
It is sent with the headers of an asset, `nosniff` and the asset policy, because it shares the form's origin and an SVG opened on its own could otherwise run a script there.

The key is a list of entries, each a `file` and optional `sizes`, though only one entry is accepted (Lloyd, 2026-12-04: "We should support that syntax, even if we only support one favicon right now").
A list from the start means several icons can come later without changing the key from a mapping to a list, which would break configs.
`sizes` is passed through to the link's `sizes` attribute as written, after a check that each is a size HTML allows: `<width>x<height>` with no leading zeros, not necessarily square, or `any`, in any case, with no repeats.
With one link a browser has nothing to choose between, so the attribute changes nothing it shows; it is there for the list's later use.
The sizes are not checked against the file, which would mean parsing `.ico` and PNG headers (Claude's call); a check can be added later without a change to the config.

The file is read by `signup.New()`, at start, in `check` and on a reload, and served from memory, as the stylesheet is (Lloyd, 2026-12-04).
Reading it per request, as the assets directory does, would show an edit without a reload, but a deleted or renamed icon would then be a quiet 404 that `check` cannot catch.
A config whose `page.sources.images` lacks `self` is an error, because the browser applies `img-src` to the icon and would refuse it without a sign (Claude's call).

Decided against: a key that holds the icon's address, served from the assets directory or another origin. It needed no new route, but cannot answer at `/favicon.ico`, since `page.assets.url_path` cannot be the root, and it made an installer set up an assets directory for one file.

### Limits and cross-site posts

The service counts attempts in a sliding window, per client address and in total.
Only allowed attempts are recorded, so memory is bounded by the total limit whatever the number of addresses.
Every attempt that passes form validation counts, including ones answered with the username-taken error, so the form cannot be used to check usernames quickly.

Behind a proxy, the client address is the last `X-Forwarded-For` entry that is not a trusted proxy, because each proxy appends the address it received the request from and anything to its left may have been written by the client.

The handler refuses cross-origin form posts with Go 1.25's `http.CrossOriginProtection`, which is why the module requires Go 1.25.
Without it, any website could make its visitors' browsers submit signups, each from a different address, past the per-address limit.

Decided against, a CAPTCHA: it needs a third-party service or a puzzle of our own, and the limits bound what a script can do.

### Starting despite unready backends

`serve` refuses to start only on what the config itself gets wrong: unknown keys, bad values, a pending rule that contradicts the signup settings, an unreadable password file or certificate.
What needs LLDAP, Authelia or a program to be up and current is a warning at startup instead: whether they answer, whether LLDAP has the groups and attributes the config names, whether LLDAP's password reset is on with the `lldap` method, and whether each program the config runs exists.
Those can change while the service runs, in either direction, so refusing to start on them would only move the failure: a service started a second before LLDAP would stay down, and one started while LLDAP was up would not notice it change.

While one of them is wrong, signups fail with the generic error and log why, and each cleanup run checks LLDAP against the config, as `check` does, before deleting anything.
`check` reports the same problems as errors and exits non-zero, so an installer still sees them before starting the service.

Decided against, refusing to start and leaving the retry to systemd: it makes the service's own start order depend on LLDAP's, which a unit can order on one host but not across hosts, and it gives a cleanup rule no protection against LLDAP changing after startup.

### Serving HTTPS

The service serves HTTPS itself, from a certificate and key the config names, as ai-model-facade does, so an installation without a TLS proxy can still put the form behind TLS, and the config keys are the same: `tls.cert`, `tls.key`, `tls.serve` and `tls.listen`.
One address serves plain HTTP and HTTPS: every TLS connection starts with the byte 0x16, the handshake record's type (RFC 8446, 5.1), which no HTTP request line starts with, so `internal/listen` hands each connection to the plain or the TLS server by its first byte.
`internal/listen` is ai-model-facade's `internal/gateway/listeners.go`, copied.
Decided against, a module both projects import: a third repository, and a dependency, for one small file that rarely changes.

`tls.serve: https` answers plain HTTP with `308` to the same URL under `https://`, because `308`, unlike `301`, keeps a `POST` a `POST`, so a form posted over plain HTTP is not silently turned into a page load.
`tls.listen` gives HTTPS an address of its own; then `listen` refuses a TLS handshake, and a plain request to `tls.listen` is redirected to itself.
`tls.serve: http` with `tls.listen` is an error, as is a `tls.serve` that serves HTTPS with no certificate, since each would do nothing.

The certificate is read by `serve` and `check`, not by the config package, so `show-config`, `health` and `setup-lldap` work for a user who cannot read the key.
Its paths are relative to the config file's folder, where a deployment keeps it.
`health` checks over HTTPS where only HTTPS is served, without checking the certificate, which names the service and not the loopback address `health` calls.

### Reloading the config

`serve` reloads its config on `SIGHUP`, as ai-model-facade does, so a renewed certificate and a changed config both apply without a restart; certbot's and acme.sh's deploy hooks, and systemd's `ExecReload`, already send it.
Decided against, a restart to pick up a renewed certificate: it drops the requests in flight, and a renewal tool would need the rights to restart the service.
Decided against, watching the certificate's files and reading them when they change: it covers the certificate only, and a renewal writes two files that a watcher could read halfway.

A reload builds a complete instance from the files, `serve.Instance`: the config, the LLDAP password, the certificate, the clients, the password step, the form and cleanup.
Only if every part builds does it replace the running one, through an atomic pointer that every request and every TLS handshake reads, so requests in flight finish on the instance that took them, and a config that fails to load changes nothing.
`listen` and `tls.listen` are bound once, at start, so a change to either is logged and waits for a restart; everything else changes.
The limiter carries its counts to the new instance unless the limits changed, so a reload does not reset them; cleanup's goroutine belongs to its instance and stops when it is replaced.

## Pending signups and cleanup

### The model

Cleanup deletes a user only if all three hold: the user has a time in the attribute `signup.time_attribute` names, that time is older than `cleanup.after`, and the user matches the pending rule.

An attribute of the installer's own is what keeps cleanup away from accounts created by hand, because only the service sets it.
The installer may instead name `creation_date`, LLDAP's own record of when a user was created: cleanup then needs no change to LLDAP's schema, but every user has that date, so the pending rule alone decides, and an admin who put an existing user into a pending group, or created a user and had not yet given them a group, could have that user deleted.
The choice is the installer's, made by the name the key is given, and the README states what each means; a signup does not set `creation_date`, and `setup-lldap` does not create it.
Decided against, the other dates LLDAP keeps, `modified_date` and `password_modified_date`: neither is an age since signing up.
LLDAP's API returns `creation_date` with each user, with fractions of a second, in a form the same parsing reads (live tests).

Whatever the rule and the attribute, cleanup never deletes a member of `lldap_admin`, `lldap_password_manager` or `lldap_strict_readonly`, the groups LLDAP creates for itself: a rule broad enough to match the accounts that run the directory is a mistake, and deleting them would lock everyone out.

The attribute is optional, and has no default: `signup.time_attribute` names it, a signup records its time whenever it is named, with or without cleanup, and cleanup refuses to start without it.
Unset, the service needs no change to LLDAP's schema, which makes trying it a smaller step.
Naming it before turning cleanup on means earlier signups are covered when cleanup starts; a signup from before it was named has no time, so cleanup never deletes it, which fails toward keeping an account.

Decided against, setting the attribute on every signup under a default name, the first design: every installation needed a schema change before its first signup.
Decided against, a `cleanup.time_attribute` key used only with cleanup: the time could then never be recorded without also deleting accounts, and what a signup sets would depend on a section that is otherwise about deleting.
Decided against, a default name applied when cleanup is on: one fewer key to set, but a config would then change LLDAP's schema through a name it never mentions.

Approval is whatever makes the rule false, done in LLDAP as usual.
Decided against, an approval command or page in the service: it would be a second place to approve someone, which could disagree with the first.

### The rule

The rule is a list of conditions on groups and attributes, combined with `all` or `any`, from the cases an installer is likely to want: a pending group, no groups at all, the lack of a particular group, an attribute with or without a particular value.

Decided against, fixed modes such as "pending group" or "no groups": each new case would be a new mode, and the conditions cover the modes and their combinations.
Decided against, nested expressions: they need a syntax and a parser, and a setup that seems to need nesting can usually give signups a group or attribute of their own to check for.

Group and attribute names are compared without regard to case, because LLDAP treats them that way: it indexes group names by a lower-cased copy that must be unique, and filters by it (from source).
A config that names `Pending` therefore refers to an existing `pending`, and `setup-lldap` creates no second group, which LLDAP would refuse.
The `directory` package holds the rule: one function, `NameKey()`, and the three types every group or attribute lookup goes through, `GroupIDs`, `AttributeSchemas` and `AttributeValues`, so no other code compares names or needs to know how the lookups are keyed.
Usernames follow LLDAP's rule for user IDs, which are stored lower-cased, and email addresses LLDAP's own lower-cased lookup; neither is a group or attribute name.

### Checks that make a wrong rule fail rather than delete

A cleanup rule that is wrong deletes accounts, so the service refuses to start, naming the key, if:

- cleanup is on with no `signup.time_attribute`, since cleanup counts age from it and deletes nobody without it;
- cleanup is on with no conditions, which would delete every signup older than `cleanup.after`, approved or not;
- the rule does not match a user exactly as a signup creates them, which would mean cleanup can never delete anyone.

With cleanup off, a pending rule may stay in the config and is ignored, so `cleanup.after` alone turns cleanup on and off, and a config can show its rule before using it.
Its syntax is still checked, the `match` value and the form of each condition, so a typo does not wait unnoticed for the day cleanup is turned on; nothing else is: it needs no `signup.time_attribute`, need not match a new signup, and the groups and attributes it names need not exist in LLDAP.
Decided against, refusing a rule with cleanup off because it would do nothing, the first design: turning cleanup off meant deleting or commenting out the rule.
Decided against, not reading an ignored rule at all: a malformed rule would load, and fail only when cleanup was turned on.

A group or attribute that the rule names must also exist in LLDAP, since a misspelled group in `not-in-group:` matches every signup.
That can only be checked with LLDAP up, and can change while the service runs, so it is not a reason to refuse to start (see "Starting despite unready backends"); instead each cleanup run checks it, as `check` does, and deletes nothing if it fails.
`setup-lldap` does not create the groups and attributes that only the rule names, for the same reason: a name that does not exist is more likely a typo than a new group.

### Cleanup ages

`cleanup.after` is a Go duration; unset, `0` and `-1` all mean no cleanup, so a config can say "never" explicitly.
Any other negative value is an error, because it could be read as never or as at once.
Go's duration syntax needs a unit for every value but `0`, so `-1` is accepted by the config's own parser.
Decided against, a day unit: durations would then mean something different here than in any other Go tool.

Cleanup runs when `serve` starts and then every hour, or every `cleanup.after` if shorter.
Decided against, a separate `cleanup` command for a timer: it would be a second process to install for a feature that is one loop inside `serve`.
Cleanup reads every user to find those with the signup time attribute, because LLDAP's filters cannot test whether an attribute is present; that is one request per run, sized for directories of people, not of machines.

## Programs and hooks

### The model

A custom command can run at five points: as the `command` password step, and as a hook before and after a signup (`hooks.signup.pre` and `post`) and before and after each user cleanup deletes (`hooks.cleanup.pre` and `post`).
All five are the same `Command`, run the same way with the same input, and differ only in what their failure does.

Each hook is an explicit point, named pre or post, because what a failure does depends on whether the user exists yet.

### Running a program

The config gives a program as a list, the program and its arguments, and the service runs it directly, with no shell.
Decided against, a string run by a shell: a shell would read the string's quoting and expansions, and a value from the form passed in it could become shell syntax.

The program gets the user as one JSON object on its standard input: the event, the user, and in a signup the client address the limits count.
The user has the same shape at every point: in a signup as the service creates them, in a cleanup as they are in LLDAP, with attribute names lower-cased and each attribute a list of values, as LLDAP's own attributes are.
The avatar is left out, since it is a photo of up to tens of kilobytes that a program has no need of to act on the user.
Decided against, environment variables: a value may have any characters a form field allows, an attribute may have several values, and an environment cannot carry a list without a format of its own.
The program inherits the service's environment, as any child process does, so a systemd credential directory or `PATH` reaches it.

A program succeeds by exiting 0 within its timeout, 30 seconds unless the config gives one.
At the timeout the service kills the program's process group, not only the program: a script killed alone leaves the programs it started running, holding its output open, and a hook that hangs on every signup would leave one behind each time (unit tests).
The group is a Unix process group; elsewhere only the program is killed, through exec's own cancel.
A signup's programs run with a context detached from the request, so a person closing the page does not stop one halfway through sending mail; the timeout still bounds it.

Standard error is kept, up to 4 KiB, for the log line when the program fails.

### Messages for the person

The first non-blank line a program writes to standard output is a message for the person signing up, shown where that program decides what they see: when the pre hook refuses a signup, and whenever the password program runs, since only it knows what it did, such as "Your password is on its way by post."
The page shows it as text, through the template's escaping, with control characters removed and cut to 200 characters.
A program that prints nothing leaves the page's own text.

Decided against, a message from the post hook: it runs after the password step has already decided what the page says, and two programs would then compete for one message.
Decided against, a message from the cleanup hooks: nobody is on a page to see it.

### What a failure does

Each point's failure follows from whether the user exists yet:

- `hooks.signup.pre` runs before anything is created, after the username and email are found free, so a failure refuses the signup and leaves nothing to undo; its outcome is `refused`, with status 403.
- The password program fails as any password step does, following `password.on_failure`.
- `hooks.signup.post` runs only after a password step that succeeded, and its failure follows its own `on_failure`, `keep` by default: the person already has their link, and a post hook is typically a notification, whose failure should not take the account away; `undo` is there for a post hook that sets something up the account cannot work without.
- `hooks.cleanup.pre` runs before each deletion, and a failure spares that user until the next run, which tries again; its outcome is `spared`.
- `hooks.cleanup.post` runs after the user is deleted, so a failure can only be logged.

Only `hooks.signup.post` takes `on_failure`; on the others it is an error at startup, since their failures can only do one thing.

The cleanup hooks run once per user, not once per run, so a program can undo for each user what its signup counterpart set up.
With cleanup off they are ignored, as the pending rule is, and only their syntax is checked, so cleanup can be turned on and off with `cleanup.after` alone.

### Programs that are missing

Whether a program exists can change while the service runs, so a missing one is not a reason to refuse to start (see "Starting despite unready backends").
`check` reports each program it cannot find, `serve` warns, and a signup or cleanup that reaches a missing program fails at that point as if the program had.

## Configuration

The config is one YAML file, read strictly, so a misspelled key is an error rather than a setting that does nothing.
YAML because the condition lists and nested cleanup settings read naturally in it, and installers already write Authelia's configuration in it.
Decided against, TOML, which LLDAP uses: lists of conditions under nested tables read worse.
Decided against, JSON: it has no comments.
The library is `go.yaml.in/yaml/v3`, the YAML organization's continuation of `gopkg.in/yaml.v3`.

Several settings depend on others: a default taken from another key, a key allowed only with one method, a section ignored while cleanup is off.
Each such rule is enforced with an error that names it, but a reader of a short config cannot see what it leaves to them, so `show-config` prints the config as the service uses it: every setting that has a value, each value the file leaves out marked as a default or as taken from another key, and each ignored setting marked.
Its output loads as a config with the same settings, which a unit test checks for configs of each kind, so outputs can be compared, and one can be saved as the config.
`Parse` keeps the file's YAML tree beside the config it decodes, which is how the printer tells a value the file gives from a default.
It is a command of its own, not a flag on `check`: `check` contacts LLDAP and can fail on what is outside the file, while `show-config` reads only the file, so it works wherever the file can be read.

The only flag is `-config`, so each setting lives in one place.
Secrets are read from files the config names, never written in it, so the config can be shown or committed, and systemd credentials can supply the files.

## Implementation notes

The command is `cmd/lldap-self-service`, which reads its flags and runs `serve`, `setup-lldap`, `check`, `show-config`, `health` or `version`; each part is a package under `internal/`, so code outside the module cannot import it:

- `directory`: LLDAP's users and schema as the service sees them, and its rules for their names;
- `lldap` and `authelia`: the two clients, `lldap` with LLDAP's LDAP port for setting passwords;
- `config`: the config file and its form fields;
- `pending`: the pending rule;
- `command`: running a program, with `command_unix.go` killing its process group;
- `password`: the password step's methods;
- `avatar`: the photo;
- `signup`: the form, its page and its limits;
- `cleanup`;
- `setup`: `setup-lldap` and `check`;
- `listen`: plain HTTP and HTTPS on one address;
- `serve`: building an instance from the config files, serving it, and reloading it;
- `testkit`: the fakes and helpers the tests share;
- `livetest`: the live tests.

Each package imports only packages listed before it, `testkit` and `livetest` aside, so there are no import cycles.
The layout mirrors ai-model-facade's, `cmd/` for the command and `internal/` for its parts.
Decided against, keeping `main` in the module's root, as Go's guide to module layout suggests for a single command: the two projects read the same way with `cmd/`, which also leaves room for a second command, such as a self-edit service.

An interface lives with the code that uses it, as Go prefers: `signup.Directory`, `cleanup.Directory` and `setup.Schema` are the parts of LLDAP each needs, which `*lldap.Client` implements and the tests replace with `testkit.Directory`.
`password.Step` is the exception, defined beside its five implementations, since the step is that package's subject; `testkit.Step` replaces it in the tests.
The config describes a program as `config.CommandConfig`, the YAML's shape, and hands the runner a `command.Command`, so `command` knows nothing of the config file.
The clients are tested against `httptest` servers that answer as LLDAP 0.6.3 and Authelia 4.39.28 do, from source, and programs are tested as shell scripts the tests write.

The page is one embedded template, and one inline script that the Content-Security-Policy allows by its hash, so the form works with any proxy and needs no static files; the only files it takes are those the config names for its text (see "The pages' text"), its stylesheet (see "Styling the pages") and its icon (see "The pages' icon"), and the only ones it serves are an installer's own (see "Files beside the pages" and "The pages' icon").
The script also disables the Sign up button once the form is sent, and shows a spinner and "Creating your account..." in its place, so a slow signup is not sent twice; CSS has no state for a form that has been sent, so this needs the script, and without it the form works as before (browser check in headless Chrome, 2026-12-02).
It marks the button busy on the form's submit event, which the browser fires only after its own checks of the fields pass, and makes it ready again on pageshow, for a page the browser restores from its cache with Back; the restore from cache was not tried.

### Releases and the image

A pushed version tag builds a release as ai-model-facade does (`.github/workflows/release.yml`): the tests, then static binaries for five platforms in a draft GitHub release whose notes are the version's section of `CHANGELOG.md`, and a linux/amd64 and linux/arm64 image on ghcr.io.
The licence is MIT, as ai-model-facade's.
The binaries are built with cgo off, so they link no C library and run on any Linux, and the image's build stage cross-compiles, so arm64 needs no emulation.

The image is the static binary on distroless, which has no shell, so a custom command inside it must be a static binary too.
Decided against, a base with a shell, such as Debian slim: a script would run in it, but the image would carry a distribution's packages to keep patched, for a feature an installer can have with an image of their own built on this one.

The image's `HEALTHCHECK` runs the binary's own `health` command, since the image has no curl, against a `/health` endpoint the form's handler answers.
Both say only that the service is up: neither contacts LLDAP or Authelia.
Decided against, a health check that asks LLDAP: an orchestrator that restarts an unhealthy container would then restart lldap-self-service whenever LLDAP is down, which fixes nothing, and `serve` already starts and keeps running without LLDAP (see "Starting despite unready backends").

The image build keeps the provenance attestation that `docker/build-push-action` attaches by default, a signed record of how the image was built; the package page lists it as an `unknown/unknown` platform.

### Live tests

The unit tests' fakes encode what was read from LLDAP's and Authelia's source, so they can only confirm that reading; the default attribute name `signup_time` passed every unit test and was refused by the first real `setup-lldap`, since LLDAP accepts only letters, digits and dashes in a new attribute's name.
The package `internal/livetest` runs the same code against a real LLDAP and Authelia, and the fake refuses whatever the real LLDAP was seen to refuse.

There are two targets, each a flag, and the live tests are skipped without one, so `go test ./...` stays offline:

- `-live.docker` starts `test-env/compose.yaml`: LLDAP, with its password reset and LDAPS on, Authelia signing in against it, and Mailpit receiving the mail of both.
  It exists only for the run, so the tests may change its schema, and they follow an Authelia signup to the end: the email, its link, a new password, and a sign-in, after which Authelia reports the user signed in.
  An LLDAP signup they follow as far as LLDAP accepting the link for the new user; choosing the password on LLDAP's page goes through OPAQUE in the browser, which the tests do not drive.
- `-live.config` uses the LLDAP and Authelia a service config names, such as a deployment's, to check that config and its service account; there the tests never change the schema, and run the config's own password step, which may send mail, only with `-live.email`, once per run.

Everything the tests create is named with `-live.prefix`, `test-self-service-` by default, and deleted when they end, with anything an earlier run left; cleanup is given a view of LLDAP containing only those users, so a real pending signup in the same directory is never deleted.
Without `-live.email`, addresses are `{id}@example.invalid`, a domain that never receives mail (RFC 2606).

Three details of the Docker stack follow from how Authelia and Docker behave:

- Authelia requires an `https` address for itself, so each run makes a certificate for `auth.example.test` that only the tests' HTTP client trusts, and that client connects the name to the port Docker chose; nothing needs DNS.
  LLDAP's LDAPS port serves the same certificate, which is also for `127.0.0.1`, where the tests reach it.
  The service checks an `ldaps://` certificate against the system's roots, as in a deployment, so the tests add the certificate to them by setting `SSL_CERT_DIR` before the first check; Go then still reads its default bundle file, on Linux.
- The service calls Authelia at `https://auth.example.test`, without the port Docker chose, because Authelia refuses an address that differs from its `authelia_url` (see "The service and Authelia").
- Authelia exits if LLDAP is not yet listening, and Docker gives a restarted container a new host port, which the tests would not know; so Authelia waits for LLDAP's health check, and the tests start the stack with `docker compose up --wait` and read the ports once it is healthy.

Decided against, a Dockerfile of the project's own: the official images take all their settings from environment variables and a mounted file, so the stack needs only Compose.

CI runs the Docker target on every push to master and every pull request (`.github/workflows/test.yml`), and before every release, so a change that breaks against the real LLDAP or Authelia is caught before it is released.

Verified by the live tests, against LLDAP 0.6.3 in Docker and in a real deployment, and Authelia 4.39.28 in Docker (2026-12-01): signing in once per token; `createUser` with display name, first and last name and a date-and-time attribute, read back in RFC 3339; the `mail` filter ignoring case; group names unique and matched regardless of case; LLDAP refusing an underscore in a new attribute's name; deleting users and groups; Authelia's reset flow from request to sign-in; LLDAP's reset, from request to its link, with the check for an impossible user answering 200 (2026-12-01); and, over LDAP and LDAPS, reading the base DN before a bind, an admin setting a new user's password with Password Modify, signing in with that password, spaces kept, a wrong admin password refused, and an LDAPS certificate checked against its name (2026-12-01).
Also verified there (2026-12-04, `TestLiveAutheliaUsernameCase`): a username typed with capitals at signup is stored lower-cased, and Authelia takes the name as typed both to sign in and to start a reset; the session Authelia then holds has the lower-cased username, which is the `uid` LLDAP returns. LLDAP's `createUser` given an ID with capitals answers with the lower-cased ID (checked by hand, 2026-12-04).

## Open decisions

- Not decided: a condition for "has never set a password". LLDAP 0.6.3 records when a password last changed, served over LDAP as `pwdChangedTime` (from source), and its user schema lists it as the attribute `password_modified_date` (seen in a live LLDAP), so its GraphQL API may return it with each user's attributes; whether it does, and what it holds before a first password, is not checked.
- Not decided: whether to support Authelia versions before 4.39.
  The reset endpoint's path and answer have not been checked there.
- To do: a self-edit page, where a signed-in person changes their own fields, listed in `edit.form` in the shape `signup.form` has.
  The page has to know who is signed in, which Authelia can tell it through forward-auth or OpenID Connect; how is not decided.
  Changing the email address is not part of it, since the new address would need verifying, which the service cannot do without mail of its own (see "Revealing that an email address has an account"); changing the password is Authelia's settings page.
- To do: invites, links an admin gives out that let a person sign up, in place of verifying the address; how they are made and stored, and what each grants, is not decided.
- Not decided: several icons in `page.favicon`, a link for each so a browser picks by `sizes`; which entry answers `/favicon.ico`, and where the others are served, is not decided.
- Not decided: whether the form should be translatable; its labels, hints and the pieces of "The pages' text" come from the config, and the messages for a wrong field or a signup that was not created are English and fixed.
- Not decided: whether attributes that `setup-lldap` creates for custom fields should be visible to their users in LLDAP; `setup-lldap` creates every attribute hidden and not editable by users, which suits attributes only admins set.
